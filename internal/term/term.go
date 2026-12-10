// Package term runs real terminals for the panel: a login shell (or Claude
// Code) on a pseudo-terminal, as the user the service runs as. It runs on the
// host as that user (a systemd user service, not root) and listens only on a
// unix socket that the panel's uid may open (checked with SO_PEERCRED).
//
// Sessions outlive the browser: output is kept in a ring buffer and replayed
// when a page attaches again, so a phone that drops its connection, or a
// closed tab, does not stop a running Claude Code task.
package term

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"os/user"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

type Options struct {
	Socket    string
	AllowUIDs string // comma list; the service's own uid is always allowed
	UploadDir string
	Log       *slog.Logger
}

const (
	maxSessions = 16
	ringSize    = 1 << 20
	maxUpload   = 50 << 20
	keepExited  = 30 * time.Minute
)

type Server struct {
	opt   Options
	log   *slog.Logger
	acct  account
	mu    sync.Mutex
	sess  map[string]*session
	order int
}

type account struct {
	User, Home, Shell string
	UID               int
}

func lookupAccount() (account, error) {
	u, err := user.Current()
	if err != nil {
		return account{}, err
	}
	a := account{User: u.Username, Home: u.HomeDir, Shell: "/bin/sh"}
	a.UID, _ = strconv.Atoi(u.Uid)
	if f, err := os.Open("/etc/passwd"); err == nil {
		sc := bufio.NewScanner(f)
		for sc.Scan() {
			p := strings.Split(sc.Text(), ":")
			if len(p) >= 7 && p[2] == u.Uid && p[6] != "" {
				a.Shell = p[6]
				break
			}
		}
		f.Close()
	}
	if _, err := os.Stat(a.Shell); err != nil {
		a.Shell = "/bin/sh"
	}
	return a, nil
}

func Run(opt Options) error {
	acct, err := lookupAccount()
	if err != nil {
		return err
	}
	if opt.UploadDir == "" {
		opt.UploadDir = filepath.Join(acct.Home, "vpsdash-uploads")
	}
	s := &Server{opt: opt, log: opt.Log, acct: acct, sess: map[string]*session{}}

	allow := map[uint32]bool{uint32(os.Getuid()): true}
	for _, x := range strings.Split(opt.AllowUIDs, ",") {
		if n, err := strconv.ParseUint(strings.TrimSpace(x), 10, 32); err == nil {
			allow[uint32(n)] = true
		}
	}
	if err := os.MkdirAll(filepath.Dir(opt.Socket), 0o711); err != nil {
		return err
	}
	// The panel (another uid) has to pass through this folder to reach the
	// socket, but must not list or change it.
	_ = os.Chmod(filepath.Dir(opt.Socket), 0o711)
	_ = os.Remove(opt.Socket)
	ln, err := net.Listen("unix", opt.Socket)
	if err != nil {
		return err
	}
	// Anyone may try to connect; the listener keeps only allowed uids.
	if err := os.Chmod(opt.Socket, 0o666); err != nil {
		return err
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
	defer stop()
	go s.sweep(ctx)
	srv := &http.Server{Handler: s.routes(), ReadHeaderTimeout: 10 * time.Second}
	go func() {
		<-ctx.Done()
		s.killAll()
		sctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_ = srv.Shutdown(sctx)
	}()
	s.log.Info("term listening", "socket", opt.Socket, "user", acct.User, "shell", acct.Shell)
	err = srv.Serve(&credListener{Listener: ln, allow: allow, log: s.log})
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}

type credListener struct {
	net.Listener
	allow map[uint32]bool
	log   *slog.Logger
}

func (l *credListener) Accept() (net.Conn, error) {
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
			uid := int64(-1)
			if cred != nil {
				uid = int64(cred.Uid)
			}
			l.log.Warn("refused socket peer", "uid", uid)
			c.Close()
			continue
		}
		return c, nil
	}
}

func (s *Server) routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /info", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, 200, map[string]any{"user": s.acct.User, "home": s.acct.Home, "shell": s.acct.Shell,
			"uploadDir": s.opt.UploadDir, "maxUpload": maxUpload, "claude": s.hasClaude()})
	})
	mux.HandleFunc("GET /sessions", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, 200, map[string]any{"sessions": s.list()})
	})
	mux.HandleFunc("POST /sessions", s.handleCreate)
	mux.HandleFunc("POST /sessions/{id}/kill", func(w http.ResponseWriter, r *http.Request) {
		if !s.kill(r.PathValue("id")) {
			writeErr(w, 404, "sesi tidak ditemukan")
			return
		}
		writeJSON(w, 200, map[string]any{"ok": true})
	})
	mux.HandleFunc("GET /sessions/{id}/attach", s.handleAttach)
	mux.HandleFunc("POST /upload", s.handleUpload)
	return mux
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}

// ---------- sessions ----------

type session struct {
	ID      string    `json:"id"`
	Kind    string    `json:"kind"`
	Title   string    `json:"title"`
	Actor   string    `json:"actor"`
	Started time.Time `json:"started"`
	Order   int       `json:"-"`

	cmd *exec.Cmd
	pty *os.File

	mu       sync.Mutex
	buf      []byte
	clients  map[*client]struct{}
	exited   bool
	code     int
	endedAt  time.Time
	lastSeen time.Time
}

type sessionInfo struct {
	ID      string `json:"id"`
	Kind    string `json:"kind"`
	Title   string `json:"title"`
	Actor   string `json:"actor"`
	Started int64  `json:"started"`
	Alive   bool   `json:"alive"`
	Code    int    `json:"code"`
	Clients int    `json:"clients"`
}

type client struct {
	ch     chan []byte // frames: first byte is the WebSocket opcode
	closed bool
}

func (s *session) info() sessionInfo {
	s.mu.Lock()
	defer s.mu.Unlock()
	return sessionInfo{ID: s.ID, Kind: s.Kind, Title: s.Title, Actor: s.Actor, Started: s.Started.UnixMilli(), Alive: !s.exited, Code: s.code, Clients: len(s.clients)}
}

func (s *Server) list() []sessionInfo {
	s.mu.Lock()
	all := make([]*session, 0, len(s.sess))
	for _, x := range s.sess {
		all = append(all, x)
	}
	s.mu.Unlock()
	sort.Slice(all, func(i, j int) bool { return all[i].Order < all[j].Order })
	out := make([]sessionInfo, 0, len(all))
	for _, x := range all {
		out = append(out, x.info())
	}
	return out
}

func (s *Server) hasClaude() bool {
	for _, p := range []string{filepath.Join(s.acct.Home, ".local/bin/claude"), "/usr/local/bin/claude", "/usr/bin/claude"} {
		if fi, err := os.Stat(p); err == nil && !fi.IsDir() {
			return true
		}
	}
	return false
}

func randomID() string {
	b := make([]byte, 6)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// env is the service's environment without systemd's own variables, plus
// what a terminal needs.
func (s *Server) env() []string {
	drop := map[string]bool{"INVOCATION_ID": true, "JOURNAL_STREAM": true, "NOTIFY_SOCKET": true, "MANAGERPID": true,
		"SYSTEMD_EXEC_PID": true, "LISTEN_PID": true, "LISTEN_FDS": true, "LISTEN_FDNAMES": true, "MEMORY_PRESSURE_WATCH": true,
		"MEMORY_PRESSURE_WRITE": true, "VD_TERM_SOCKET": true, "VD_TERM_ALLOW_UIDS": true, "VD_UPLOAD_DIR": true}
	var out []string
	hasLang := false
	for _, kv := range os.Environ() {
		k, _, _ := strings.Cut(kv, "=")
		if drop[k] || k == "TERM" || k == "COLORTERM" || k == "HOME" || k == "USER" || k == "LOGNAME" || k == "SHELL" {
			continue
		}
		if k == "LANG" {
			hasLang = true
		}
		out = append(out, kv)
	}
	if !hasLang {
		out = append(out, "LANG=C.UTF-8")
	}
	return append(out, "TERM=xterm-256color", "COLORTERM=truecolor", "HOME="+s.acct.Home, "USER="+s.acct.User,
		"LOGNAME="+s.acct.User, "SHELL="+s.acct.Shell, "VPSDASH_TERM=1")
}

type createReq struct {
	Kind  string `json:"kind"`
	Title string `json:"title"`
	Cols  int    `json:"cols"`
	Rows  int    `json:"rows"`
}

func (s *Server) handleCreate(w http.ResponseWriter, r *http.Request) {
	var q createReq
	dec := json.NewDecoder(io.LimitReader(r.Body, 16<<10))
	if err := dec.Decode(&q); err != nil {
		writeErr(w, 400, "data tidak valid")
		return
	}
	sess, err := s.create(q, r.Header.Get("X-VD-Actor"))
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	writeJSON(w, 200, sess.info())
}

func (s *Server) create(q createReq, actor string) (*session, error) {
	args := []string{"-l"}
	title := "Shell"
	switch q.Kind {
	case "shell", "":
		q.Kind = "shell"
	case "claude":
		// Claude Code as a child of a login shell (so PATH and profile are
		// as over SSH); when it exits, the shell stays.
		args = []string{"-l", "-c", "claude; exec \"$SHELL\" -l"}
		title = "Claude Code"
	default:
		return nil, fmt.Errorf("jenis sesi tidak dikenal")
	}
	if t := strings.TrimSpace(q.Title); t != "" {
		if len(t) > 40 {
			t = t[:40]
		}
		title = t
	}
	s.mu.Lock()
	live := 0
	for _, x := range s.sess {
		if x.info().Alive {
			live++
		}
	}
	s.mu.Unlock()
	if live >= maxSessions {
		return nil, fmt.Errorf("sudah ada %d sesi aktif; tutup salah satu dulu", maxSessions)
	}

	master, slave, err := openPTY()
	if err != nil {
		return nil, fmt.Errorf("pty: %v", err)
	}
	cols, rows := q.Cols, q.Rows
	if cols < 10 || rows < 4 {
		cols, rows = 120, 32
	}
	_ = setSize(master, cols, rows)
	cmd := exec.Command(s.acct.Shell, args...)
	cmd.Dir = s.acct.Home
	cmd.Env = s.env()
	cmd.Stdin, cmd.Stdout, cmd.Stderr = slave, slave, slave
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true, Setctty: true, Ctty: 0}
	if err := cmd.Start(); err != nil {
		master.Close()
		slave.Close()
		return nil, fmt.Errorf("gagal menjalankan shell: %v", err)
	}
	slave.Close()

	s.mu.Lock()
	s.order++
	sess := &session{ID: randomID(), Kind: q.Kind, Title: title, Actor: actor, Started: time.Now(), Order: s.order,
		cmd: cmd, pty: master, clients: map[*client]struct{}{}, lastSeen: time.Now()}
	s.sess[sess.ID] = sess
	s.mu.Unlock()
	s.log.Info("session start", "id", sess.ID, "kind", q.Kind, "actor", actor, "pid", cmd.Process.Pid)

	go sess.pump()
	return sess, nil
}

// pump copies terminal output to the ring buffer and attached pages, then
// records the exit.
func (s *session) pump() {
	b := make([]byte, 64<<10)
	for {
		n, err := s.pty.Read(b)
		if n > 0 {
			s.output(append([]byte(nil), b[:n]...))
		}
		if err != nil {
			break
		}
	}
	code := 0
	if err := s.cmd.Wait(); err != nil {
		var ee *exec.ExitError
		if errors.As(err, &ee) {
			code = ee.ExitCode()
		} else {
			code = -1
		}
	}
	s.pty.Close()
	ev, _ := json.Marshal(map[string]any{"type": "exit", "code": code})
	s.mu.Lock()
	s.exited, s.code, s.endedAt = true, code, time.Now()
	for c := range s.clients {
		c.send(append([]byte{opText}, ev...))
		c.end()
	}
	s.clients = map[*client]struct{}{}
	s.mu.Unlock()
}

func (s *session) output(p []byte) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.buf = append(s.buf, p...)
	if len(s.buf) > ringSize {
		cut := len(s.buf) - ringSize
		// Start the kept part at a line break, so replay does not begin in
		// the middle of an escape sequence.
		if i := indexByteFrom(s.buf, '\n', cut, cut+4096); i >= 0 {
			cut = i + 1
		}
		s.buf = append([]byte(nil), s.buf[cut:]...)
	}
	// One frame, shared by every attached page: the bytes are read-only after
	// this point, so this saves a copy and an allocation per client per read.
	frame := append([]byte{opBinary}, p...)
	for c := range s.clients {
		if !c.send(frame) {
			delete(s.clients, c)
		}
	}
}

func indexByteFrom(b []byte, c byte, from, to int) int {
	if to > len(b) {
		to = len(b)
	}
	for i := from; i < to; i++ {
		if b[i] == c {
			return i
		}
	}
	return -1
}

// send queues one frame (first byte = opcode). A page that cannot keep up is
// dropped; it reconnects and gets the replay.
func (c *client) send(frame []byte) bool {
	if c.closed {
		return false
	}
	select {
	case c.ch <- frame:
		return true
	default:
		c.end()
		return false
	}
}

func (c *client) end() {
	if !c.closed {
		c.closed = true
		close(c.ch)
	}
}

func (s *Server) get(id string) *session {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.sess[id]
}

// kill ends a running session (hang-up to its process group, then kill), or
// removes an exited one from the list.
func (s *Server) kill(id string) bool {
	sess := s.get(id)
	if sess == nil {
		return false
	}
	sess.mu.Lock()
	exited := sess.exited
	sess.mu.Unlock()
	if exited {
		s.mu.Lock()
		delete(s.sess, id)
		s.mu.Unlock()
		return true
	}
	pid := sess.cmd.Process.Pid
	_ = syscall.Kill(-pid, syscall.SIGHUP)
	go func() {
		time.Sleep(3 * time.Second)
		sess.mu.Lock()
		done := sess.exited
		sess.mu.Unlock()
		if !done {
			_ = syscall.Kill(-pid, syscall.SIGKILL)
		}
	}()
	s.mu.Lock()
	delete(s.sess, id)
	s.mu.Unlock()
	return true
}

func (s *Server) killAll() {
	s.mu.Lock()
	ids := make([]string, 0, len(s.sess))
	for id := range s.sess {
		ids = append(ids, id)
	}
	s.mu.Unlock()
	for _, id := range ids {
		s.kill(id)
	}
}

// sweep forgets sessions that ended a while ago and nobody is watching.
func (s *Server) sweep(ctx context.Context) {
	t := time.NewTicker(time.Minute)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		s.mu.Lock()
		for id, x := range s.sess {
			x.mu.Lock()
			old := x.exited && len(x.clients) == 0 && time.Since(x.endedAt) > keepExited
			x.mu.Unlock()
			if old {
				delete(s.sess, id)
			}
		}
		s.mu.Unlock()
	}
}

type ctrlMsg struct {
	Type string `json:"type"`
	Cols int    `json:"cols"`
	Rows int    `json:"rows"`
}

func (s *Server) handleAttach(w http.ResponseWriter, r *http.Request) {
	sess := s.get(r.PathValue("id"))
	if sess == nil {
		writeErr(w, 404, "sesi tidak ditemukan")
		return
	}
	ws, err := wsUpgrade(w, r)
	if err != nil {
		return
	}
	defer ws.close()
	c := &client{ch: make(chan []byte, 1024)}

	sess.mu.Lock()
	replay := append([]byte(nil), sess.buf...)
	exited, code := sess.exited, sess.code
	c.ch <- append([]byte{opBinary}, replay...)
	if exited {
		ev, _ := json.Marshal(map[string]any{"type": "exit", "code": code})
		c.ch <- append([]byte{opText}, ev...)
		c.end()
	} else {
		sess.clients[c] = struct{}{}
	}
	sess.lastSeen = time.Now()
	sess.mu.Unlock()

	done := make(chan struct{})
	go func() {
		defer close(done)
		ping := time.NewTicker(25 * time.Second)
		defer ping.Stop()
		for {
			select {
			case f, ok := <-c.ch:
				if !ok {
					_ = ws.write(opClose, nil)
					ws.close()
					return
				}
				if err := ws.write(f[0], f[1:]); err != nil {
					ws.close()
					return
				}
			case <-ping.C:
				if err := ws.write(opPing, nil); err != nil {
					ws.close()
					return
				}
			}
		}
	}()

	for {
		op, msg, err := ws.read()
		if err != nil {
			break
		}
		if exited {
			continue
		}
		switch op {
		case opBinary:
			if _, err := sess.pty.Write(msg); err != nil {
				break
			}
		case opText:
			var m ctrlMsg
			if json.Unmarshal(msg, &m) == nil && m.Type == "resize" {
				_ = setSize(sess.pty, m.Cols, m.Rows)
			}
		}
	}
	sess.mu.Lock()
	if _, ok := sess.clients[c]; ok {
		delete(sess.clients, c)
		c.end()
	}
	sess.lastSeen = time.Now()
	sess.mu.Unlock()
	ws.close()
	<-done
}

// ---------- uploads ----------

var unsafeName = regexp.MustCompile(`[^A-Za-z0-9._-]+`)

func cleanName(n string) string {
	n = filepath.Base(strings.ReplaceAll(n, "\\", "/"))
	n = unsafeName.ReplaceAllString(n, "-")
	n = strings.Trim(n, ".-")
	if len(n) > 80 {
		ext := filepath.Ext(n)
		if len(ext) > 10 {
			ext = ""
		}
		n = n[:80-len(ext)] + ext
	}
	if n == "" {
		n = "file"
	}
	return n
}

// handleUpload stores a file (typically a screenshot pasted into the
// terminal) under the upload folder and returns its path, which the page
// then types into the terminal.
func (s *Server) handleUpload(w http.ResponseWriter, r *http.Request) {
	if r.ContentLength > maxUpload {
		writeErr(w, 413, fmt.Sprintf("file lebih dari %d MB", maxUpload>>20))
		return
	}
	now := time.Now()
	dir := filepath.Join(s.opt.UploadDir, now.Format("2006-01-02"))
	if err := os.MkdirAll(dir, 0o700); err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	base := now.Format("150405") + "-" + cleanName(r.URL.Query().Get("name"))
	var f *os.File
	var full string
	for i := 1; i < 100; i++ {
		name := base
		if i > 1 {
			ext := filepath.Ext(base)
			name = strings.TrimSuffix(base, ext) + "-" + strconv.Itoa(i) + ext
		}
		full = filepath.Join(dir, name)
		var err error
		f, err = os.OpenFile(full, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if err == nil {
			break
		}
		if !os.IsExist(err) {
			writeErr(w, 500, err.Error())
			return
		}
	}
	if f == nil {
		writeErr(w, 409, "nama file bentrok")
		return
	}
	n, err := io.Copy(f, io.LimitReader(r.Body, maxUpload+1))
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil || n > maxUpload || n == 0 {
		os.Remove(full)
		msg := "upload gagal"
		switch {
		case n > maxUpload:
			msg = fmt.Sprintf("file lebih dari %d MB", maxUpload>>20)
		case n == 0 && err == nil:
			msg = "file kosong"
		case err != nil:
			msg = "upload gagal: " + err.Error()
		}
		writeErr(w, 400, msg)
		return
	}
	head := make([]byte, 512)
	if rf, err := os.Open(full); err == nil {
		k, _ := io.ReadFull(rf, head)
		head = head[:k]
		rf.Close()
	}
	s.log.Info("upload", "path", full, "size", n, "actor", r.Header.Get("X-VD-Actor"))
	writeJSON(w, 200, map[string]any{"path": full, "size": n, "type": http.DetectContentType(head)})
}
