package panel

import (
	"context"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strings"
	"time"
)

// The terminal service runs on the host as the login user and listens on a
// unix socket mounted into this container. The panel only checks the caller
// (admin, same origin), writes the audit note, and passes the request on;
// for /attach that is a WebSocket.
func (s *Server) termProxy() *httputil.ReverseProxy {
	d := net.Dialer{Timeout: 3 * time.Second}
	return &httputil.ReverseProxy{
		Rewrite: func(pr *httputil.ProxyRequest) {
			pr.Out.URL.Scheme = "http"
			pr.Out.URL.Host = "term"
			pr.Out.Host = "term"
			pr.Out.URL.Path = strings.TrimPrefix(pr.In.URL.Path, "/api/term")
			pr.Out.URL.RawPath = ""
			pr.Out.Header.Del("Cookie")
			for k := range pr.Out.Header {
				if strings.HasPrefix(strings.ToLower(k), "x-vd-") {
					pr.Out.Header.Del(k)
				}
			}
			if u := userOf(pr.In); u != nil {
				pr.Out.Header.Set("X-VD-Actor", u.Username)
			}
		},
		Transport: &http.Transport{
			DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
				return d.DialContext(ctx, "unix", s.opt.TermSocket)
			},
			MaxIdleConns:          4,
			IdleConnTimeout:       60 * time.Second,
			ResponseHeaderTimeout: 10 * time.Minute,
			DisableCompression:    true,
		},
		FlushInterval: -1,
		ErrorHandler: func(w http.ResponseWriter, r *http.Request, err error) {
			s.log.Warn("term proxy", "err", err)
			writeErr(w, 502, "layanan terminal belum berjalan di VPS. Pasang dengan: ~/vps-dashboard/deploy/term/install.sh")
		},
	}
}

func (s *Server) handleTerm(w http.ResponseWriter, r *http.Request) error {
	rest := strings.TrimPrefix(r.URL.Path, "/api/term")
	parts := strings.Split(strings.Trim(rest, "/"), "/")
	attach := r.Method == http.MethodGet && len(parts) == 3 && parts[0] == "sessions" && parts[2] == "attach"
	if attach {
		// Browsers always send Origin on a WebSocket; it must be this panel.
		o, err := url.Parse(r.Header.Get("Origin"))
		if err != nil || o.Host == "" || !strings.EqualFold(o.Host, r.Host) {
			return errf(403, "permintaan lintas situs ditolak")
		}
	}
	u := userOf(r)
	switch {
	case attach:
		s.note(r, u.Username, "term.attach", parts[1], "ok", "")
	case r.Method == http.MethodPost && rest == "/sessions":
		s.note(r, u.Username, "term.create", "", "ok", "")
	case r.Method == http.MethodPost && len(parts) == 3 && parts[0] == "sessions" && parts[2] == "kill":
		s.note(r, u.Username, "term.kill", parts[1], "ok", "")
	case r.Method == http.MethodPost && rest == "/upload":
		s.note(r, u.Username, "term.upload", r.URL.Query().Get("name"), "ok", "")
	}
	s.term.ServeHTTP(w, r)
	return nil
}
