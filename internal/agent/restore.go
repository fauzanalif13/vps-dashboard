package agent

import (
	"archive/tar"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"sort"
	"strings"
	"time"

	"vpsdash/internal/wire"
)

type restoreState struct {
	Running    bool   `json:"running"`
	LastStart  int64  `json:"lastStart"`
	LastEnd    int64  `json:"lastEnd"`
	LastOK     bool   `json:"lastOk"`
	LastError  string `json:"lastError,omitempty"`
	LastFile   string `json:"lastFile,omitempty"`
	LastKind   string `json:"lastKind,omitempty"`
	LastDetail string `json:"lastDetail,omitempty"`
	By         string `json:"by,omitempty"`
}

type restoreDB struct {
	Server   string `json:"server"`
	Database string `json:"database"`
}

type restoreParams struct {
	File      string      `json:"file"`
	Upload    string      `json:"upload"`
	Kind      string      `json:"kind"`
	Server    string      `json:"server,omitempty"`
	Database  string      `json:"database,omitempty"`
	Root      string      `json:"root,omitempty"`
	Path      string      `json:"path,omitempty"`
	Databases []restoreDB `json:"databases,omitempty"`
	Roots     []string    `json:"roots,omitempty"`
}

type restorePlan struct {
	Kind     string
	File     string
	Display  string
	Uploaded bool
	Size     int64
	Server   string
	Database string
	Root     string
	Path     string
	DBs      []manifestDB
	RootIDs  []string
	Manifest fullManifest
}

func (b *backupRunner) restoreSnapshot() restoreState {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.rst
}

func (b *backupRunner) restoreRunning() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.rst.Running
}

func (b *backupRunner) backupRunning() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, s := range b.state {
		if s.Running {
			return true
		}
	}
	return false
}

func (b *backupRunner) startRestore(plan restorePlan, by string) {
	b.mu.Lock()
	b.rst = restoreState{Running: true, LastStart: time.Now().Unix(), LastFile: plan.Display, LastKind: plan.Kind, By: by}
	b.mu.Unlock()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 6*time.Hour)
		defer cancel()
		detail, err := b.runRestore(ctx, plan)
		if err == nil && plan.Uploaded {
			if root, _, e := b.openDir(); e == nil {
				_ = root.Remove(plan.File)
				_ = root.Close()
			}
		}
		b.mu.Lock()
		b.rst.Running = false
		b.rst.LastEnd = time.Now().Unix()
		b.rst.LastOK = err == nil
		b.rst.LastDetail = detail
		if err != nil {
			b.rst.LastError = err.Error()
		}
		b.mu.Unlock()
		res := "ok"
		msg := detail
		if err != nil {
			res, msg = "failed", err.Error()
		}
		b.a.audit.Append(by, "backups.restore.finished", plan.Display, "", res, msg)
	}()
}

func (a *Agent) restoreActions() []*Action {
	type srcP struct {
		File   string `json:"file"`
		Upload string `json:"upload"`
	}
	target := func(p json.RawMessage) string { return field(p, "file", "upload") }
	return []*Action{
		&Action{Name: "backups.inspect", Min: wire.RoleAdmin, Audit: auditSensitive, Target: target, Timeout: 10 * time.Minute,
			Run: func(c *Call, p json.RawMessage) (any, error) {
				var q srcP
				if err := decode(p, &q); err != nil {
					return nil, err
				}
				root, f, display, err := a.backups.openSource(q.File, q.Upload)
				if err != nil {
					return nil, err
				}
				defer root.Close()
				defer f.Close()
				if err := verifyBackupStream(f, a.backups.sigKey); err != nil {
					return nil, err
				}
				if _, err := f.Seek(0, io.SeekStart); err != nil {
					return nil, err
				}
				fi, err := f.Stat()
				if err != nil {
					return nil, err
				}
				res, err := inspectBackup(f, display)
				if err != nil {
					return nil, err
				}
				res["file"] = display
				res["size"] = fi.Size()
				res["mtime"] = fi.ModTime().Unix()
				if q.Upload != "" {
					res["upload"] = q.Upload
				}
				return res, nil
			}},
		&Action{Name: "backups.uploads", Min: wire.RoleAdmin, Run: func(c *Call, p json.RawMessage) (any, error) {
			type uploadItem struct {
				ID    string `json:"id"`
				Name  string `json:"name"`
				Kind  string `json:"kind"`
				Size  int64  `json:"size"`
				MTime int64  `json:"mtime"`
			}
			root, _, err := a.backups.openDir()
			if err != nil {
				return nil, err
			}
			defer root.Close()
			ents, err := fs.ReadDir(root.FS(), ".")
			if err != nil {
				return nil, err
			}
			out := []uploadItem{}
			for _, e := range ents {
				n := e.Name()
				if strings.HasPrefix(n, "..") || !strings.HasPrefix(n, uploadPrefix) || e.Type()&fs.ModeType != 0 {
					continue
				}
				fi, err := e.Info()
				if err != nil || !fi.Mode().IsRegular() {
					continue
				}
				name := uploadDisplayName(n)
				out = append(out, uploadItem{ID: n, Name: name, Kind: guessBackupKind(name), Size: fi.Size(), MTime: fi.ModTime().Unix()})
			}
			sort.Slice(out, func(i, j int) bool { return out[i].MTime > out[j].MTime })
			return map[string]any{"uploads": out}, nil
		}},
		&Action{Name: "backups.upload", Min: wire.RoleAdmin, Audit: auditChange, Stream: true, Timeout: 6 * time.Hour, Target: target,
			Run: func(c *Call, p json.RawMessage) (any, error) {
				var q struct {
					Name string `json:"name"`
				}
				if err := decode(p, &q); err != nil {
					return nil, err
				}
				orig := sanitizeUploadName(q.Name)
				id := uploadPrefix + randSuffix() + "__" + orig
				if err := validUploadName(id); err != nil {
					return nil, err
				}
				root, dir, err := a.backups.openDir()
				if err != nil {
					return nil, err
				}
				defer root.Close()
				cfg := a.cfg.get()
				if c.R.ContentLength > cfg.MaxUploadBytes {
					return nil, &Error{413, "file lebih besar dari batas upload " + humanBytes(cfg.MaxUploadBytes)}
				}
				if c.R.ContentLength > 0 {
					if _, free, ok := statfs(dir); ok && int64(free) < c.R.ContentLength+cfg.MinFreeBytes {
						return nil, &Error{507, "ruang disk tidak cukup (tersisa " + humanBytes(int64(free)) + ")"}
					}
				}
				n, err := writeAtomic(root, id, c.R.Body, 0o600, false, cfg.MaxUploadBytes)
				if err != nil {
					return nil, fsErr(err)
				}
				ok := false
				defer func() {
					if !ok {
						_ = root.Remove(id)
					}
				}()
				f, err := root.Open(id)
				if err != nil {
					return nil, fsErr(err)
				}
				verr := verifyBackupStream(f, a.backups.sigKey)
				_ = f.Close()
				if verr != nil {
					return nil, verr
				}
				f, err = root.Open(id)
				if err != nil {
					return nil, fsErr(err)
				}
				info, ierr := inspectBackup(f, orig)
				_ = f.Close()
				if ierr != nil {
					return nil, ierr
				}
				ok = true
				res := map[string]any{"id": id, "name": orig, "size": n, "kind": info["kind"]}
				if m, has := info["manifest"]; has {
					res["manifest"] = m
				}
				writeJSON(c.W, 200, map[string]any{"data": res})
				return nil, nil
			}},
		&Action{Name: "backups.upload.delete", Min: wire.RoleAdmin, Audit: auditChange, Target: target,
			Run: func(c *Call, p json.RawMessage) (any, error) {
				var q struct {
					Upload string `json:"upload"`
				}
				if err := decode(p, &q); err != nil {
					return nil, err
				}
				if err := validUploadName(q.Upload); err != nil {
					return nil, err
				}
				root, _, err := a.backups.openDir()
				if err != nil {
					return nil, err
				}
				defer root.Close()
				return nil, fsErr(root.Remove(q.Upload))
			}},
		&Action{Name: "backups.restore", Min: wire.RoleAdmin, Audit: auditChange, Target: target, Timeout: 10 * time.Minute,
			Run: func(c *Call, p json.RawMessage) (any, error) {
				var q restoreParams
				if err := decode(p, &q); err != nil {
					return nil, err
				}
				if a.backups.restoreRunning() {
					return nil, conflict("pemulihan lain sedang berjalan")
				}
				if a.backups.backupRunning() {
					return nil, conflict("backup sedang berjalan; tunggu sampai selesai")
				}
				plan, err := a.prepareRestore(c.Ctx, q)
				if err != nil {
					return nil, err
				}
				a.backups.startRestore(plan, c.Actor)
				return map[string]any{"started": true}, nil
			}},
	}
}

// openSource opens a stored backup file or an uploaded restore file in the
// backup directory and returns its display name.
func (b *backupRunner) openSource(file, upload string) (*os.Root, *os.File, string, error) {
	if file != "" && upload != "" {
		return nil, nil, "", bad("pilih satu sumber backup")
	}
	var name, display string
	switch {
	case upload != "":
		if err := validUploadName(upload); err != nil {
			return nil, nil, "", err
		}
		name, display = upload, uploadDisplayName(upload)
	case file != "":
		if err := validBackupName(file); err != nil {
			return nil, nil, "", err
		}
		name, display = file, file
	default:
		return nil, nil, "", bad("file backup tidak dipilih")
	}
	root, _, err := b.openDir()
	if err != nil {
		return nil, nil, "", err
	}
	f, err := root.Open(name)
	if err != nil {
		_ = root.Close()
		return nil, nil, "", fsErr(err)
	}
	fi, err := f.Stat()
	if err != nil || !fi.Mode().IsRegular() {
		_ = f.Close()
		_ = root.Close()
		return nil, nil, "", notFound("file backup tidak ditemukan")
	}
	return root, f, display, nil
}

// prepareRestore validates a restore request against the backup file and the
// current VPS configuration before any data is changed.
func (a *Agent) prepareRestore(ctx context.Context, q restoreParams) (restorePlan, error) {
	root, f, display, err := a.backups.openSource(q.File, q.Upload)
	if err != nil {
		return restorePlan{}, err
	}
	defer root.Close()
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return restorePlan{}, err
	}
	plan := restorePlan{File: q.Upload, Display: display, Uploaded: q.Upload != "", Size: fi.Size()}
	if q.Upload == "" {
		plan.File = q.File
	}
	info, err := inspectBackup(f, display)
	if err != nil {
		return plan, err
	}
	kind, _ := info["kind"].(string)
	if q.Kind != "" && q.Kind != kind {
		return plan, bad("jenis backup tidak cocok dengan isi file")
	}
	plan.Kind = kind
	switch kind {
	case "postgres":
		if !dbNameRe.MatchString(q.Server) || !dbNameRe.MatchString(q.Database) {
			return plan, bad("server dan nama database tujuan wajib diisi dengan benar")
		}
		if isSystemDB(q.Database) {
			return plan, bad("database sistem %s tidak bisa dipulihkan", q.Database)
		}
		if _, err := a.pgServer(ctx, q.Server); err != nil {
			return plan, err
		}
		plan.Server, plan.Database = q.Server, q.Database
	case "files":
		r := a.cfg.get().root(q.Root)
		if r == nil {
			return plan, notFound("folder %q tidak ada di pengaturan", q.Root)
		}
		rel, err := relPath(q.Path)
		if err != nil {
			return plan, bad("%v", err)
		}
		if err := checkDirExists(a.host(r.Path)); err != nil {
			return plan, err
		}
		plan.Root, plan.Path = q.Root, rel
	case "full":
		m, ok := info["manifest"].(fullManifest)
		if !ok {
			return plan, bad("manifest backup tidak terbaca")
		}
		plan.Manifest = m
		wantDB := map[string]manifestDB{}
		for _, d := range m.Databases {
			wantDB[d.Server+"\x00"+d.Database] = d
		}
		seenDB := map[string]bool{}
		seenServer := map[string]bool{}
		for _, d := range q.Databases {
			key := d.Server + "\x00" + d.Database
			md, ok := wantDB[key]
			if !ok {
				return plan, bad("database %s/%s tidak ada di arsip backup", d.Server, d.Database)
			}
			if seenDB[key] {
				continue
			}
			if !ctrNameRe.MatchString(md.Server) || !dbNameRe.MatchString(md.Database) || isSystemDB(md.Database) {
				return plan, bad("database %s/%s di arsip tidak valid", md.Server, md.Database)
			}
			if !seenServer[md.Server] {
				if _, err := a.pgServer(ctx, md.Server); err != nil {
					return plan, err
				}
				seenServer[md.Server] = true
			}
			seenDB[key] = true
			plan.DBs = append(plan.DBs, md)
		}
		rootsInManifest := map[string]manifestRoot{}
		for _, r := range m.Roots {
			rootsInManifest[r.ID] = r
		}
		seenRoot := map[string]bool{}
		cfg := a.cfg.get()
		for _, id := range q.Roots {
			if _, ok := rootsInManifest[id]; !ok {
				return plan, bad("folder %q tidak ada di arsip backup", id)
			}
			r := cfg.root(id)
			if r == nil {
				return plan, bad("folder %q tidak ada lagi di pengaturan", id)
			}
			if err := checkDirExists(a.host(r.Path)); err != nil {
				return plan, err
			}
			if seenRoot[id] {
				continue
			}
			seenRoot[id] = true
			plan.RootIDs = append(plan.RootIDs, id)
		}
		if len(plan.DBs) == 0 && len(plan.RootIDs) == 0 {
			return plan, bad("pilih minimal satu database atau folder untuk dipulihkan")
		}
	default:
		return plan, bad("jenis backup tidak dikenal")
	}
	return plan, nil
}

func checkDirExists(hostPath string) error {
	fi, err := os.Stat(hostPath)
	if err != nil {
		return fsErr(err)
	}
	if !fi.IsDir() {
		return bad("tujuan pemulihan bukan folder")
	}
	return nil
}

func (b *backupRunner) openBackupForRestore(plan restorePlan) (*os.Root, *os.File, error) {
	root, _, err := b.openDir()
	if err != nil {
		return nil, nil, fmt.Errorf("folder backup: %w", err)
	}
	f, err := root.Open(plan.File)
	if err != nil {
		root.Close()
		return nil, nil, fsErr(err)
	}
	fi, err := f.Stat()
	if err != nil || !fi.Mode().IsRegular() {
		f.Close()
		root.Close()
		return nil, nil, notFound("file backup tidak ditemukan")
	}
	return root, f, nil
}

func (b *backupRunner) runRestore(ctx context.Context, plan restorePlan) (string, error) {
	root, f, err := b.openBackupForRestore(plan)
	if err != nil {
		return "", err
	}
	defer root.Close()
	defer f.Close()
	if err := verifyBackupStream(f, b.sigKey); err != nil {
		return "", err
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return "", err
	}
	a := b.a
	cfg := a.cfg.get()
	switch plan.Kind {
	case "postgres":
		if err := a.restorePostgresStream(ctx, plan.Server, plan.Database, f, plan.Size); err != nil {
			return "", err
		}
		return fmt.Sprintf("database %s/%s", plan.Server, plan.Database), nil
	case "files":
		r := cfg.root(plan.Root)
		if r == nil {
			return "", notFound("folder %q tidak ada di pengaturan", plan.Root)
		}
		dest, closeDest, err := a.openRestoreSubdir(*r, plan.Path, cfg.MinFreeBytes)
		if err != nil {
			return "", err
		}
		defer closeDest()
		rd, closer, err := openArchive(f, plan.File)
		if err != nil {
			return "", err
		}
		defer closer()
		tr := tar.NewReader(rd)
		var cnt restoreCounter
		var dirs []dirRestore
		for {
			h, err := tr.Next()
			if errors.Is(err, io.EOF) {
				break
			}
			if err != nil {
				return "", bad("arsip rusak: %v", err)
			}
			if err := restoreTarEntry(ctx, tr, h, dest, h.Name, &cnt, &dirs); err != nil {
				return "", err
			}
		}
		if err := applyDirMetas(dirs); err != nil {
			return "", err
		}
		return fmt.Sprintf("%s: %d file, %d folder, %d tautan", plan.Root, cnt.files, cnt.dirs, cnt.links), nil
	case "full":
		return a.runFullRestore(ctx, f, plan, cfg)
	}
	return "", bad("jenis backup tidak dikenal")
}

func (a *Agent) runFullRestore(ctx context.Context, f *os.File, plan restorePlan, cfg Config) (string, error) {
	rd, closer, err := openArchive(f, plan.File)
	if err != nil {
		return "", err
	}
	defer closer()
	tr := tar.NewReader(rd)
	wantDB := map[string]bool{}
	for _, d := range plan.DBs {
		wantDB[d.Server+"\x00"+d.Database] = true
	}
	seenDB := map[string]bool{}
	wantRoot := map[string]bool{}
	for _, id := range plan.RootIDs {
		wantRoot[id] = true
	}
	dests := map[string]*restoreDest{}
	var closeDests []func()
	defer func() {
		for _, c := range closeDests {
			c()
		}
	}()
	var cnt restoreCounter
	var dirs []dirRestore
	dbCount := 0
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return "", bad("arsip rusak: %v", err)
		}
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		switch {
		case h.Name == fullManifestName:
			continue
		case strings.HasPrefix(h.Name, "databases/"):
			rest := strings.TrimPrefix(h.Name, "databases/")
			server, dbFile, ok := strings.Cut(rest, "/")
			if !ok || strings.Contains(dbFile, "/") {
				continue
			}
			db := strings.TrimSuffix(dbFile, ".sql.gz")
			if db == dbFile {
				continue
			}
			key := server + "\x00" + db
			if !wantDB[key] {
				continue
			}
			if h.Typeflag != tar.TypeReg && h.Typeflag != tar.TypeRegA {
				continue
			}
			if err := a.restorePostgresStream(ctx, server, db, tr, h.Size); err != nil {
				return "", fmt.Errorf("database %s/%s: %w", server, db, err)
			}
			seenDB[key] = true
			dbCount++
		case strings.HasPrefix(h.Name, "files/"):
			rest := strings.TrimPrefix(h.Name, "files/")
			id, rel, ok := strings.Cut(rest, "/")
			if !ok || rel == "" || !wantRoot[id] {
				continue
			}
			d := dests[id]
			if d == nil {
				r := cfg.root(id)
				if r == nil {
					return "", notFound("folder %q tidak ada lagi di pengaturan", id)
				}
				rr, err := os.OpenRoot(a.host(r.Path))
				if err != nil {
					return "", fsErr(err)
				}
				closeDests = append(closeDests, func() { _ = rr.Close() })
				d, err = newRestoreDest(rr, a.host(r.Path), cfg.MinFreeBytes)
				if err != nil {
					return "", err
				}
				dests[id] = d
			}
			if err := restoreTarEntry(ctx, tr, h, d, rel, &cnt, &dirs); err != nil {
				return "", fmt.Errorf("folder %s: %w", id, err)
			}
		}
	}
	for _, d := range plan.DBs {
		if !seenDB[d.Server+"\x00"+d.Database] {
			return "", fmt.Errorf("database %s/%s tidak ditemukan di arsip backup", d.Server, d.Database)
		}
	}
	if err := applyDirMetas(dirs); err != nil {
		return "", err
	}
	return fmt.Sprintf("%d database, %d file, %d folder", dbCount, cnt.files, cnt.dirs), nil
}

// restoreCounter counts what was written. Skipped entries (devices, sockets)
// are ignored; tar archives from this dashboard only hold files, dirs and links.
type restoreCounter struct {
	files, dirs, links, skipped int
}

type restoreDest struct {
	root      *os.Root
	hostPath  string
	remaining int64
}

func newRestoreDest(root *os.Root, hostPath string, minFree int64) (*restoreDest, error) {
	d := &restoreDest{root: root, hostPath: hostPath, remaining: 1 << 62}
	if _, free, ok := statfs(hostPath); ok {
		rem := int64(free) - minFree
		if rem <= 0 {
			return nil, &Error{507, "ruang disk tidak cukup untuk memulihkan"}
		}
		d.remaining = rem
	}
	return d, nil
}

func (a *Agent) openRestoreSubdir(r Root, rel string, minFree int64) (*restoreDest, func(), error) {
	root, err := os.OpenRoot(a.host(r.Path))
	if err != nil {
		return nil, nil, fsErr(err)
	}
	if rel == "." || rel == "" {
		hp := a.host(r.Path)
		d, err := newRestoreDest(root, hp, minFree)
		if err != nil {
			root.Close()
			return nil, nil, err
		}
		return d, func() { _ = root.Close() }, nil
	}
	if err := root.MkdirAll(rel, 0o755); err != nil {
		root.Close()
		return nil, nil, fsErr(err)
	}
	adopt(root, rel)
	sub, err := root.OpenRoot(rel)
	_ = root.Close()
	if err != nil {
		return nil, nil, fsErr(err)
	}
	hp := a.host(path.Join(r.Path, rel))
	d, err := newRestoreDest(sub, hp, minFree)
	if err != nil {
		sub.Close()
		return nil, nil, err
	}
	return d, func() { _ = sub.Close() }, nil
}

type dirRestore struct {
	root  *os.Root
	rel   string
	mode  fs.FileMode
	uid   int
	gid   int
	mtime time.Time
}

// cleanArchiveRel turns a tar entry name into a safe path inside the
// destination root. Absolute names and names escaping the root are refused.
func cleanArchiveRel(name string) (string, error) {
	if name == "" {
		return "", nil
	}
	if strings.HasPrefix(name, "/") {
		return "", bad("arsip berisi path berbahaya: %s", name)
	}
	n := strings.ReplaceAll(name, `\`, "/")
	c := path.Clean(n)
	if c == "." {
		return "", nil
	}
	if !fs.ValidPath(c) {
		return "", bad("arsip berisi path berbahaya: %s", name)
	}
	return c, nil
}

func tarMode(m int64) fs.FileMode {
	return os.FileMode(m) & (os.ModePerm | os.ModeSetuid | os.ModeSetgid | os.ModeSticky)
}

// restoreTarEntry writes one archive entry into dest. Regular files are
// written to a temporary name and renamed into place, so an interrupted
// restore never leaves a half-written file.
func restoreTarEntry(ctx context.Context, tr *tar.Reader, h *tar.Header, dest *restoreDest, rawName string, cnt *restoreCounter, dirs *[]dirRestore) error {
	rel, err := cleanArchiveRel(rawName)
	if err != nil {
		return err
	}
	if rel == "" {
		return nil
	}
	switch h.Typeflag {
	case tar.TypeDir:
		mode := tarMode(h.Mode).Perm()
		if mode == 0 {
			mode = 0o755
		}
		if fi, err := dest.root.Lstat(rel); err == nil {
			if !fi.IsDir() {
				return conflict("%s sudah ada dan bukan folder", rel)
			}
		} else if err := dest.root.MkdirAll(rel, mode|0o700); err != nil {
			return fsErr(err)
		}
		*dirs = append(*dirs, dirRestore{root: dest.root, rel: rel, mode: mode, uid: h.Uid, gid: h.Gid, mtime: h.ModTime})
		cnt.dirs++
	case tar.TypeReg, tar.TypeRegA:
		if h.Size > dest.remaining {
			return &Error{507, "ruang disk tidak cukup untuk memulihkan " + rel}
		}
		if fi, err := dest.root.Lstat(rel); err == nil && fi.IsDir() {
			return conflict("%s adalah folder; tidak bisa diganti dengan file", rel)
		}
		dir := path.Dir(rel)
		if dir != "." {
			if err := dest.root.MkdirAll(dir, 0o755); err != nil {
				return fsErr(err)
			}
		}
		tmp := path.Join(dir, "."+path.Base(rel)+".vd-rst-"+randSuffix())
		f, err := dest.root.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if err != nil {
			return fsErr(err)
		}
		n, cerr := copyCtx(ctx, f, io.LimitReader(tr, h.Size))
		if cerr == nil && n != h.Size {
			cerr = io.ErrUnexpectedEOF
		}
		if cerr == nil {
			cerr = f.Sync()
		}
		if e := f.Close(); cerr == nil {
			cerr = e
		}
		if cerr != nil {
			_ = dest.root.Remove(tmp)
			return fsErr(cerr)
		}
		mode := tarMode(h.Mode).Perm()
		if mode == 0 {
			mode = 0o644
		}
		if err := dest.root.Chmod(tmp, mode); err != nil {
			_ = dest.root.Remove(tmp)
			return fsErr(err)
		}
		if os.Geteuid() == 0 {
			if err := dest.root.Lchown(tmp, h.Uid, h.Gid); err != nil {
				_ = dest.root.Remove(tmp)
				return fmt.Errorf("gagal mengatur pemilik %s: %w", rel, err)
			}
		}
		if !h.ModTime.IsZero() {
			_ = dest.root.Chtimes(tmp, h.ModTime, h.ModTime)
		}
		if err := dest.root.Rename(tmp, rel); err != nil {
			_ = dest.root.Remove(tmp)
			return fsErr(err)
		}
		dest.remaining -= h.Size
		cnt.files++
	case tar.TypeSymlink:
		if h.Linkname == "" {
			cnt.skipped++
			return nil
		}
		dir := path.Dir(rel)
		if dir != "." {
			if err := dest.root.MkdirAll(dir, 0o755); err != nil {
				return fsErr(err)
			}
		}
		if fi, err := dest.root.Lstat(rel); err == nil {
			if fi.IsDir() {
				return conflict("%s adalah folder; tidak bisa diganti dengan tautan", rel)
			}
			_ = dest.root.Remove(rel)
		}
		if err := dest.root.Symlink(h.Linkname, rel); err != nil {
			return fsErr(err)
		}
		if os.Geteuid() == 0 {
			_ = dest.root.Lchown(rel, h.Uid, h.Gid)
		}
		cnt.links++
	default:
		cnt.skipped++
	}
	return nil
}

func applyDirMetas(dirs []dirRestore) error {
	for i := len(dirs) - 1; i >= 0; i-- {
		d := dirs[i]
		if d.mode != 0 {
			_ = d.root.Chmod(d.rel, d.mode)
		}
		if os.Geteuid() == 0 {
			if err := d.root.Lchown(d.rel, d.uid, d.gid); err != nil {
				return fmt.Errorf("gagal mengatur pemilik folder %s: %w", d.rel, err)
			}
		}
		if !d.mtime.IsZero() {
			_ = d.root.Chtimes(d.rel, d.mtime, d.mtime)
		}
	}
	return nil
}

// restorePostgresStream restores a gzip'd plain SQL dump (pg_dump format) into
// targetDB of server. It first restores into a temporary database and only
// swaps it in when psql succeeded, so a broken dump never leaves the existing
// database empty.
func (a *Agent) restorePostgresStream(ctx context.Context, server, targetDB string, r io.Reader, size int64) error {
	s, err := a.pgServer(ctx, server)
	if err != nil {
		return err
	}
	if !dbNameRe.MatchString(targetDB) {
		return bad("nama database tujuan tidak valid")
	}
	if isSystemDB(targetDB) {
		return bad("database sistem tidak bisa dipakai sebagai tujuan pemulihan")
	}
	if size < 0 {
		return bad("ukuran file backup tidak valid")
	}
	owner := s.User
	out, _, qerr := a.psql(ctx, s, "postgres", "SELECT pg_get_userbyid(datdba) FROM pg_database WHERE datname = "+sqlQuote(targetDB), true, 4096)
	if qerr == nil {
		_, rows, _, _ := parseTable(out, 10)
		if len(rows) == 1 && rows[0][0] != "" {
			owner = rows[0][0]
		}
	}
	runSQL := func(sql string) error {
		code, stderr, err := a.docker.Exec(ctx, s.Name, []string{"psql", "-X", "-v", "ON_ERROR_STOP=1", "-U", s.User, "-d", "postgres", "-c", sql}, nil, io.Discard)
		if err != nil {
			return err
		}
		if code != 0 {
			msg := strings.TrimSpace(stderr)
			if msg == "" {
				msg = fmt.Sprintf("psql keluar dengan kode %d", code)
			}
			return &Error{500, strings.TrimPrefix(msg, "psql:")}
		}
		return nil
	}
	dropDB := func(name string) {
		cctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		_, _, _ = a.docker.Exec(cctx, s.Name, []string{"psql", "-X", "-U", s.User, "-d", "postgres", "-c", "DROP DATABASE IF EXISTS " + quoteIdent(name) + " WITH (FORCE)"}, nil, io.Discard)
	}
	temp := "vpsdash_rst_" + randSuffix()
	if err := runSQL("CREATE DATABASE " + quoteIdent(temp) + " OWNER " + quoteIdent(owner) + " TEMPLATE template0"); err != nil {
		return fmt.Errorf("membuat database sementara: %w", err)
	}
	keepTemp := false
	defer func() {
		if !keepTemp {
			dropDB(temp)
		}
	}()
	fname := "vpsdash-restore-" + randSuffix() + ".sql.gz"
	if err := a.docker.PutFile(ctx, s.Name, "/tmp", fname, size, r, 0o600); err != nil {
		return fmt.Errorf("mengunggah dump ke container: %w", err)
	}
	defer func() {
		cctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		_, _, _ = a.docker.Exec(cctx, s.Name, []string{"rm", "-f", "/tmp/" + fname}, nil, io.Discard)
	}()
	script := `gzip -t "$1" && gzip -dc "$1" | psql -X -v ON_ERROR_STOP=1 --single-transaction -U "$2" -d "$3"`
	code, stderr, err := a.docker.Exec(ctx, s.Name, []string{"sh", "-c", script, "sh", "/tmp/" + fname, s.User, temp}, nil, io.Discard)
	if err != nil {
		return err
	}
	if code != 0 {
		msg := strings.TrimSpace(stderr)
		if msg == "" {
			msg = fmt.Sprintf("psql keluar dengan kode %d", code)
		}
		return &Error{500, "psql gagal memulihkan: " + msg}
	}
	if err := runSQL("DROP DATABASE IF EXISTS " + quoteIdent(targetDB) + " WITH (FORCE)"); err != nil {
		return fmt.Errorf("menghapus database lama: %w", err)
	}
	if err := runSQL("ALTER DATABASE " + quoteIdent(temp) + " RENAME TO " + quoteIdent(targetDB)); err != nil {
		keepTemp = true // the restored data is in temp; do not throw it away
		return &Error{500, fmt.Sprintf("database sementara %s berisi data hasil restore tetapi gagal diganti nama menjadi %s: %v", temp, targetDB, err)}
	}
	keepTemp = true
	return nil
}

func sqlQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", "''") + "'"
}
