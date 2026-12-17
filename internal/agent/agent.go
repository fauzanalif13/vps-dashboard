// Package agent performs a closed list of named actions on the host. It opens
// no network port: it serves HTTP on a unix socket that only the panel's user
// may connect to, and writes every changing or sensitive action to the
// hash-chained audit log before it runs.
package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"vpsdash/internal/wire"
)

type Options struct {
	Socket     string
	DataDir    string
	HostPrefix string // where the host's / is mounted, e.g. /host
	DockerSock string
	PanelUID   string
	SocketGID  string
	Self       string
	Log        *slog.Logger
}

// Audit levels of an action.
const (
	auditNone      = 0 // routine reads (lists, metrics)
	auditSensitive = 1 // reads that reveal content: written after they run
	auditChange    = 2 // changes: written before they run, and the outcome after
)

// Action is one entry of the closed registry.
type Action struct {
	Name   string
	Min    wire.Role
	Audit  int
	Method string // GET for downloads, POST otherwise
	// Stream actions write the response themselves (downloads, uploads).
	Stream bool
	// Body is the most bytes read as parameters; 0 means 1 MiB.
	Body    int64
	Timeout time.Duration
	Target  func(p json.RawMessage) string
	Run     func(c *Call, p json.RawMessage) (any, error)
}

// Call is the context of one action.
type Call struct {
	Ctx   context.Context
	Actor string
	Role  wire.Role
	IP    string
	R     *http.Request
	W     http.ResponseWriter
	A     *Agent
}

// Error is an error whose message is shown to the user.
type Error struct {
	Status int
	Msg    string
}

func (e *Error) Error() string { return e.Msg }

func bad(format string, a ...any) error {
	return &Error{http.StatusBadRequest, fmt.Sprintf(format, a...)}
}
func denied(format string, a ...any) error {
	return &Error{http.StatusForbidden, fmt.Sprintf(format, a...)}
}
func notFound(format string, a ...any) error {
	return &Error{http.StatusNotFound, fmt.Sprintf(format, a...)}
}
func conflict(format string, a ...any) error {
	return &Error{http.StatusConflict, fmt.Sprintf(format, a...)}
}

type Agent struct {
	opt     Options
	log     *slog.Logger
	cfg     *configStore
	audit   *Audit
	docker  *Docker
	metrics *Metrics
	mon     *Monitor
	backups *backupRunner
	actions map[string]*Action
	self    map[string]bool
	owners  *owners
	provMu  sync.Mutex
	notes   *noteLog
}

func (a *Agent) host(p string) string { return a.opt.HostPrefix + p }

func (a *Agent) register(acts ...*Action) {
	for _, x := range acts {
		if _, dup := a.actions[x.Name]; dup {
			panic("duplicate action " + x.Name)
		}
		if x.Method == "" {
			x.Method = http.MethodPost
		}
		if x.Timeout == 0 {
			x.Timeout = 60 * time.Second
		}
		a.actions[x.Name] = x
	}
}

func Run(opt Options) error {
	if err := os.MkdirAll(opt.DataDir, 0o700); err != nil {
		return err
	}
	cfg, err := loadConfig(opt.DataDir)
	if err != nil {
		return err
	}
	au, err := openAudit(opt.DataDir)
	if err != nil {
		return err
	}
	a := &Agent{opt: opt, log: opt.Log, cfg: cfg, audit: au, actions: map[string]*Action{}, self: map[string]bool{}}
	nl, err := openNoteLog(opt.DataDir)
	if err != nil {
		return err
	}
	a.notes = nl
	for _, s := range strings.Split(opt.Self, ",") {
		if s = strings.TrimSpace(s); s != "" {
			a.self[s] = true
		}
	}
	a.docker = newDocker(opt.DockerSock)
	a.metrics = newMetrics(a)
	a.mon = newMonitor(a)
	a.owners = newOwners(a.host("/etc"))
	a.backups = newBackupRunner(a)
	a.registerSystem()
	a.registerMonitor()
	a.registerDocker()
	a.registerFiles()
	a.registerDB()
	a.registerBackups()
	a.registerSettings()
	a.registerClean()
	a.registerRouter()
	a.registerClaudeTrust()
	a.registerProviders()
	a.registerNotify()

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
	defer stop()
	go a.metrics.loop(ctx)
	go a.mon.loop(ctx)
	go a.backups.loop(ctx)

	ln, err := listenSocket(opt)
	if err != nil {
		return err
	}
	srv := &http.Server{Handler: a, ReadHeaderTimeout: 10 * time.Second}
	a.audit.Append("agent", "agent.start", opt.Socket, "", "ok", "")
	a.log.Info("agent listening", "socket", opt.Socket, "actions", len(a.actions))
	go func() {
		<-ctx.Done()
		sctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = srv.Shutdown(sctx)
	}()
	if err := srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

func listenSocket(opt Options) (net.Listener, error) {
	if err := os.MkdirAll(filepath.Dir(opt.Socket), 0o750); err != nil {
		return nil, err
	}
	_ = os.Remove(opt.Socket)
	ln, err := net.Listen("unix", opt.Socket)
	if err != nil {
		return nil, err
	}
	gid, _ := strconv.Atoi(opt.SocketGID)
	if gid > 0 {
		_ = os.Chown(filepath.Dir(opt.Socket), 0, gid)
		_ = os.Chown(opt.Socket, 0, gid)
	}
	_ = os.Chmod(filepath.Dir(opt.Socket), 0o750)
	if err := os.Chmod(opt.Socket, 0o660); err != nil {
		return nil, err
	}
	uid, _ := strconv.Atoi(opt.PanelUID)
	return &peerListener{Listener: ln, allow: map[uint32]bool{0: true, uint32(uid): true}, log: opt.Log}, nil
}

// peerListener drops connections from any user but root and the panel.
type peerListener struct {
	net.Listener
	allow map[uint32]bool
	log   *slog.Logger
}

func (l *peerListener) Accept() (net.Conn, error) {
	for {
		c, err := l.Listener.Accept()
		if err != nil {
			return nil, err
		}
		uc, ok := c.(*net.UnixConn)
		if !ok {
			c.Close()
			continue
		}
		raw, err := uc.SyscallConn()
		if err != nil {
			c.Close()
			continue
		}
		var cred *syscall.Ucred
		var cerr error
		_ = raw.Control(func(fd uintptr) {
			cred, cerr = syscall.GetsockoptUcred(int(fd), syscall.SOL_SOCKET, syscall.SO_PEERCRED)
		})
		if cerr != nil || cred == nil || !l.allow[cred.Uid] {
			l.log.Warn("refused socket peer", "uid", func() int64 {
				if cred == nil {
					return -1
				}
				return int64(cred.Uid)
			}())
			c.Close()
			continue
		}
		return c, nil
	}
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func (a *Agent) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	defer func() {
		if v := recover(); v != nil {
			a.log.Error("panic", "path", r.URL.Path, "v", fmt.Sprint(v))
			writeJSON(w, 500, map[string]string{"error": "kesalahan internal agent"})
		}
	}()
	name := strings.TrimPrefix(r.URL.Path, "/v1/")
	act := a.actions[name]
	if act == nil {
		writeJSON(w, 404, map[string]string{"error": "aksi tidak dikenal"})
		return
	}
	if r.Method != act.Method {
		writeJSON(w, 405, map[string]string{"error": "metode tidak diizinkan"})
		return
	}
	if act.Stream {
		w = &trackWriter{ResponseWriter: w}
	}
	c := &Call{Actor: r.Header.Get(wire.HActor), Role: wire.ParseRole(r.Header.Get(wire.HRole)), IP: r.Header.Get(wire.HIP), R: r, W: w, A: a}
	if c.Actor == "" {
		c.Actor = "-"
	}
	// Parameters: the JSON body, or ?p= for GET and streaming uploads.
	var p json.RawMessage
	if q := r.URL.Query().Get("p"); q != "" || act.Method == http.MethodGet || act.Stream {
		p = json.RawMessage(q)
	} else {
		limit := act.Body
		if limit == 0 {
			limit = 1 << 20
		}
		b, err := io.ReadAll(io.LimitReader(r.Body, limit+1))
		if err != nil {
			writeJSON(w, 400, map[string]string{"error": "body tidak terbaca"})
			return
		}
		if int64(len(b)) > limit {
			writeJSON(w, 413, map[string]string{"error": "data terlalu besar"})
			return
		}
		p = b
	}
	if len(p) == 0 {
		p = json.RawMessage("{}")
	}
	target := ""
	if act.Target != nil {
		target = act.Target(p)
	}
	if c.Role < act.Min {
		a.audit.Append(c.Actor, name, target, c.IP, "denied", "role "+c.Role.String())
		writeJSON(w, 403, map[string]string{"error": "peran Anda (" + c.Role.String() + ") tidak boleh melakukan ini"})
		return
	}
	if act.Audit == auditChange {
		a.audit.Append(c.Actor, name, target, c.IP, "begin", "")
	}
	ctx, cancel := context.WithTimeout(r.Context(), act.Timeout)
	defer cancel()
	c.Ctx = ctx
	res, err := act.Run(c, p)
	if err != nil {
		var ue *Error
		status, msg := 500, err.Error()
		if errors.As(err, &ue) {
			status = ue.Status
		} else if errors.Is(err, context.DeadlineExceeded) {
			status, msg = 504, "waktu habis"
		} else {
			a.log.Warn("action failed", "action", name, "err", err)
		}
		if act.Audit != auditNone {
			a.audit.Append(c.Actor, name, target, c.IP, "failed", msg)
		}
		if !act.Stream || !headerWritten(w) {
			writeJSON(w, status, map[string]string{"error": msg})
		}
		return
	}
	if act.Audit != auditNone {
		a.audit.Append(c.Actor, name, target, c.IP, "ok", "")
	}
	if act.Stream {
		return
	}
	writeJSON(w, 200, map[string]any{"data": res})
}

// trackWriter lets a streaming action's error path know whether bytes went out.
type trackWriter struct {
	http.ResponseWriter
	wrote bool
}

func (t *trackWriter) WriteHeader(code int) { t.wrote = true; t.ResponseWriter.WriteHeader(code) }
func (t *trackWriter) Write(b []byte) (int, error) {
	t.wrote = true
	return t.ResponseWriter.Write(b)
}
func (t *trackWriter) Flush() {
	if f, ok := t.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

func headerWritten(w http.ResponseWriter) bool {
	if t, ok := w.(*trackWriter); ok {
		return t.wrote
	}
	return false
}

func decode(p json.RawMessage, v any) error {
	dec := json.NewDecoder(strings.NewReader(string(p)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return bad("parameter tidak valid: %v", err)
	}
	return nil
}

// field reads one string field for audit targets.
func field(p json.RawMessage, names ...string) string {
	var m map[string]any
	if json.Unmarshal(p, &m) != nil {
		return "?"
	}
	var parts []string
	for _, n := range names {
		if v, ok := m[n]; ok && v != nil {
			s := fmt.Sprint(v)
			if len(s) > 200 {
				s = s[:200] + "…"
			}
			parts = append(parts, s)
		}
	}
	return strings.Join(parts, ":")
}
