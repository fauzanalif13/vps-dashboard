package agent

// Notification feed: a small, durable log of things that happen on the VPS
// (container state changes, backups, running jobs). The panel polls this feed
// and decides who gets told over WhatsApp; the agent only records facts and
// exposes the live state of jobs. No network is used here.

import (
	"bufio"
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
	"time"

	"vpsdash/internal/wire"
)

const noteKeep = 1500

type NoteEvent struct {
	Seq    int64             `json:"seq"`
	TS     int64             `json:"ts"`
	Cat    string            `json:"cat"`
	Event  string            `json:"event"`
	Title  string            `json:"title"`
	Detail string            `json:"detail,omitempty"`
	Data   map[string]string `json:"data,omitempty"`
}

type noteLog struct {
	mu     sync.Mutex
	path   string
	seq    int64
	events []NoteEvent
}

func openNoteLog(dir string) (*noteLog, error) {
	n := &noteLog{path: filepath.Join(dir, "notify-events.jsonl")}
	f, err := os.Open(n.path)
	if err == nil {
		sc := bufio.NewScanner(f)
		sc.Buffer(make([]byte, 64*1024), 1<<20)
		for sc.Scan() {
			var e NoteEvent
			if json.Unmarshal(sc.Bytes(), &e) != nil || e.Seq <= 0 {
				continue
			}
			if e.Seq > n.seq {
				n.seq = e.Seq
			}
			n.events = append(n.events, e)
		}
		_ = f.Close()
		if len(n.events) > noteKeep {
			n.events = append([]NoteEvent(nil), n.events[len(n.events)-noteKeep:]...)
		}
	} else if !os.IsNotExist(err) {
		return nil, err
	}
	return n, nil
}

// Emit records one event. It never fails the caller.
func (n *noteLog) Emit(cat, event, title, detail string, data map[string]string) NoteEvent {
	if n == nil {
		return NoteEvent{}
	}
	if data == nil {
		data = map[string]string{}
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	n.seq++
	e := NoteEvent{Seq: n.seq, TS: time.Now().Unix(), Cat: cat, Event: event, Title: title, Detail: truncateRunes(detail, 500), Data: data}
	n.events = append(n.events, e)
	if len(n.events) > noteKeep {
		n.events = append([]NoteEvent(nil), n.events[len(n.events)-noteKeep:]...)
	}
	if f, err := os.OpenFile(n.path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600); err == nil {
		if b, err := json.Marshal(e); err == nil {
			_, _ = f.Write(append(b, '\n'))
		}
		_ = f.Close()
	}
	if n.seq%250 == 0 {
		n.compactLocked()
	}
	return e
}

// compactLocked rewrites the file with only the retained tail.
func (n *noteLog) compactLocked() {
	tmp := n.path + ".tmp"
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return
	}
	w := bufio.NewWriter(f)
	for _, e := range n.events {
		if b, err := json.Marshal(e); err == nil {
			_, _ = w.Write(append(b, '\n'))
		}
	}
	ok := w.Flush() == nil
	_ = f.Close()
	if ok {
		_ = os.Rename(tmp, n.path)
	} else {
		_ = os.Remove(tmp)
	}
}

func (n *noteLog) Latest() int64 {
	if n == nil {
		return 0
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.seq
}

// After returns events with Seq > after. after < 0 asks only for the cursor
// (used on first start so old history is not re-announced).
func (n *noteLog) After(after int64) []NoteEvent {
	if n == nil {
		return []NoteEvent{}
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	out := []NoteEvent{}
	if after < 0 {
		return out
	}
	for _, e := range n.events {
		if e.Seq > after {
			out = append(out, e)
		}
	}
	return out
}

func truncateRunes(s string, max int) string {
	r := []rune(s)
	if len(r) > max {
		return string(r[:max]) + "…"
	}
	return s
}

// notifyEmit is the agent-side entry point used by other modules.
func (a *Agent) notifyEmit(cat, event, title, detail string, data map[string]string) {
	if a == nil || a.notes == nil {
		return
	}
	a.notes.Emit(cat, event, title, detail, data)
}

// noteContainerEvent turns a monitor state change into a notification event.
func (a *Agent) noteContainerEvent(ev *monEvent) {
	if ev == nil {
		return
	}
	label, aksi := "Berubah", ev.Kind
	switch ev.Kind {
	case "new":
		label, aksi = "Baru", "baru"
	case "recreated":
		label, aksi = "Dibuat ulang", "dibuat ulang"
	case "started":
		label, aksi = "Mulai berjalan", "mulai"
	case "restarting":
		label, aksi = "Restart", "restart"
	case "stopped":
		label, aksi = "Berhenti", "berhenti"
	case "unhealthy":
		label, aksi = "Tidak sehat", "tidak sehat"
	case "gone":
		label, aksi = "Dihapus", "dihapus"
	}
	title := "Container " + ev.Name + " " + label
	a.notifyEmit("container", ev.Kind, title, ev.Detail,
		map[string]string{"nama": ev.Name, "status": label, "aksi": aksi, "detail": ev.Detail, "judul": title})
}

type notifyRunningJob struct {
	ID        string       `json:"id"`
	Name      string       `json:"name"`
	Kind      string       `json:"kind"`
	Source    string       `json:"source,omitempty"`
	Paused    bool         `json:"paused,omitempty"`
	Ephemeral bool         `json:"ephemeral,omitempty"`
	By        string       `json:"by,omitempty"`
	Started   int64        `json:"started"`
	Progress  *jobProgress `json:"progress,omitempty"`
}

func (a *Agent) notifyRunning() []notifyRunningJob {
	out := []notifyRunningJob{}
	if rst := a.backups.restoreSnapshot(); rst.Running {
		name := "Pemulihan data"
		if rst.LastFile != "" {
			name += " " + rst.LastFile
		}
		out = append(out, notifyRunningJob{ID: "restore", Name: name, Kind: "restore", By: rst.By, Started: rst.LastStart})
	}
	for id, st := range a.backups.snapshot() {
		if !st.Running {
			continue
		}
		j := notifyRunningJob{ID: id, Name: st.Name, Kind: st.Kind, Source: st.Source, Paused: st.Paused,
			Ephemeral: st.Ephemeral, By: st.By, Started: st.LastStart, Progress: st.Progress}
		if j.Name == "" {
			j.Name = id
		}
		out = append(out, j)
	}
	return out
}

func (a *Agent) registerNotify() {
	a.register(
		&Action{Name: "notify.poll", Min: wire.RoleViewer, Audit: auditNone, Timeout: 15 * time.Second,
			Run: func(c *Call, p json.RawMessage) (any, error) {
				var q struct {
					After int64 `json:"after"`
				}
				_ = json.Unmarshal(p, &q)
				if len(p) > 0 && string(p) != "{}" {
					if err := json.Unmarshal(p, &q); err != nil {
						return nil, bad("parameter tidak valid")
					}
				}
				if q.After == 0 {
					q.After = -1
				}
				mem := readMem()
				load := readLoad()
				memPct := 0.0
				if mem.Total > 0 {
					memPct = float64(mem.Total-mem.Avail) * 100 / float64(mem.Total)
				}
				return map[string]any{
					"events":  a.notes.After(q.After),
					"latest":  a.notes.Latest(),
					"now":     time.Now().Unix(),
					"server":  a.cfg.get().ServerName,
					"running": a.notifyRunning(),
					"mem": map[string]any{
						"total": mem.Total, "used": mem.Total - mem.Avail, "avail": mem.Avail, "percent": memPct,
					},
					"load":  load,
					"disks": a.disks(),
				}, nil
			}},
	)
}
