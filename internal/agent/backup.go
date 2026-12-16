package agent

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"vpsdash/internal/wire"
)

type jobState struct {
	Running       bool         `json:"running"`
	Name          string       `json:"name,omitempty"`
	Kind          string       `json:"kind,omitempty"`
	Source        string       `json:"source,omitempty"`
	Paused        bool         `json:"paused,omitempty"`
	Ephemeral     bool         `json:"ephemeral,omitempty"`
	DownloadReady bool         `json:"downloadReady,omitempty"`
	Progress      *jobProgress `json:"progress,omitempty"`
	LastStart     int64        `json:"lastStart"`
	LastEnd       int64        `json:"lastEnd"`
	LastOK        bool         `json:"lastOk"`
	LastError     string       `json:"lastError,omitempty"`
	LastFile      string       `json:"lastFile,omitempty"`
	LastSize      int64        `json:"lastSize"`
	By            string       `json:"by,omitempty"`
	TempFile      string       `json:"-"`
}

type backupRunner struct {
	a      *Agent
	mu     sync.Mutex
	state  map[string]*jobState
	gates  map[string]*pauseGate
	rst    restoreState
	path   string
	sigKey []byte
}

func newBackupRunner(a *Agent) *backupRunner {
	b := &backupRunner{a: a, state: map[string]*jobState{}, gates: map[string]*pauseGate{}, path: filepath.Join(a.opt.DataDir, "backup-state.json")}
	if key, err := loadSigningKey(a.opt.DataDir); err == nil {
		b.sigKey = key
	} else if a.log != nil {
		a.log.Warn("backup signing key unavailable", "err", err)
	}
	if raw, err := os.ReadFile(b.path); err == nil {
		_ = json.Unmarshal(raw, &b.state)
	}
	for _, s := range b.state {
		s.Running = false // a run cut by a restart is not running any more
		s.Paused = false
		s.DownloadReady = false
		s.TempFile = ""
	}
	b.cleanupStale(true)
	return b
}

// cleanupStale removes hidden temporary downloads left behind by a restart
// (all=true) or by a finished manual backup that was never downloaded (older
// than an hour). Running backups write to double-dot temporary names and are
// not matched.
func (b *backupRunner) cleanupStale(all bool) {
	root, _, err := b.openDir()
	if err != nil {
		return
	}
	defer root.Close()
	f, err := root.Open(".")
	if err != nil {
		return
	}
	ents, _ := f.ReadDir(-1)
	_ = f.Close()
	now := time.Now()
	for _, e := range ents {
		n := e.Name()
		if !strings.HasPrefix(n, ".vpsdash-dl-") && !strings.HasPrefix(n, "..vpsdash-dl-") {
			continue
		}
		if all {
			_ = root.Remove(n)
			continue
		}
		fi, err := e.Info()
		if err != nil || fi.ModTime().After(now.Add(-time.Hour)) {
			continue
		}
		_ = root.Remove(n)
		b.mu.Lock()
		for _, s := range b.state {
			if s.TempFile == n {
				s.DownloadReady = false
				s.TempFile = ""
			}
		}
		b.mu.Unlock()
	}
}

func (b *backupRunner) saveLocked() {
	raw, _ := json.Marshal(b.state)
	tmp := b.path + ".tmp"
	if os.WriteFile(tmp, raw, 0o600) == nil {
		_ = os.Rename(tmp, b.path)
	}
}

func (b *backupRunner) snapshot() map[string]jobState {
	b.mu.Lock()
	defer b.mu.Unlock()
	out := map[string]jobState{}
	for k, v := range b.state {
		cp := *v
		if v.Progress != nil {
			p := *v.Progress
			cp.Progress = &p
		}
		out[k] = cp
	}
	return out
}

func (b *backupRunner) lastSummary() map[string]any {
	cfg := b.a.cfg.get()
	names := map[string]string{}
	for _, j := range cfg.Jobs {
		names[j.ID] = j.Name
	}
	var best *jobState
	bestID := ""
	b.mu.Lock()
	defer b.mu.Unlock()
	for id, s := range b.state {
		if _, ok := names[id]; ok && s.LastEnd > 0 && (best == nil || s.LastEnd > best.LastEnd) {
			c := *s
			best, bestID = &c, id
		}
	}
	if best == nil {
		return map[string]any{"jobs": len(cfg.Jobs)}
	}
	return map[string]any{"jobs": len(cfg.Jobs), "job": names[bestID], "at": best.LastEnd, "ok": best.LastOK, "size": best.LastSize, "error": best.LastError}
}

// scheduled returns the most recent time the job was due, or zero.
func scheduled(j BackupJob, now time.Time) time.Time {
	if j.Schedule == "off" {
		return time.Time{}
	}
	h, _ := strconv.Atoi(j.Time[:2])
	m, _ := strconv.Atoi(j.Time[3:])
	t := time.Date(now.Year(), now.Month(), now.Day(), h, m, 0, 0, now.Location())
	if j.Schedule == "daily" {
		if t.After(now) {
			t = t.AddDate(0, 0, -1)
		}
		return t
	}
	for t.After(now) || int(t.Weekday()) != j.Weekday {
		t = t.AddDate(0, 0, -1)
	}
	return t
}

func (b *backupRunner) loop(ctx context.Context) {
	t := time.NewTicker(30 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		b.cleanupStale(false)
		b.cleanupUploads(24 * time.Hour)
		if b.restoreRunning() {
			continue
		}
		now := time.Now()
		for _, j := range b.a.cfg.get().Jobs {
			due := scheduled(j, now)
			if due.IsZero() || now.Sub(due) > 20*time.Hour {
				continue
			}
			b.mu.Lock()
			s := b.state[j.ID]
			run := s == nil || (!s.Running && s.LastStart < due.Unix())
			b.mu.Unlock()
			if run {
				b.start(j, "jadwal", false)
			}
		}
	}
}

// cleanupUploads removes uploaded restore files that were never used.
func (b *backupRunner) cleanupUploads(maxAge time.Duration) {
	root, _, err := b.openDir()
	if err != nil {
		return
	}
	defer root.Close()
	f, err := root.Open(".")
	if err != nil {
		return
	}
	ents, _ := f.ReadDir(-1)
	_ = f.Close()
	cutoff := time.Now().Add(-maxAge)
	for _, e := range ents {
		n := e.Name()
		if !strings.HasPrefix(n, uploadPrefix) && !strings.HasPrefix(n, ".."+uploadPrefix) {
			continue
		}
		fi, err := e.Info()
		if err != nil || fi.ModTime().After(cutoff) {
			continue
		}
		_ = root.Remove(n)
	}
}

func jobSource(j BackupJob) string {
	switch j.Kind {
	case "postgres":
		return j.Server + " / " + j.Database
	case "files":
		if j.Path != "" {
			return j.Root + ":" + j.Path
		}
		return j.Root + ":/"
	case "full":
		return "semua database + semua folder"
	}
	return ""
}

// start runs a job in the background. It returns false if it is running.
// Ephemeral runs are manual backups: the archive is written to a hidden
// temporary file and offered for download instead of being kept on the VPS.
func (b *backupRunner) start(j BackupJob, by string, ephemeral bool) bool {
	b.mu.Lock()
	s := b.state[j.ID]
	if s == nil {
		s = &jobState{}
		b.state[j.ID] = s
	}
	if s.Running || b.rst.Running {
		b.mu.Unlock()
		return false
	}
	s.Running, s.Paused, s.Ephemeral, s.DownloadReady, s.TempFile = true, false, ephemeral, false, ""
	s.Name, s.Kind, s.Source = j.Name, j.Kind, jobSource(j)
	s.Progress = &jobProgress{Phase: "prepare", Current: j.Name}
	s.LastStart, s.LastError, s.By = time.Now().Unix(), "", by
	gate := newPauseGate()
	b.gates[j.ID] = gate
	b.saveLocked()
	b.mu.Unlock()
	src := jobSource(j)
	b.a.notifyEmit("backup", "start", "Backup "+j.Name+" dimulai", src,
		map[string]string{"nama": j.Name, "jenis": j.Kind, "status": "dimulai", "detail": src, "job": j.ID,
			"sumber": src, "oleh": by, "judul": "Backup " + j.Name + " dimulai"})
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 12*time.Hour)
		defer cancel()
		upd := &progressUpdater{b: b, id: j.ID}
		actual, display, size, err := b.run(ctx, j, upd, gate, ephemeral)
		b.mu.Lock()
		s.Running, s.Paused = false, false
		s.LastEnd = time.Now().Unix()
		s.LastOK = err == nil
		s.LastSize = size
		s.LastError = ""
		s.TempFile = ""
		s.DownloadReady = false
		if err == nil {
			s.LastFile = display
			if ephemeral {
				s.TempFile = actual
				s.DownloadReady = true
			}
		} else {
			s.LastFile = ""
			s.LastError = err.Error()
		}
		if s.Progress == nil {
			s.Progress = &jobProgress{}
		}
		if err == nil {
			s.Progress.Phase = "done"
			if s.Progress.Total > 0 {
				s.Progress.Done = s.Progress.Total
			}
			s.Progress.Percent = 100
		} else {
			s.Progress.Phase = "failed"
		}
		delete(b.gates, j.ID)
		b.saveLocked()
		b.mu.Unlock()
		res := "ok"
		detail := fmt.Sprintf("%s, %s", display, humanBytes(size))
		if ephemeral && err == nil {
			detail += " (unduhan sementara)"
		}
		if err != nil {
			res, detail = "failed", err.Error()
		}
		b.a.audit.Append(by, "backups.finished", j.ID, "", res, detail)
		st, dt := "selesai", "Selesai"
		if err != nil {
			st, dt = "gagal", "Gagal"
		}
		b.a.notifyEmit("backup", st, "Backup "+j.Name+" "+dt, detail,
			map[string]string{"nama": j.Name, "jenis": j.Kind, "status": dt, "detail": detail, "job": j.ID,
				"sumber": src, "oleh": by, "file": display, "ukuran": humanBytes(size), "judul": "Backup " + j.Name + " " + dt})
	}()
	return true
}

func (b *backupRunner) setPaused(id string, pause bool) (any, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	s := b.state[id]
	if s == nil || !s.Running {
		return nil, conflict("backup tidak sedang berjalan")
	}
	gate := b.gates[id]
	if gate == nil {
		return nil, conflict("progress backup tidak tersedia")
	}
	if pause {
		gate.pause()
	} else {
		gate.resume()
	}
	s.Paused = gate.isPaused()
	return map[string]any{"paused": s.Paused}, nil
}

// removeJobTemp drops a previous hidden download file belonging to one job.
func (b *backupRunner) removeJobTemp(root *os.Root, jobID string) {
	f, err := root.Open(".")
	if err != nil {
		return
	}
	ents, _ := f.ReadDir(-1)
	_ = f.Close()
	for _, e := range ents {
		n := e.Name()
		for _, prefix := range []string{".vpsdash-dl-" + jobID + "__", "..vpsdash-dl-" + jobID + "__"} {
			if strings.HasPrefix(n, prefix) {
				_ = root.Remove(n)
			}
		}
	}
}

func (b *backupRunner) openDir() (*os.Root, string, error) {
	cfg := b.a.cfg.get()
	dir := b.a.host(cfg.BackupDir)
	if err := mkdirOwned(dir, 0o700); err != nil {
		return nil, "", err
	}
	r, err := os.OpenRoot(dir)
	return r, dir, err
}

func (b *backupRunner) run(ctx context.Context, j BackupJob, upd *progressUpdater, gate *pauseGate, ephemeral bool) (string, string, int64, error) {
	cfg := b.a.cfg.get()
	root, dir, err := b.openDir()
	if err != nil {
		return "", "", 0, fmt.Errorf("folder backup: %w", err)
	}
	defer root.Close()
	if _, free, ok := statfs(dir); ok && int64(free) < cfg.MinFreeBytes {
		return "", "", 0, fmt.Errorf("ruang disk tinggal %s, di bawah batas minimum %s", humanBytes(int64(free)), humanBytes(cfg.MinFreeBytes))
	}
	if ephemeral {
		b.removeJobTemp(root, j.ID)
	}
	ext := ".sql.gz"
	if j.Kind == "files" || j.Kind == "full" {
		ext = ".tar.gz"
	}
	display := j.ID + "__" + time.Now().Format("20060102-150405") + ext
	actual := display
	if ephemeral {
		actual = ".vpsdash-dl-" + display
	}
	var fullPlan fullManifest
	switch j.Kind {
	case "postgres":
		sz, _ := b.a.pgDatabaseSize(ctx, j.Server, j.Database)
		upd.startPlan(1, sz)
		upd.setItem(1, 1, "database", j.Server+" / "+j.Database, "")
	case "files":
		src, _, err := b.a.openRoot(j.Root, false)
		if err != nil {
			return "", "", 0, err
		}
		rel, err := relPath(j.Path)
		if err != nil {
			_ = src.Close()
			return "", "", 0, bad("%v", err)
		}
		total, _, err := treeSize(ctx, src, rel)
		_ = src.Close()
		if err != nil {
			return "", "", 0, err
		}
		name := j.Root
		detail := j.Path
		if r := cfg.root(j.Root); r != nil {
			name = r.Name
		}
		if detail == "" {
			detail = "/"
		}
		upd.startPlan(1, total)
		upd.setItem(1, 1, "folder", name, detail)
	case "full":
		fullPlan, err = b.a.fullPlan(ctx)
		if err != nil {
			return "", "", 0, err
		}
	}
	pr, pw := io.Pipe()
	go func() {
		var werr error
		pout := io.Writer(pw)
		if gate != nil {
			pout = &pauseWriter{w: pw, g: gate, ctx: ctx}
		}
		switch j.Kind {
		case "postgres":
			var onBytes func(int64)
			if upd != nil {
				onBytes = upd.addBytes
			}
			werr = b.a.pgDumpToProgress(ctx, j.Server, j.Database, pout, onBytes, b.sigKey)
		case "files":
			var hooks *tarHooks
			if upd != nil {
				hooks = &tarHooks{file: func(name string, size int64) { upd.setDetail(name) }, bytes: upd.addBytes}
			}
			werr = b.tarFiles(ctx, j, pout, hooks, b.sigKey)
		case "full":
			werr = b.a.writeFullArchive(ctx, root, fullPlan, pw, upd, gate, b.sigKey)
		}
		pw.CloseWithError(werr)
	}()
	n, err := writeAtomic(root, actual, pr, 0o600, false, 1<<40)
	pr.Close()
	if err != nil {
		return "", "", 0, err
	}
	if !ephemeral {
		b.prune(root, j)
	}
	return actual, display, n, nil
}

func (b *backupRunner) tarFiles(ctx context.Context, j BackupJob, w io.Writer, hook *tarHooks, sigKey []byte) error {
	src, _, err := b.a.openRoot(j.Root, false)
	if err != nil {
		return err
	}
	defer src.Close()
	rel, err := relPath(j.Path)
	if err != nil {
		return err
	}
	gz := gzip.NewWriter(w)
	sw, err := newSigWriter(gz, sigKey)
	if err != nil {
		_ = gz.Close()
		return err
	}
	tw := tar.NewWriter(sw)
	if err := tarTree(ctx, src, rel, tw, hook); err != nil {
		_ = tw.Close()
		_ = gz.Close()
		return err
	}
	if err := tw.Close(); err != nil {
		_ = gz.Close()
		return err
	}
	if err := sw.finish(); err != nil {
		_ = gz.Close()
		return err
	}
	return gz.Close()
}

// mkdirOwned creates dir and any missing parents. Every folder it creates gets
// the owner of the nearest folder that already existed (e.g. the home user, not
// root); parents get 0755 and dir itself gets mode.
func mkdirOwned(dir string, mode os.FileMode) error {
	var missing []string
	anc := dir
	for {
		if _, err := os.Stat(anc); err == nil {
			break
		}
		missing = append(missing, anc)
		parent := filepath.Dir(anc)
		if parent == anc {
			break
		}
		anc = parent
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	if os.Geteuid() == 0 && len(missing) > 0 {
		if fi, err := os.Stat(anc); err == nil {
			if st, ok := fi.Sys().(*syscall.Stat_t); ok {
				for _, m := range missing {
					_ = os.Chown(m, int(st.Uid), int(st.Gid))
				}
			}
		}
	}
	return os.Chmod(dir, mode)
}

type backupFile struct {
	Name  string `json:"name"`
	Job   string `json:"job"`
	Size  int64  `json:"size"`
	MTime int64  `json:"mtime"`
}

func listBackups(root *os.Root) []backupFile {
	f, err := root.Open(".")
	if err != nil {
		return nil
	}
	defer f.Close()
	ents, _ := f.ReadDir(-1)
	var out []backupFile
	for _, e := range ents {
		if !e.Type().IsRegular() || strings.HasPrefix(e.Name(), ".") {
			continue
		}
		fi, err := e.Info()
		if err != nil {
			continue
		}
		job, _, _ := strings.Cut(e.Name(), "__")
		out = append(out, backupFile{Name: e.Name(), Job: job, Size: fi.Size(), MTime: fi.ModTime().Unix()})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].MTime > out[j].MTime })
	return out
}

func (b *backupRunner) prune(root *os.Root, j BackupJob) {
	kept := 0
	for _, f := range listBackups(root) {
		if f.Job != j.ID {
			continue
		}
		kept++
		if kept > j.Keep {
			_ = root.Remove(f.Name)
		}
	}
}

func validBackupName(n string) error {
	if validName(n) != nil || strings.HasPrefix(n, ".") || !strings.Contains(n, "__") {
		return bad("nama file backup tidak valid")
	}
	return nil
}

func (a *Agent) registerBackups() {
	type fileP struct {
		File string `json:"file"`
	}
	a.register(
		&Action{Name: "backups.list", Min: wire.RoleOperator, Run: func(c *Call, p json.RawMessage) (any, error) {
			cfg := a.cfg.get()
			res := map[string]any{"dir": cfg.BackupDir, "jobs": cfg.Jobs, "state": a.backups.snapshot(), "restore": a.backups.restoreSnapshot(), "files": []backupFile{}, "minFree": cfg.MinFreeBytes}
			root, dir, err := a.backups.openDir()
			if err != nil {
				res["error"] = err.Error()
				return res, nil
			}
			defer root.Close()
			if files := listBackups(root); files != nil {
				res["files"] = files
			}
			_, free, _ := statfs(dir)
			res["free"] = free
			return res, nil
		}},
		&Action{Name: "backups.run", Min: wire.RoleOperator, Audit: auditChange, Target: func(p json.RawMessage) string { return field(p, "id") },
			Run: func(c *Call, p json.RawMessage) (any, error) {
				var q struct {
					ID        string `json:"id"`
					Ephemeral bool   `json:"ephemeral"`
				}
				if err := decode(p, &q); err != nil {
					return nil, err
				}
				if a.backups.restoreRunning() {
					return nil, conflict("pemulihan sedang berjalan; tunggu sampai selesai")
				}
				for _, j := range a.cfg.get().Jobs {
					if j.ID == q.ID {
						if !a.backups.start(j, c.Actor, q.Ephemeral) {
							return nil, conflict("backup ini sedang berjalan")
						}
						return map[string]any{"started": true, "ephemeral": q.Ephemeral}, nil
					}
				}
				return nil, notFound("backup tidak ditemukan")
			}},
		&Action{Name: "backups.quick", Min: wire.RoleOperator, Audit: auditChange,
			Target: func(p json.RawMessage) string { return field(p, "kind", "server", "database", "root", "path") },
			Run: func(c *Call, p json.RawMessage) (any, error) {
				var q struct {
					Kind     string `json:"kind"`
					Server   string `json:"server,omitempty"`
					Database string `json:"database,omitempty"`
					Root     string `json:"root,omitempty"`
					Path     string `json:"path,omitempty"`
				}
				if err := decode(p, &q); err != nil {
					return nil, err
				}
				if a.backups.restoreRunning() {
					return nil, conflict("pemulihan sedang berjalan; tunggu sampai selesai")
				}
				cfg := a.cfg.get()
				j := BackupJob{ID: "manual-" + randSuffix(), Kind: q.Kind, Schedule: "off", Time: "00:00", Keep: 1}
				switch q.Kind {
				case "postgres":
					if _, err := a.pgServer(c.Ctx, q.Server); err != nil {
						return nil, err
					}
					j.Server, j.Database = q.Server, q.Database
					j.Name = "Manual " + q.Server + " / " + q.Database
				case "files":
					r := cfg.root(q.Root)
					if r == nil {
						return nil, notFound("folder %q tidak ada di pengaturan", q.Root)
					}
					j.Root, j.Path = q.Root, q.Path
					j.Name = "Manual " + r.Name
					if pth := strings.Trim(q.Path, "/"); pth != "" {
						j.Name += " / " + pth
					}
				case "full":
					j.Name = "Semua data"
				default:
					return nil, bad("jenis backup tidak dikenal")
				}
				if rs := []rune(j.Name); len(rs) > 60 {
					j.Name = string(rs[:60])
				}
				if err := cfg.validateJob(&j); err != nil {
					return nil, bad("%v", err)
				}
				if !a.backups.start(j, c.Actor, true) {
					return nil, conflict("backup ini sedang berjalan")
				}
				return map[string]any{"id": j.ID, "name": j.Name, "started": true}, nil
			}},
		&Action{Name: "backups.pause", Min: wire.RoleOperator, Audit: auditChange, Target: func(p json.RawMessage) string { return field(p, "id") },
			Run: func(c *Call, p json.RawMessage) (any, error) {
				var q struct {
					ID string `json:"id"`
				}
				if err := decode(p, &q); err != nil {
					return nil, err
				}
				return a.backups.setPaused(q.ID, true)
			}},
		&Action{Name: "backups.resume", Min: wire.RoleOperator, Audit: auditChange, Target: func(p json.RawMessage) string { return field(p, "id") },
			Run: func(c *Call, p json.RawMessage) (any, error) {
				var q struct {
					ID string `json:"id"`
				}
				if err := decode(p, &q); err != nil {
					return nil, err
				}
				return a.backups.setPaused(q.ID, false)
			}},
		// backups.fetch streams and then deletes a manual backup that was not
		// saved on the VPS. Only the user who started it (or an admin) may
		// download it.
		&Action{Name: "backups.fetch", Min: wire.RoleOperator, Audit: auditSensitive, Method: http.MethodGet, Stream: true,
			Target: func(p json.RawMessage) string { return field(p, "id") }, Timeout: 6 * time.Hour,
			Run: func(c *Call, p json.RawMessage) (any, error) {
				var q struct {
					ID string `json:"id"`
				}
				if err := decode(p, &q); err != nil {
					return nil, err
				}
				b := a.backups
				b.mu.Lock()
				s := b.state[q.ID]
				if s == nil || !s.DownloadReady || s.TempFile == "" {
					b.mu.Unlock()
					return nil, notFound("file backup manual tidak ditemukan")
				}
				tmp, disp, by := s.TempFile, s.LastFile, s.By
				b.mu.Unlock()
				if c.Role < wire.RoleAdmin && c.Actor != by {
					return nil, denied("hanya pembuat backup yang bisa mengunduh file ini")
				}
				root, _, err := b.openDir()
				if err != nil {
					return nil, err
				}
				defer root.Close()
				f, err := root.Open(tmp)
				if err != nil {
					return nil, fsErr(err)
				}
				fi, err := f.Stat()
				if err != nil || !fi.Mode().IsRegular() {
					_ = f.Close()
					return nil, notFound("file backup manual tidak ditemukan")
				}
				h := c.W.Header()
				h.Set("Content-Type", "application/octet-stream")
				h.Set("Content-Length", strconv.FormatInt(fi.Size(), 10))
				h.Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": disp}))
				n, cerr := io.Copy(c.W, f)
				_ = f.Close()
				if cerr != nil {
					return nil, cerr
				}
				if n != fi.Size() {
					return nil, fmt.Errorf("unduhan terputus")
				}
				_ = root.Remove(tmp)
				b.mu.Lock()
				if cur := b.state[q.ID]; cur != nil && cur.TempFile == tmp {
					cur.DownloadReady, cur.TempFile = false, ""
					b.saveLocked()
				}
				b.mu.Unlock()
				return nil, nil
			}},
		&Action{Name: "backups.download", Min: wire.RoleAdmin, Audit: auditSensitive, Method: http.MethodGet, Stream: true,
			Target: func(p json.RawMessage) string { return field(p, "file") }, Timeout: 6 * time.Hour,
			Run: func(c *Call, p json.RawMessage) (any, error) {
				var q fileP
				if err := decode(p, &q); err != nil {
					return nil, err
				}
				if err := validBackupName(q.File); err != nil {
					return nil, err
				}
				root, _, err := a.backups.openDir()
				if err != nil {
					return nil, err
				}
				defer root.Close()
				f, err := root.Open(q.File)
				if err != nil {
					return nil, fsErr(err)
				}
				defer f.Close()
				fi, err := f.Stat()
				if err != nil || !fi.Mode().IsRegular() {
					return nil, notFound("file backup tidak ditemukan")
				}
				h := c.W.Header()
				h.Set("Content-Type", "application/octet-stream")
				h.Set("Content-Length", strconv.FormatInt(fi.Size(), 10))
				h.Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": q.File}))
				_, _ = io.Copy(c.W, f)
				return nil, nil
			}},
		&Action{Name: "backups.delete", Min: wire.RoleAdmin, Audit: auditChange, Target: func(p json.RawMessage) string { return field(p, "file") },
			Run: func(c *Call, p json.RawMessage) (any, error) {
				var q fileP
				if err := decode(p, &q); err != nil {
					return nil, err
				}
				if err := validBackupName(q.File); err != nil {
					return nil, err
				}
				root, _, err := a.backups.openDir()
				if err != nil {
					return nil, err
				}
				defer root.Close()
				return nil, fsErr(root.Remove(q.File))
			}},
		&Action{Name: "backups.job.save", Min: wire.RoleAdmin, Audit: auditChange, Target: func(p json.RawMessage) string { return field(p, "id", "name") },
			Run: func(c *Call, p json.RawMessage) (any, error) {
				var j BackupJob
				if err := decode(p, &j); err != nil {
					return nil, err
				}
				return nil, a.cfg.update(func(cfg *Config) error {
					for i := range cfg.Jobs {
						if cfg.Jobs[i].ID == j.ID {
							cfg.Jobs[i] = j
							return nil
						}
					}
					if len(cfg.Jobs) >= 50 {
						return bad("maksimal 50 jadwal backup")
					}
					cfg.Jobs = append(cfg.Jobs, j)
					return nil
				})
			}},
		&Action{Name: "backups.job.delete", Min: wire.RoleAdmin, Audit: auditChange, Target: func(p json.RawMessage) string { return field(p, "id") },
			Run: func(c *Call, p json.RawMessage) (any, error) {
				var q struct {
					ID string `json:"id"`
				}
				if err := decode(p, &q); err != nil {
					return nil, err
				}
				return nil, a.cfg.update(func(cfg *Config) error {
					for i := range cfg.Jobs {
						if cfg.Jobs[i].ID == q.ID {
							cfg.Jobs = append(cfg.Jobs[:i], cfg.Jobs[i+1:]...)
							return nil
						}
					}
					return notFound("backup tidak ditemukan")
				})
			}},
	)
	a.register(a.restoreActions()...)
}

func (a *Agent) registerSettings() {
	a.register(
		&Action{Name: "settings.get", Min: wire.RoleAdmin, Run: func(c *Call, p json.RawMessage) (any, error) {
			cfg := a.cfg.get()
			servers, _ := a.pgServers(c.Ctx)
			ctrs, _ := a.listContainers(c.Ctx)
			names := []string{}
			for _, x := range ctrs {
				names = append(names, ctrName(x))
			}
			sort.Strings(names)
			if servers == nil {
				servers = []pgServer{}
			}
			return map[string]any{"config": cfg, "dbServers": servers, "containers": names, "hostPrefix": a.opt.HostPrefix != ""}, nil
		}},
		&Action{Name: "settings.save", Min: wire.RoleAdmin, Audit: auditChange,
			Target: func(p json.RawMessage) string {
				var m map[string]json.RawMessage
				_ = json.Unmarshal(p, &m)
				keys := make([]string, 0, len(m))
				for k := range m {
					keys = append(keys, k)
				}
				sort.Strings(keys)
				return strings.Join(keys, ",")
			},
			Run: func(c *Call, p json.RawMessage) (any, error) {
				// A partial config: only the sections sent are changed. Jobs have
				// their own actions.
				var patch map[string]json.RawMessage
				if err := json.Unmarshal(p, &patch); err != nil {
					return nil, bad("pengaturan tidak valid")
				}
				delete(patch, "jobs")
				err := a.cfg.update(func(cfg *Config) error {
					cur, _ := json.Marshal(cfg)
					var m map[string]json.RawMessage
					_ = json.Unmarshal(cur, &m)
					for k, v := range patch {
						if _, ok := m[k]; !ok {
							return bad("pengaturan tidak dikenal: %s", k)
						}
						m[k] = v
					}
					merged, _ := json.Marshal(m)
					var next Config
					dec := json.NewDecoder(strings.NewReader(string(merged)))
					dec.DisallowUnknownFields()
					if err := dec.Decode(&next); err != nil {
						return bad("pengaturan tidak valid: %v", err)
					}
					if err := next.validate(); err != nil {
						return bad("%v", err)
					}
					// Roots used by backup jobs must stay.
					for _, j := range next.Jobs {
						if j.Kind == "files" && next.root(j.Root) == nil {
							return bad("folder %q dipakai oleh backup %q; hapus backupnya dulu", j.Root, j.Name)
						}
					}
					*cfg = next
					return nil
				})
				if err != nil {
					var ue *Error
					if errors.As(err, &ue) {
						return nil, err
					}
					return nil, bad("%v", err)
				}
				return a.cfg.get(), nil
			}},
	)
}
