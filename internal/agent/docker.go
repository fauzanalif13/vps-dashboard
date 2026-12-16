package agent

import (
	"archive/tar"
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// Docker is a minimal client for the Engine API over its unix socket.
type Docker struct {
	c    *http.Client
	base string
}

func newDocker(sock string) *Docker {
	d := net.Dialer{Timeout: 3 * time.Second}
	return &Docker{
		base: "http://docker/v1.45",
		c: &http.Client{Transport: &http.Transport{
			DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
				return d.DialContext(ctx, "unix", sock)
			},
			MaxIdleConns:    16,
			IdleConnTimeout: 30 * time.Second,
		}},
	}
}

func (d *Docker) req(ctx context.Context, method, p string, q url.Values, body any) (*http.Response, error) {
	var rd io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		rd = bytes.NewReader(b)
	}
	u := d.base + p
	if len(q) > 0 {
		u += "?" + q.Encode()
	}
	r, err := http.NewRequestWithContext(ctx, method, u, rd)
	if err != nil {
		return nil, err
	}
	if body != nil {
		r.Header.Set("Content-Type", "application/json")
	}
	resp, err := d.c.Do(r)
	if err != nil {
		return nil, fmt.Errorf("docker tidak bisa dihubungi: %w", err)
	}
	if resp.StatusCode >= 300 && resp.StatusCode != http.StatusNotModified {
		defer resp.Body.Close()
		var e struct {
			Message string `json:"message"`
		}
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
		_ = json.Unmarshal(b, &e)
		if e.Message == "" {
			e.Message = strings.TrimSpace(string(b))
		}
		st := resp.StatusCode
		if st == 404 {
			return nil, notFound("docker: %s", e.Message)
		}
		if st == 409 {
			return nil, conflict("docker: %s", e.Message)
		}
		return nil, &Error{Status: 502, Msg: "docker: " + e.Message}
	}
	return resp, nil
}

func (d *Docker) get(ctx context.Context, p string, q url.Values, out any) error {
	resp, err := d.req(ctx, http.MethodGet, p, q, nil)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	return json.NewDecoder(resp.Body).Decode(out)
}

func (d *Docker) post(ctx context.Context, p string, q url.Values, body, out any) error {
	resp, err := d.req(ctx, http.MethodPost, p, q, body)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if out != nil {
		return json.NewDecoder(resp.Body).Decode(out)
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	return nil
}

func (d *Docker) del(ctx context.Context, p string, q url.Values) error {
	resp, err := d.req(ctx, http.MethodDelete, p, q, nil)
	if err != nil {
		return err
	}
	resp.Body.Close()
	return nil
}

// demux splits Docker's multiplexed stdout/stderr stream (non-TTY).
func demux(r io.Reader, stdout, stderr io.Writer) error {
	var hdr [8]byte
	for {
		if _, err := io.ReadFull(r, hdr[:]); err != nil {
			if err == io.EOF || err == io.ErrUnexpectedEOF {
				return nil
			}
			return err
		}
		n := int64(binary.BigEndian.Uint32(hdr[4:]))
		w := stdout
		if hdr[0] == 2 {
			w = stderr
		}
		if _, err := io.CopyN(w, r, n); err != nil {
			return err
		}
	}
}

// capWriter keeps at most max bytes and drops the rest.
type capWriter struct {
	buf bytes.Buffer
	max int
	cut bool
}

func (c *capWriter) Write(p []byte) (int, error) {
	if room := c.max - c.buf.Len(); room > 0 {
		if len(p) > room {
			c.buf.Write(p[:room])
			c.cut = true
		} else {
			c.buf.Write(p)
		}
	} else if len(p) > 0 {
		c.cut = true
	}
	return len(p), nil
}

// Exec runs cmd in a container (argument list, no shell) and streams its
// stdout to out. It returns the exit code and the first 64 KiB of stderr.
func (d *Docker) Exec(ctx context.Context, ctr string, cmd, env []string, out io.Writer) (int, string, error) {
	var created struct {
		ID string `json:"Id"`
	}
	err := d.post(ctx, "/containers/"+url.PathEscape(ctr)+"/exec", nil, map[string]any{
		"AttachStdout": true, "AttachStderr": true, "Tty": false, "Cmd": cmd, "Env": env,
	}, &created)
	if err != nil {
		return -1, "", err
	}
	resp, err := d.req(ctx, http.MethodPost, "/exec/"+created.ID+"/start", nil, map[string]any{"Detach": false, "Tty": false})
	if err != nil {
		return -1, "", err
	}
	stderr := &capWriter{max: 64 << 10}
	derr := demux(resp.Body, out, stderr)
	resp.Body.Close()
	if derr != nil {
		return -1, stderr.buf.String(), derr
	}
	var info struct {
		ExitCode int  `json:"ExitCode"`
		Running  bool `json:"Running"`
	}
	ictx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := d.get(ictx, "/exec/"+created.ID+"/json", nil, &info); err != nil {
		return -1, stderr.buf.String(), err
	}
	return info.ExitCode, stderr.buf.String(), nil
}

// PutFile copies one regular file (size bytes from r) into dir inside a
// container using Docker's archive endpoint. The tar stream is built on the
// fly, so large database dumps are never held in memory.
func (d *Docker) PutFile(ctx context.Context, ctr, dir, name string, size int64, r io.Reader, mode int64) error {
	if name == "" || name == "." || name == ".." || strings.ContainsAny(name, "/\\\x00") {
		return bad("nama file sementara tidak valid")
	}
	pr, pw := io.Pipe()
	go func() {
		tw := tar.NewWriter(pw)
		err := tw.WriteHeader(&tar.Header{Typeflag: tar.TypeReg, Name: name, Mode: mode, Size: size, ModTime: time.Now().UTC()})
		if err == nil {
			var n int64
			n, err = io.CopyN(tw, r, size)
			if err == nil && n != size {
				err = io.ErrUnexpectedEOF
			}
		}
		if err == nil {
			err = tw.Close()
		}
		pw.CloseWithError(err)
	}()
	q := url.Values{"path": {dir}}.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodPut, d.base+"/containers/"+url.PathEscape(ctr)+"/archive?"+q, pr)
	if err != nil {
		pr.Close()
		return err
	}
	req.Header.Set("Content-Type", "application/x-tar")
	resp, err := d.c.Do(req)
	if err != nil {
		return fmt.Errorf("docker tidak bisa dihubungi: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		var e struct {
			Message string `json:"message"`
		}
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
		_ = json.Unmarshal(b, &e)
		if e.Message == "" {
			e.Message = strings.TrimSpace(string(b))
		}
		return &Error{Status: 502, Msg: "docker: " + e.Message}
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	return nil
}
