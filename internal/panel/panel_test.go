package panel

import (
	"encoding/base32"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestTOTPRFC6238(t *testing.T) {
	// RFC 6238 test secret "12345678901234567890", SHA-1, T=59 -> 94287082 (8 digits).
	secret := base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString([]byte("12345678901234567890"))
	if got := hotp([]byte("12345678901234567890"), 1); got != "287082" {
		t.Fatalf("hotp = %s, want 287082", got)
	}
	now := time.Unix(59, 0)
	step, ok := checkTOTP(secret, "287082", 0, now)
	if !ok || step != 1 {
		t.Fatalf("valid code refused: %v %d", ok, step)
	}
	if _, ok := checkTOTP(secret, "287082", step, now); ok {
		t.Fatal("replayed code accepted")
	}
	if _, ok := checkTOTP(secret, "000000", 0, now); ok {
		t.Fatal("wrong code accepted")
	}
}

func TestPasswordHash(t *testing.T) {
	h := hashPassword("correct horse battery")
	if !checkPassword(h, "correct horse battery") {
		t.Fatal("right password refused")
	}
	if checkPassword(h, "wrong password!!") {
		t.Fatal("wrong password accepted")
	}
	if checkPassword("$argon2id$v=19$m=999999999,t=1,p=1$AAAA$AAAA", "x") {
		t.Fatal("absurd parameters accepted")
	}
}

func TestSameOriginAndHost(t *testing.T) {
	s := &Server{hosts: map[string]bool{"vpsdash": true}, globs: []string{"vpsdash.*.ts.net"}}
	ok := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(200) })
	h := s.hostCheck(ok)
	for host, want := range map[string]int{"localhost:9999": 200, "127.0.0.1:24817": 200, "[::1]:8080": 200, "evil.example:24817": 421, "evil.example": 421,
		"vpsdash": 200, "vpsdash.tail1a2b.ts.net": 200, "other.tail1a2b.ts.net": 421, "vpsdash.ts.net.evil.example": 421,
		"100.101.102.103": 200, "[fd7a:115c:a1e0::1]:443": 200, "10.0.0.1": 421} {
		r := httptest.NewRequest("GET", "/", nil)
		r.Host = host
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != want {
			t.Errorf("host %s: got %d want %d", host, w.Code, want)
		}
	}
	r := httptest.NewRequest("POST", "/api/x", nil)
	r.Host = "localhost:1"
	if sameOrigin(r) {
		t.Error("request without the custom header accepted")
	}
	r.Header.Set("X-Requested-With", "vpsdash")
	r.Header.Set("Origin", "http://evil.example")
	if sameOrigin(r) {
		t.Error("cross origin accepted")
	}
	r.Header.Set("Origin", "http://localhost:1")
	r.Header.Set("Sec-Fetch-Site", "same-origin")
	if !sameOrigin(r) {
		t.Error("same origin refused")
	}
}

func TestLockout(t *testing.T) {
	l := newLockout()
	for i := 0; i < 3; i++ {
		l.fail(3, time.Minute, "u:a")
	}
	if l.locked("u:a") == 0 {
		t.Fatal("not locked after 3 failures")
	}
	if l.locked("u:b") != 0 {
		t.Fatal("other key locked")
	}
}

func TestClientIPTrustedProxy(t *testing.T) {
	defer func() { trusted = nil }()
	trusted = &proxySet{names: []string{"x"}, ips: map[string]bool{"172.30.0.5": true}, at: time.Now()}
	r := httptest.NewRequest("GET", "/", nil)
	r.RemoteAddr = "172.30.0.5:1234"
	r.Header.Set("X-Forwarded-For", "1.2.3.4, 100.90.1.2")
	r.Header.Set("X-Forwarded-Proto", "https")
	if ip := clientIP(r); ip != "100.90.1.2" {
		t.Fatalf("trusted proxy: %s", ip)
	}
	if !viaHTTPS(r) {
		t.Fatal("https via proxy not seen")
	}
	r.RemoteAddr = "172.30.0.9:1234"
	if ip := clientIP(r); ip != "172.30.0.9" || viaHTTPS(r) {
		t.Fatalf("untrusted peer believed: %s", ip)
	}
}

func TestPWAAssets(t *testing.T) {
	s := &Server{hosts: map[string]bool{}, globs: nil}
	h := s.routes()
	for path, want := range map[string]string{
		"/sw.js":                     "text/javascript",
		"/manifest.webmanifest":      "application/manifest+json",
		"/assets/icons/icon-192.png": "image/png",
	} {
		r := httptest.NewRequest("GET", path, nil)
		r.Host = "localhost"
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != 200 {
			t.Errorf("%s: status %d", path, w.Code)
			continue
		}
		if ct := w.Header().Get("Content-Type"); len(ct) < len(want) || ct[:len(want)] != want {
			t.Errorf("%s: content-type %q", path, ct)
		}
	}
	r := httptest.NewRequest("GET", "/sw.js", nil)
	r.Host = "localhost"
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Header().Get("Service-Worker-Allowed") != "/" || w.Header().Get("Cache-Control") != "no-cache" {
		t.Error("sw.js headers wrong")
	}
}
