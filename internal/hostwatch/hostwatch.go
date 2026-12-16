// Package hostwatch runs as a small systemd user service on the host (same
// user as the terminal service). It reads /proc to follow the real terminal
// sessions started by vpsdash-term, follows Claude Code transcripts, and
// accepts Claude Code hook payloads on a unix socket. The panel polls it for
// live terminal progress and Claude summaries; the socket lives in the same
// directory already mounted read-only into the panel.
package hostwatch

import (
	"bufio"
	"context"
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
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
)

type Options struct {
	Socket    string
	StateDir  string
	AllowUIDs string
	Log       *slog.Logger
}

type Event struct {
	Seq    int64             `json:"seq"`
	TS     int64             `json:"ts"`
	Cat    string            `json:"cat"`
	Event  string            `json:"event"`
	Title  string            `json:"title"`
	Detail string            `json:"detail,omitempty"`
	Data   map[string]string `json:"data,omitempty"`
}

type TerminalSession struct {
	ID           string  `json:"id"`
	PID          int     `json:"pid"`
	Kind         string  `json:"kind"` // claude | shell
	KindLabel    string  `json:"kind_label"`
	CWD          string  `json:"cwd"`
	Command      string  `json:"command"`
	Active       string  `json:"active,omitempty"`
	Model        string  `json:"model,omitempty"`
	Status       string  `json:"status"` // aktif | menunggu
	Started      int64   `json:"started"`
	Elapsed      int64   `json:"elapsed"`
	CPU          float64 `json:"cpu"`
	Procs        int     `json:"procs"`
	LastActivity int64   `json:"last_activity,omitempty"`
	LastSummary  string  `json:"last_summary,omitempty"`
}

type Snapshot struct {
	Now      int64             `json:"now"`
	Latest   int64             `json:"latest"`
	Events   []Event           `json:"events"`
	Sessions []TerminalSession `json:"sessions"`
}

type eventLog struct {
	mu     sync.Mutex
	path   string
	seq    int64
	events []Event
}

const eventKeep = 1000

func openEventLog(dir string) (*eventLog, error) {
	l := &eventLog{path: filepath.Join(dir, "events.jsonl")}
	f, err := os.Open(l.path)
	if err == nil {
		sc := bufio.NewScanner(f)
		sc.Buffer(make([]byte, 64*1024), 2<<20)
		for sc.Scan() {
			var e Event
			if json.Unmarshal(sc.Bytes(), &e) != nil || e.Seq <= 0 {
				continue
			}
			if e.Seq > l.seq {
				l.seq = e.Seq
			}
			l.events = append(l.events, e)
		}
		_ = f.Close()
		if len(l.events) > eventKeep {
			l.events = append([]Event(nil), l.events[len(l.events)-eventKeep:]...)
		}
	} else if !os.IsNotExist(err) {
		return nil, err
	}
	return l, nil
}

func (l *eventLog) emit(cat, event, title, detail string, data map[string]string) Event {
	if data == nil {
		data = map[string]string{}
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.seq++
	e := Event{Seq: l.seq, TS: time.Now().Unix(), Cat: cat, Event: event, Title: title, Detail: detail, Data: data}
	l.events = append(l.events, e)
	if len(l.events) > eventKeep {
		l.events = append([]Event(nil), l.events[len(l.events)-eventKeep:]...)
	}
	if f, err := os.OpenFile(l.path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600); err == nil {
		if b, err := json.Marshal(e); err == nil {
			_, _ = f.Write(append(b, '\n'))
		}
		_ = f.Close()
	}
	if l.seq%100 == 0 {
		l.compactLocked()
	}
	return e
}

func (l *eventLog) compactLocked() {
	tmp := l.path + ".tmp"
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return
	}
	w := bufio.NewWriter(f)
	for _, e := range l.events {
		if b, err := json.Marshal(e); err == nil {
			_, _ = w.Write(append(b, '\n'))
		}
	}
	ok := w.Flush() == nil
	_ = f.Close()
	if ok {
		_ = os.Rename(tmp, l.path)
	} else {
		_ = os.Remove(tmp)
	}
}

func (l *eventLog) latest() int64 {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.seq
}

func (l *eventLog) after(after int64) []Event {
	l.mu.Lock()
	defer l.mu.Unlock()
	out := []Event{}
	if after < 0 {
		return out
	}
	for _, e := range l.events {
		if e.Seq > after {
			out = append(out, e)
		}
	}
	return out
}

type watcher struct {
	opt             Options
	log             *slog.Logger
	events          *eventLog
	mu              sync.Mutex
	sessions        []TerminalSession
	seen            map[int]TerminalSession // root pid -> last info
	prevCPU         map[int]uint64
	lastScan        time.Time
	scanMu          sync.Mutex
	summaryDedup    map[string]string // claude session id -> hash of last forwarded summary
	claudeDir       string
	transcriptCache map[string]transcriptCache
}

func Run(opt Options) error {
	if opt.StateDir == "" {
		home, _ := os.UserHomeDir()
		opt.StateDir = filepath.Join(home, ".local", "state", "vpsdash-notify")
	}
	if opt.Socket == "" {
		home, _ := os.UserHomeDir()
		opt.Socket = filepath.Join(home, ".local", "state", "vpsdash-term", "notify.sock")
	}
	if err := os.MkdirAll(opt.StateDir, 0o700); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(opt.Socket), 0o711); err != nil {
		return err
	}
	ev, err := openEventLog(opt.StateDir)
	if err != nil {
		return err
	}
	home, _ := os.UserHomeDir()
	w := &watcher{opt: opt, log: opt.Log, events: ev, seen: map[int]TerminalSession{}, prevCPU: map[int]uint64{},
		summaryDedup: map[string]string{}, claudeDir: filepath.Join(home, ".claude")}
	// First scan is a baseline: existing sessions are shown but not announced.
	w.scan(false)

	allow := map[uint32]bool{uint32(os.Getuid()): true}
	for _, x := range strings.Split(opt.AllowUIDs, ",") {
		if n, err := strconv.ParseUint(strings.TrimSpace(x), 10, 32); err == nil {
			allow[uint32(n)] = true
		}
	}
	_ = os.Remove(opt.Socket)
	ln, err := net.Listen("unix", opt.Socket)
	if err != nil {
		return err
	}
	_ = os.Chmod(opt.Socket, 0o666)

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
	defer stop()
	go func() {
		t := time.NewTicker(2 * time.Second)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				w.scan(true)
			}
		}
	}()

	srv := &http.Server{Handler: w.routes(), ReadHeaderTimeout: 10 * time.Second}
	go func() {
		<-ctx.Done()
		sctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_ = srv.Shutdown(sctx)
	}()
	w.log.Info("hostwatch listening", "socket", opt.Socket)
	err = srv.Serve(&credListener{Listener: ln, allow: allow, log: opt.Log})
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
			c.Close()
			continue
		}
		return c, nil
	}
}

func (w *watcher) routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /health", func(rw http.ResponseWriter, r *http.Request) {
		writeJSON(rw, 200, map[string]any{"ok": true})
	})
	mux.HandleFunc("GET /snapshot", w.handleSnapshot)
	mux.HandleFunc("POST /hook/claude", w.handleClaudeHook)
	return mux
}

func writeJSON(rw http.ResponseWriter, status int, v any) {
	rw.Header().Set("Content-Type", "application/json; charset=utf-8")
	rw.WriteHeader(status)
	_ = json.NewEncoder(rw).Encode(v)
}

func (w *watcher) handleSnapshot(rw http.ResponseWriter, r *http.Request) {
	after := int64(-1)
	if s := r.URL.Query().Get("after"); s != "" {
		if n, err := strconv.ParseInt(s, 10, 64); err == nil {
			after = n
		}
	}
	w.mu.Lock()
	sessions := append([]TerminalSession(nil), w.sessions...)
	w.mu.Unlock()
	writeJSON(rw, 200, Snapshot{Now: time.Now().Unix(), Latest: w.events.latest(), Events: w.events.after(after), Sessions: sessions})
}

type claudeHookReq struct {
	HookEventName  string `json:"hook_event_name"`
	SessionID      string `json:"session_id"`
	TranscriptPath string `json:"transcript_path"`
	Cwd            string `json:"cwd"`
	Message        string `json:"message"`
	StopHookActive bool   `json:"stop_hook_active"`
}

func (w *watcher) handleClaudeHook(rw http.ResponseWriter, r *http.Request) {
	var q claudeHookReq
	dec := json.NewDecoder(http.MaxBytesReader(rw, r.Body, 2<<20))
	if err := dec.Decode(&q); err != nil {
		writeJSON(rw, 400, map[string]string{"error": "JSON tidak valid"})
		return
	}
	switch q.HookEventName {
	case "Stop":
		text := lastAssistantText(q.TranscriptPath)
		if strings.TrimSpace(text) == "" {
			writeJSON(rw, 200, map[string]any{"ok": true, "skipped": "ringkasan kosong"})
			return
		}
		sum := text
		if rs := []rune(sum); len(rs) > 3500 {
			sum = string(rs[:3500]) + "…"
		}
		h := sha1.Sum([]byte(q.SessionID + "|" + sum))
		hash := hex.EncodeToString(h[:])
		w.mu.Lock()
		if w.summaryDedup[q.SessionID] == hash {
			w.mu.Unlock()
			writeJSON(rw, 200, map[string]any{"ok": true, "skipped": "duplikat"})
			return
		}
		w.summaryDedup[q.SessionID] = hash
		w.mu.Unlock()
		cwd := q.Cwd
		if cwd == "" && q.TranscriptPath != "" {
			cwd = w.cwdForTranscript(q.TranscriptPath)
		}
		proj := filepath.Base(cwd)
		if proj == "" || proj == "." || proj == "/" {
			proj = "VPS"
		}
		w.events.emit("claude", "summary", "Ringkasan Claude Code", sum, map[string]string{
			"judul": "Ringkasan Claude Code", "ringkasan": sum, "pesan": "", "proyek": proj,
			"lokasi": cwd, "sesi": q.SessionID, "cuplikan": firstLine(sum),
		})
		// refresh sessions so last_summary is visible immediately
		w.scan(true)
		writeJSON(rw, 200, map[string]any{"ok": true})
	case "Notification":
		msg := strings.TrimSpace(q.Message)
		if msg == "" {
			msg = "Claude Code membutuhkan perhatian."
		}
		cwd := q.Cwd
		proj := filepath.Base(cwd)
		if proj == "" || proj == "." || proj == "/" {
			proj = "VPS"
		}
		w.events.emit("claude", "notice", "Pemberitahuan Claude Code", msg, map[string]string{
			"judul": "Pemberitahuan Claude Code", "pesan": msg, "ringkasan": "", "proyek": proj,
			"lokasi": cwd, "sesi": q.SessionID, "cuplikan": msg,
		})
		writeJSON(rw, 200, map[string]any{"ok": true})
	default:
		writeJSON(rw, 200, map[string]any{"ok": true, "skipped": "event tidak dipakai"})
	}
}

func (w *watcher) cwdForTranscript(path string) string {
	base := filepath.Base(filepath.Dir(path))
	if strings.HasPrefix(base, "-") {
		return strings.ReplaceAll(base, "-", "/")
	}
	return ""
}

func firstLine(s string) string {
	for _, l := range strings.Split(s, "\n") {
		if l = strings.TrimSpace(l); l != "" {
			if rs := []rune(l); len(rs) > 180 {
				return string(rs[:180]) + "…"
			}
			return l
		}
	}
	return ""
}

func humanDuration(sec int64) string {
	if sec < 0 {
		sec = 0
	}
	d, h, m, s := sec/86400, (sec%86400)/3600, (sec%3600)/60, sec%60
	switch {
	case d > 0:
		return fmt.Sprintf("%d hari %d jam", d, h)
	case h > 0:
		return fmt.Sprintf("%d jam %d mnt", h, m)
	case m > 0:
		return fmt.Sprintf("%d mnt", m)
	default:
		return fmt.Sprintf("%d dtk", s)
	}
}
