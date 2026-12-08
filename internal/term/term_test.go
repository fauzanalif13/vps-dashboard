package term

import (
	"bufio"
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func newTestServer(t *testing.T) *Server {
	t.Helper()
	if _, err := os.Stat("/dev/ptmx"); err != nil {
		t.Skip("no /dev/ptmx")
	}
	m, s, err := openPTY()
	if err != nil {
		t.Skip("cannot open a pty here:", err)
	}
	m.Close()
	s.Close()
	sh := "/bin/sh"
	return &Server{opt: Options{UploadDir: t.TempDir()}, log: slog.New(slog.NewTextHandler(io.Discard, nil)),
		acct: account{User: "test", Home: t.TempDir(), Shell: sh}, sess: map[string]*session{}}
}

// clientFrame builds a masked frame as a browser would.
func clientFrame(op byte, p []byte) []byte {
	b := []byte{0x80 | op}
	switch {
	case len(p) < 126:
		b = append(b, 0x80|byte(len(p)))
	default:
		b = append(b, 0x80|126, byte(len(p)>>8), byte(len(p)))
	}
	mask := []byte{1, 2, 3, 4}
	b = append(b, mask...)
	for i, c := range p {
		b = append(b, c^mask[i%4])
	}
	return b
}

func readFrame(r *bufio.Reader) (byte, []byte, error) {
	var h [2]byte
	if _, err := io.ReadFull(r, h[:]); err != nil {
		return 0, nil, err
	}
	n := int(h[1] & 0x7f)
	if n == 126 {
		var x [2]byte
		io.ReadFull(r, x[:])
		n = int(binary.BigEndian.Uint16(x[:]))
	} else if n == 127 {
		var x [8]byte
		io.ReadFull(r, x[:])
		n = int(binary.BigEndian.Uint64(x[:]))
	}
	p := make([]byte, n)
	_, err := io.ReadFull(r, p)
	return h[0] & 0x0f, p, err
}

func TestSessionOverWebSocket(t *testing.T) {
	s := newTestServer(t)
	ts := httptest.NewServer(s.routes())
	defer ts.Close()
	defer s.killAll()

	sess, err := s.create(createReq{Kind: "shell", Cols: 80, Rows: 24}, "tester")
	if err != nil {
		t.Fatal(err)
	}
	c, err := net.Dial("tcp", strings.TrimPrefix(ts.URL, "http://"))
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	key := base64.StdEncoding.EncodeToString([]byte("0123456789abcdef"))
	io.WriteString(c, "GET /sessions/"+sess.ID+"/attach HTTP/1.1\r\nHost: term\r\nConnection: Upgrade\r\nUpgrade: websocket\r\nSec-WebSocket-Version: 13\r\nSec-WebSocket-Key: "+key+"\r\n\r\n")
	br := bufio.NewReader(c)
	resp, err := http.ReadResponse(br, nil)
	if err != nil || resp.StatusCode != 101 {
		t.Fatalf("handshake: %v %v", err, resp)
	}
	c.Write(clientFrame(opText, []byte(`{"type":"resize","cols":100,"rows":30}`)))
	c.Write(clientFrame(opBinary, []byte("echo hal\"o\"-$((40+2)); stty size\r")))

	var got bytes.Buffer
	c.SetReadDeadline(time.Now().Add(10 * time.Second))
	for !strings.Contains(got.String(), "halo-42") || !strings.Contains(got.String(), "30 100") {
		op, p, err := readFrame(br)
		if err != nil {
			t.Fatalf("read: %v; output so far %q", err, got.String())
		}
		if op == opBinary {
			got.Write(p)
		}
	}

	// A second page attaching later gets the earlier output replayed.
	c2, _ := net.Dial("tcp", strings.TrimPrefix(ts.URL, "http://"))
	defer c2.Close()
	io.WriteString(c2, "GET /sessions/"+sess.ID+"/attach HTTP/1.1\r\nHost: term\r\nConnection: Upgrade\r\nUpgrade: websocket\r\nSec-WebSocket-Version: 13\r\nSec-WebSocket-Key: "+key+"\r\n\r\n")
	br2 := bufio.NewReader(c2)
	if resp, err := http.ReadResponse(br2, nil); err != nil || resp.StatusCode != 101 {
		t.Fatal("second attach failed")
	}
	c2.SetReadDeadline(time.Now().Add(5 * time.Second))
	_, p, err := readFrame(br2)
	if err != nil || !strings.Contains(string(p), "halo-42") {
		t.Fatalf("replay missing: %v %q", err, p)
	}

	// exit ends the session and tells the page.
	c.Write(clientFrame(opBinary, []byte("exit 3\r")))
	for {
		op, p, err := readFrame(br)
		if err != nil {
			t.Fatal("no exit event:", err)
		}
		if op == opText && strings.Contains(string(p), `"code":3`) {
			break
		}
	}
}

func TestUpload(t *testing.T) {
	s := &Server{opt: Options{UploadDir: t.TempDir()}, log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	ts := httptest.NewServer(s.routes())
	defer ts.Close()
	png := append([]byte("\x89PNG\r\n\x1a\n"), make([]byte, 100)...)
	resp, err := http.Post(ts.URL+"/upload?name=../../etc/pass%20wd.png", "application/octet-stream", bytes.NewReader(png))
	if err != nil || resp.StatusCode != 200 {
		t.Fatal(err, resp.Status)
	}
	body, _ := io.ReadAll(resp.Body)
	if !strings.Contains(string(body), "image/png") || !strings.Contains(string(body), "pass-wd.png") {
		t.Fatalf("unexpected: %s", body)
	}
	matches, _ := filepath.Glob(filepath.Join(s.opt.UploadDir, "*", "*pass-wd.png"))
	if len(matches) != 1 {
		t.Fatalf("file not stored inside the upload folder: %v", matches)
	}
}

func TestCleanName(t *testing.T) {
	for in, want := range map[string]string{"image.png": "image.png", "../x/../a b.jpg": "a-b.jpg", "...": "file", "C:\\Users\\me\\shot.png": "shot.png"} {
		if got := cleanName(in); got != want {
			t.Errorf("cleanName(%q) = %q, want %q", in, got, want)
		}
	}
}
