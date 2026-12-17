// Package panel serves the web UI and JSON API. It runs without privileges
// and never touches the host: everything goes to the agent as a named action.
package panel

import (
	"bytes"
	"context"
	"embed"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"strings"
	"sync"
	"syscall"
	"time"

	"net/netip"
	"path"
	"vpsdash/internal/wire"
)

//go:embed static
var staticFS embed.FS

type Options struct {
	Listen       string
	Socket       string
	DataDir      string
	ExtraHosts   string
	CookieSecure bool
	// TrustedProxy: comma list of host names (e.g. the tailscale container)
	// whose X-Forwarded-For / X-Forwarded-Proto are believed.
	TrustedProxy string
	// TermSocket is the terminal service's socket (see internal/term).
	TermSocket string
	// Features is VD_FEATURES: comma list of dashboard components enabled at
	// install time. Empty means all enabled (older installs).
	Features string
	Log      *slog.Logger
}

type Server struct {
	opt     Options
	log     *slog.Logger
	store   *Store
	agent   *http.Client
	lock    *lockout
	tickets *tickets
	limiter *rateLimiter
	hosts   map[string]bool
	feats   featureSet
	term    http.Handler
	globs   []string // VD_HOSTS entries with '*', e.g. vpsdash.*.ts.net

	setupMu    sync.Mutex
	setupToken string

	routerMu sync.Mutex
	routerC  *routerCred
	routerAt time.Time

	modelsMu  sync.Mutex
	modelsAt  time.Time
	modelsKey string
	modelsVal []byte

	notify    *notifyService
	assistant *assistantService

	bridgeMu  sync.Mutex
	bridgeTok string

	journalMu      sync.Mutex
	journalFolders map[string]string
}

const cookieName = "vd_session"

type ctxKey int

const (
	keyUser ctxKey = iota
	keySession
)

func Run(opt Options) error {
	st, err := openStore(opt.DataDir)
	if err != nil {
		return err
	}
	s := &Server{opt: opt, log: opt.Log, store: st, agent: wire.Client(opt.Socket), lock: newLockout(),
		tickets: &tickets{m: map[string]ticket{}}, limiter: newRateLimiter(20, 40), hosts: map[string]bool{},
		feats: parseFeatures(opt.Features)}
	for _, h := range strings.Split(opt.ExtraHosts, ",") {
		if h = strings.TrimSpace(strings.ToLower(h)); h != "" {
			if strings.Contains(h, "*") {
				s.globs = append(s.globs, h)
			} else {
				s.hosts[h] = true
			}
		}
	}
	trusted = newProxySet(opt.TrustedProxy)
	s.term = s.termProxy()
	nst, err := openNotifyStore(opt.DataDir, splitTrim(os.Getenv("VD_BOT_ALLOW")))
	if err != nil {
		return err
	}
	s.notify = newNotifyService(s, nst)
	ast, err := openAssistantStore(opt.DataDir)
	if err != nil {
		return err
	}
	s.assistant = newAssistantService(s, ast)
	if st.userCount() == 0 {
		s.setupToken = randomID(12)
		opt.Log.Warn("BELUM ADA ADMIN. Buka dashboard lalu masukkan token setup ini", "token", s.setupToken)
		_ = os.WriteFile(opt.DataDir+"/setup-token", []byte(s.setupToken+"\n"), 0o600)
	} else {
		_ = os.Remove(opt.DataDir + "/setup-token")
	}
	_ = dummyHash()

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
	defer stop()
	if s.feats.has("notify") {
		go s.notify.loop(ctx)
	}
	go func() {
		t := time.NewTicker(time.Minute)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				st.flush()
				return
			case <-t.C:
				st.flush()
			}
		}
	}()

	srv := &http.Server{
		Addr:              opt.Listen,
		Handler:           s.routes(),
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       120 * time.Second,
		MaxHeaderBytes:    32 << 10,
	}
	go func() {
		<-ctx.Done()
		sctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = srv.Shutdown(sctx)
	}()
	opt.Log.Info("panel listening", "addr", opt.Listen)
	if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

func (s *Server) routes() http.Handler {
	mux := http.NewServeMux()
	sub, _ := fs.Sub(staticFS, "static")
	files := http.FileServerFS(sub)
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("ok")) })
	mux.Handle("GET /assets/", http.StripPrefix("/assets/", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "fonts/") || strings.HasPrefix(r.URL.Path, "vendor/") {
			// Vendored libraries change only when the dashboard is upgraded.
			w.Header().Set("Cache-Control", "public, max-age=86400, immutable")
		} else {
			w.Header().Set("Cache-Control", "no-cache")
		}
		files.ServeHTTP(w, r)
	})))
	// PWA: the worker must live at the root to control the whole app, and
	// both files must always be revalidated so updates reach installed copies.
	mux.HandleFunc("GET /sw.js", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-cache")
		w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
		w.Header().Set("Service-Worker-Allowed", "/")
		http.ServeFileFS(w, r, sub, "sw.js")
	})
	mux.HandleFunc("GET /manifest.webmanifest", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-cache")
		w.Header().Set("Content-Type", "application/manifest+json; charset=utf-8")
		http.ServeFileFS(w, r, sub, "manifest.webmanifest")
	})
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-cache")
		http.ServeFileFS(w, r, sub, "index.html")
	})

	// Before a session.
	mux.Handle("GET /api/state", s.api(s.handleState, false))
	mux.Handle("POST /api/setup", s.api(s.handleSetup, false))
	mux.Handle("POST /api/login", s.api(s.handleLogin, false))
	mux.Handle("POST /api/enroll", s.api(s.handleEnroll, false))
	mux.Handle("POST /api/logout", s.api(s.handleLogout, false))

	// With a session.
	mux.Handle("GET /api/me", s.api(s.handleMe, true))
	mux.Handle("POST /api/account/password", s.api(s.handleAccountPassword, true))
	mux.Handle("POST /api/account/theme", s.api(s.handleAccountTheme, true))
	mux.Handle("POST /api/account/2fa", s.api(s.handleAccount2FA, true))
	mux.Handle("GET /api/account/sessions", s.api(s.handleSessions, true))
	mux.Handle("POST /api/account/sessions/revoke", s.api(s.handleRevoke, true))
	mux.Handle("GET /api/users", s.admin(s.handleUsers))
	mux.Handle("POST /api/users/create", s.admin(s.handleUserCreate))
	mux.Handle("POST /api/users/update", s.admin(s.handleUserUpdate))
	mux.Handle("POST /api/users/delete", s.admin(s.handleUserDelete))
	mux.Handle("GET /api/panel-settings", s.admin(s.handlePanelSettings))
	mux.Handle("POST /api/panel-settings", s.admin(s.handlePanelSettingsSave))
	mux.Handle("/api/a/{action}", s.api(s.handleAgent, true))
	// Halaman AI Router dan Terminal sama-sama memakai katalog model router.
	mux.Handle("GET /api/router/models", s.feature([]string{"airouter", "terminal"}, s.admin(s.handleRouterModels)))
	mux.Handle("/api/term/", s.feature([]string{"terminal"}, s.admin(s.handleTerm)))

	// Notifikasi & bot WhatsApp (hanya bila komponen Notifikasi dipilih).
	notify := func(pattern string, h http.Handler) { mux.Handle(pattern, s.feature([]string{"notify"}, h)) }
	notify("POST /api/wa/inbound", http.HandlerFunc(s.handleWAInbound))
	notify("GET /api/notify/status", s.api(s.handleNotifyStatus, true))
	notify("GET /api/notify/log", s.api(s.handleNotifyLog, true))
	notify("GET /api/notify/config", s.admin(s.handleNotifyConfig))
	notify("POST /api/notify/settings", s.admin(s.handleNotifySettings))
	notify("POST /api/notify/category", s.admin(s.handleNotifyCategoryUpsert))
	notify("POST /api/notify/category/delete", s.admin(s.handleNotifyCategoryDelete))
	notify("POST /api/notify/category/reset", s.admin(s.handleNotifyCategoryReset))
	notify("POST /api/notify/recipient", s.admin(s.handleNotifyRecipientUpsert))
	notify("POST /api/notify/recipient/delete", s.admin(s.handleNotifyRecipientDelete))
	notify("POST /api/notify/test", s.admin(s.handleNotifyTest))
	notify("POST /api/notify/preview", s.admin(s.handleNotifyPreview))
	notify("POST /api/notify/bot", s.admin(s.handleNotifyBotSave))
	notify("POST /api/notify/bot/chat", s.admin(s.handleNotifyBotChat))
	notify("POST /api/notify/bot/chat/clear", s.admin(s.handleNotifyBotChatClear))
	notify("GET /api/notify/bot/chats", s.admin(s.handleNotifyBotChats))
	notify("POST /api/notify/refresh", s.admin(s.handleNotifyRefresh))
	notify("GET /api/notify/wa/status", s.admin(s.handleNotifyWAStatus))
	notify("POST /api/notify/wa/connect", s.admin(s.handleNotifyWAConnect))
	notify("POST /api/notify/wa/pair", s.admin(s.handleNotifyWAPair))
	notify("POST /api/notify/wa/logout", s.admin(s.handleNotifyWALogout))
	notify("POST /api/notify/wa/restart", s.admin(s.handleNotifyWARestart))
	notify("GET /api/notify/wa/groups", s.admin(s.handleNotifyWAGroups))

	// AI Assistant (Chat + tool calling + akun Google).
	assist := func(pattern string, h http.Handler) { mux.Handle(pattern, s.feature([]string{"assistant"}, h)) }
	assist("GET /api/assistant/config", s.admin(s.handleAssistantConfig))
	assist("POST /api/assistant/settings", s.admin(s.handleAssistantSettings))
	assist("GET /api/assistant/chats", s.admin(s.handleAssistantChats))
	assist("POST /api/assistant/chats/new", s.admin(s.handleAssistantChatNew))
	assist("POST /api/assistant/chats/delete", s.admin(s.handleAssistantChatDelete))
	assist("GET /api/assistant/chat", s.admin(s.handleAssistantChatGet))
	assist("POST /api/assistant/chat", s.admin(s.handleAssistantChatSend))
	assist("POST /api/assistant/chat/clear", s.admin(s.handleAssistantChatClear))
	assist("POST /api/assistant/google/connect", s.admin(s.handleAssistantGoogleConnect))
	assist("POST /api/assistant/google/disconnect", s.admin(s.handleAssistantGoogleDisconnect))
	assist("GET /api/assistant/google/callback", http.HandlerFunc(s.handleAssistantGoogleCallback))
	assist("POST /api/assistant/mcp/connect", s.admin(s.handleAssistantMCPConnect))
	assist("POST /api/assistant/mcp/disconnect", s.admin(s.handleAssistantMCPDisconnect))
	assist("POST /api/assistant/mcp/toggle", s.admin(s.handleAssistantMCPToggle))
	assist("POST /api/assistant/mcp/refresh", s.admin(s.handleAssistantMCPRefresh))
	assist("GET /api/assistant/mcp/callback", http.HandlerFunc(s.handleAssistantMCPCallback))

	// Jembatan AI Assistant <-> terminal (Claude Code / CLI) di host yang sama.
	// Autentikasi memakai token Bearer sendiri (bukan cookie sesi); lihat bridge.go.
	assist("/api/bridge/", http.HandlerFunc(s.handleBridge))

	return s.recoverer(s.headers(s.hostCheck(mux)))
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}

func (s *Server) recoverer(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if v := recover(); v != nil {
				if v == http.ErrAbortHandler {
					panic(v)
				}
				s.log.Error("panic", "path", r.URL.Path, "v", v)
				writeErr(w, 500, "kesalahan internal")
			}
		}()
		next.ServeHTTP(w, r)
	})
}

func (s *Server) headers(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", "default-src 'none'; script-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data:; font-src 'self'; connect-src 'self'; manifest-src 'self'; worker-src 'self'; base-uri 'none'; form-action 'self'; frame-ancestors 'none'; object-src 'none'")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("Cross-Origin-Opener-Policy", "same-origin")
		h.Set("Cross-Origin-Resource-Policy", "same-origin")
		h.Set("Permissions-Policy", "camera=(), microphone=(), geolocation=(), payment=(), usb=()")
		if strings.HasPrefix(r.URL.Path, "/api/") {
			h.Set("Cache-Control", "no-store")
		}
		if s.opt.CookieSecure || viaHTTPS(r) {
			h.Set("Strict-Transport-Security", "max-age=63072000")
		}
		next.ServeHTTP(w, r)
	})
}

// hostCheck accepts only loopback names (any port, since an SSH tunnel may use
// another local port) and configured names. A page on another domain that
// re-points its DNS at 127.0.0.1 cannot talk to the panel.
func (s *Server) hostCheck(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		host := strings.ToLower(r.Host)
		name := host
		if h, _, err := net.SplitHostPort(host); err == nil {
			name = h
		}
		name = strings.Trim(name, "[]")
		if r.URL.Path == "/healthz" || name == "localhost" || name == "127.0.0.1" || name == "::1" || s.hosts[host] || s.hosts[name] || s.hostGlob(name) || tailnetIP(name) {
			next.ServeHTTP(w, r)
			return
		}
		writeErr(w, http.StatusMisdirectedRequest, "host tidak dikenal")
	})
}

func (s *Server) hostGlob(name string) bool {
	for _, g := range s.globs {
		if ok, _ := path.Match(g, name); ok {
			return true
		}
	}
	return false
}

// tailnetIP reports whether name is a Tailscale address. An IP literal in the
// Host header cannot come from DNS rebinding, and these ranges are only
// reachable over the tailnet.
func tailnetIP(name string) bool {
	ip, err := netip.ParseAddr(name)
	return err == nil && (tsV4.Contains(ip) || tsV6.Contains(ip))
}

var (
	tsV4 = netip.MustParsePrefix("100.64.0.0/10")
	tsV6 = netip.MustParsePrefix("fd7a:115c:a1e0::/48")
)

// proxySet holds the addresses of trusted reverse proxies, re-resolved every
// 30 s because a recreated container may get a new address.
type proxySet struct {
	names []string
	mu    sync.Mutex
	ips   map[string]bool
	at    time.Time
}

var trusted *proxySet

func newProxySet(list string) *proxySet {
	p := &proxySet{}
	for _, n := range strings.Split(list, ",") {
		if n = strings.TrimSpace(n); n != "" {
			p.names = append(p.names, n)
		}
	}
	if len(p.names) == 0 {
		return nil
	}
	return p
}

func (p *proxySet) has(ip string) bool {
	if p == nil {
		return false
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if time.Since(p.at) > 30*time.Second {
		ips := map[string]bool{}
		for _, n := range p.names {
			if a, err := net.LookupHost(n); err == nil {
				for _, x := range a {
					ips[x] = true
				}
			}
		}
		p.ips, p.at = ips, time.Now()
	}
	return p.ips[ip]
}

func peerIP(r *http.Request) string {
	h, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return h
}

// viaHTTPS reports whether a trusted proxy received the request over HTTPS.
func viaHTTPS(r *http.Request) bool {
	return trusted.has(peerIP(r)) && r.Header.Get("X-Forwarded-Proto") == "https"
}

// sameOrigin checks a state-changing request came from the panel's own page.
func sameOrigin(r *http.Request) bool {
	if sfs := r.Header.Get("Sec-Fetch-Site"); sfs != "" && sfs != "same-origin" {
		return false
	}
	if o := r.Header.Get("Origin"); o != "" {
		u, err := url.Parse(o)
		if err != nil || !strings.EqualFold(u.Host, r.Host) {
			return false
		}
	}
	// A custom header cannot be sent cross-site without a CORS preflight,
	// which the panel never answers.
	return r.Header.Get("X-Requested-With") == "vpsdash"
}

// clientIP is the peer address, or, behind a trusted proxy, the address that
// proxy saw (the last X-Forwarded-For entry, the one it appended itself).
func clientIP(r *http.Request) string {
	h := peerIP(r)
	if xff := r.Header.Get("X-Forwarded-For"); xff != "" && trusted.has(h) {
		last := strings.TrimSpace(xff[strings.LastIndex(xff, ",")+1:])
		if _, err := netip.ParseAddr(last); err == nil {
			return last
		}
	}
	return h
}

type handler func(w http.ResponseWriter, r *http.Request) error

type httpErr struct {
	status int
	msg    string
}

func (e *httpErr) Error() string { return e.msg }

func errf(status int, msg string) error { return &httpErr{status, msg} }

// api wraps an endpoint: rate limit, origin checks, and (if auth) a session.
func (s *Server) api(h handler, auth bool) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ip := clientIP(r)
		if !s.limiter.allow(ip) {
			w.Header().Set("Retry-After", "5")
			writeErr(w, 429, "terlalu banyak permintaan, tunggu sebentar")
			return
		}
		if sfs := r.Header.Get("Sec-Fetch-Site"); sfs != "" && sfs != "same-origin" && sfs != "none" {
			writeErr(w, 403, "permintaan lintas situs ditolak")
			return
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead && !sameOrigin(r) {
			writeErr(w, 403, "permintaan lintas situs ditolak")
			return
		}
		if auth {
			c, _ := r.Cookie(cookieName)
			var tok string
			if c != nil {
				tok = c.Value
			}
			sess, user := s.store.session(tok)
			if user == nil {
				writeErr(w, 401, "sesi berakhir, silakan masuk lagi")
				return
			}
			ctx := context.WithValue(r.Context(), keyUser, user)
			ctx = context.WithValue(ctx, keySession, sess)
			r = r.WithContext(ctx)
		}
		if err := h(w, r); err != nil {
			var he *httpErr
			if errors.As(err, &he) {
				writeErr(w, he.status, he.msg)
				return
			}
			s.log.Warn("handler", "path", r.URL.Path, "err", err)
			writeErr(w, 500, err.Error())
		}
	})
}

func (s *Server) admin(h handler) http.Handler {
	return s.api(func(w http.ResponseWriter, r *http.Request) error {
		if wire.ParseRole(userOf(r).Role) < wire.RoleAdmin {
			return errf(403, "hanya admin")
		}
		return h(w, r)
	}, true)
}

func userOf(r *http.Request) *User {
	u, _ := r.Context().Value(keyUser).(*User)
	return u
}

func sessionOf(r *http.Request) *Session {
	ss, _ := r.Context().Value(keySession).(*Session)
	return ss
}

func decode(r *http.Request, v any) error {
	dec := json.NewDecoder(io.LimitReader(r.Body, 64<<10))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return errf(400, "data tidak valid")
	}
	return nil
}

// note writes a panel event into the agent's audit chain.
func (s *Server) note(r *http.Request, actor, action, target, result, detail string) {
	if s.agent == nil {
		return
	}
	b, _ := json.Marshal(map[string]string{"action": action, "target": target, "result": result, "detail": detail})
	req, err := http.NewRequest(http.MethodPost, wire.AgentBase+"audit.note", bytes.NewReader(b))
	if err != nil {
		return
	}
	req.Header.Set(wire.HActor, actor)
	req.Header.Set(wire.HIP, clientIP(r))
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	resp, err := s.agent.Do(req.WithContext(ctx))
	if err != nil {
		s.log.Warn("audit note failed", "err", err)
		return
	}
	resp.Body.Close()
}

// handleAgent forwards /api/a/{action} to the agent with the caller's
// identity. The agent's registry is the allow-list and enforces roles.
func (s *Server) handleAgent(w http.ResponseWriter, r *http.Request) error {
	u := userOf(r)
	action := r.PathValue("action")
	for _, ch := range action {
		if !(ch >= 'a' && ch <= 'z' || ch == '.' || ch == '_') {
			return errf(404, "aksi tidak dikenal")
		}
	}
	if !s.actionAllowed(action) {
		return errf(404, "fitur ini tidak diaktifkan saat pemasangan")
	}
	var body io.Reader = http.NoBody
	if r.Method != http.MethodGet {
		if action == "files.upload" || action == "backups.upload" {
			body = r.Body // streamed; the agent enforces the size limit
		} else {
			body = io.LimitReader(r.Body, 4<<20)
		}
	}
	u2 := wire.AgentBase + action
	if r.URL.RawQuery != "" {
		u2 += "?" + r.URL.RawQuery
	}
	req, err := http.NewRequestWithContext(r.Context(), r.Method, u2, body)
	if err != nil {
		return err
	}
	if action == "files.upload" || action == "backups.upload" {
		req.ContentLength = r.ContentLength
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(wire.HActor, u.Username)
	req.Header.Set(wire.HRole, u.Role)
	req.Header.Set(wire.HIP, clientIP(r))
	resp, err := s.agent.Do(req)
	if err != nil {
		if r.Context().Err() != nil {
			return nil
		}
		return errf(502, "agent tidak bisa dihubungi: "+err.Error())
	}
	defer resp.Body.Close()
	for _, k := range []string{"Content-Type", "Content-Length", "Content-Disposition"} {
		if v := resp.Header.Get(k); v != "" {
			w.Header().Set(k, v)
		}
	}
	if resp.Header.Get("Content-Disposition") != "" {
		w.Header().Set("Content-Security-Policy", "sandbox")
	}
	w.WriteHeader(resp.StatusCode)
	_, _ = io.Copy(w, resp.Body)
	return nil
}

// rateLimiter is a token bucket per address.
type rateLimiter struct {
	mu    sync.Mutex
	rate  float64
	burst float64
	m     map[string]*bucket
}

type bucket struct {
	tokens float64
	last   time.Time
}

func newRateLimiter(rate, burst float64) *rateLimiter {
	return &rateLimiter{rate: rate, burst: burst, m: map[string]*bucket{}}
}

func (l *rateLimiter) allow(key string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := time.Now()
	b := l.m[key]
	if b == nil {
		if len(l.m) > 5000 {
			l.m = map[string]*bucket{}
		}
		b = &bucket{tokens: l.burst, last: now}
		l.m[key] = b
	}
	b.tokens += now.Sub(b.last).Seconds() * l.rate
	if b.tokens > l.burst {
		b.tokens = l.burst
	}
	b.last = now
	if b.tokens < 1 {
		return false
	}
	b.tokens--
	return true
}
