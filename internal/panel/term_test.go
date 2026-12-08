package panel

import (
	"bufio"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// fakeTerm stands in for the terminal service: /info echoes the caller it
// was told about, /sessions/x/attach upgrades and echoes bytes.
func fakeTerm(t *testing.T) string {
	sock := filepath.Join(t.TempDir(), "t.sock")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /info", func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, "actor="+r.Header.Get("X-VD-Actor")+" cookie="+r.Header.Get("Cookie")+" role="+r.Header.Get("X-VD-Role"))
	})
	mux.HandleFunc("GET /sessions/x/attach", func(w http.ResponseWriter, r *http.Request) {
		c, brw, _ := w.(http.Hijacker).Hijack()
		defer c.Close()
		brw.WriteString("HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\n\r\n")
		brw.Flush()
		b := make([]byte, 5)
		io.ReadFull(brw, b)
		c.Write(b)
	})
	srv := &http.Server{Handler: mux}
	go srv.Serve(ln)
	t.Cleanup(func() { srv.Close() })
	return sock
}

func TestTermProxy(t *testing.T) {
	st, err := openStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	st.st.Users = []*User{{ID: "a", Username: "boss", Role: "admin", TOTP: "X"}, {ID: "o", Username: "op", Role: "operator", TOTP: "X"}}
	admin, _ := st.newSession("a", "", "")
	op, _ := st.newSession("o", "", "")
	s := &Server{opt: Options{TermSocket: fakeTerm(t), Socket: "/nonexistent"}, log: slog.New(slog.NewTextHandler(io.Discard, nil)),
		store: st, limiter: newRateLimiter(100, 100), hosts: map[string]bool{}}
	s.agent = http.DefaultClient
	s.term = s.termProxy()
	ts := httptest.NewServer(s.routes())
	defer ts.Close()

	get := func(tok string, hdr map[string]string) (int, string) {
		req, _ := http.NewRequest("GET", ts.URL+"/api/term/info", nil)
		req.AddCookie(&http.Cookie{Name: cookieName, Value: tok})
		for k, v := range hdr {
			req.Header.Set(k, v)
		}
		r, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(r.Body)
		return r.StatusCode, string(b)
	}
	if code, body := get(admin, map[string]string{"X-VD-Role": "admin", "X-VD-Actor": "forged"}); code != 200 || body != "actor=boss cookie= role=" {
		t.Fatalf("admin: %d %q", code, body)
	}
	if code, _ := get(op, nil); code != 403 {
		t.Fatalf("operator got %d, want 403", code)
	}
	if code, _ := get("", nil); code != 401 {
		t.Fatalf("anonymous got %d, want 401", code)
	}

	ws := func(origin string) (string, net.Conn, *bufio.Reader) {
		c, err := net.Dial("tcp", strings.TrimPrefix(ts.URL, "http://"))
		if err != nil {
			t.Fatal(err)
		}
		host := strings.TrimPrefix(ts.URL, "http://")
		req := "GET /api/term/sessions/x/attach HTTP/1.1\r\nHost: " + host + "\r\nCookie: " + cookieName + "=" + admin +
			"\r\nConnection: Upgrade\r\nUpgrade: websocket\r\nSec-WebSocket-Version: 13\r\nSec-WebSocket-Key: dGhlIHNhbXBsZSBub25jZQ==\r\n"
		if origin != "" {
			req += "Origin: " + strings.ReplaceAll(origin, "HOST", host) + "\r\n"
		}
		io.WriteString(c, req+"\r\n")
		br := bufio.NewReader(c)
		c.SetDeadline(time.Now().Add(5 * time.Second))
		line, _ := br.ReadString('\n')
		return line, c, br
	}
	for _, o := range []string{"", "http://evil.example"} {
		line, c, _ := ws(o)
		c.Close()
		if !strings.Contains(line, "403") {
			t.Fatalf("origin %q: %q", o, line)
		}
	}
	line, c, br := ws("http://HOST")
	defer c.Close()
	if !strings.Contains(line, "101") {
		t.Fatalf("same origin: %q", line)
	}
	for {
		l, _ := br.ReadString('\n')
		if l == "\r\n" || l == "" {
			break
		}
	}
	c.Write([]byte("hallo"))
	b := make([]byte, 5)
	if _, err := io.ReadFull(br, b); err != nil || string(b) != "hallo" {
		t.Fatalf("echo through proxy: %q %v", b, err)
	}
}
