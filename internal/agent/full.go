package agent

import (
	"archive/tar"
	"compress/gzip"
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
)

// A full backup is one .tar.gz archive containing everything the dashboard
// manages: all user databases of every enabled Postgres server (as .sql.gz
// dumps), every configured folder (Home, Docker volumes, certificates) and a
// manifest describing the archive. The manifest is the first entry, so the
// Restore page can recognise and inspect the archive without reading it all.
const (
	backupFormatFull = "vpsdash-full"
	backupFullVer    = 1
	fullManifestName = "vpsdash-full.json"
)

type manifestDB struct {
	Server   string `json:"server"`
	Database string `json:"database"`
	User     string `json:"user,omitempty"`
}

type manifestRoot struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Path     string `json:"path"`
	ReadOnly bool   `json:"readOnly,omitempty"`
}

type fullManifest struct {
	Format     string         `json:"format"`
	Version    int            `json:"version"`
	CreatedAt  int64          `json:"createdAt"`
	ServerName string         `json:"serverName,omitempty"`
	Databases  []manifestDB   `json:"databases"`
	Roots      []manifestRoot `json:"roots"`
	Excluded   []string       `json:"excluded,omitempty"`
}

func isSystemDB(name string) bool {
	switch name {
	case "postgres", "template0", "template1":
		return true
	}
	return false
}

func pgEffectiveUser(s pgServer) string {
	if s.User != "" {
		return s.User
	}
	if s.Default != "" {
		return s.Default
	}
	return "postgres"
}

// pgDatabaseNames lists the user databases of one Postgres server, excluding
// system/template databases.
func (a *Agent) pgDatabaseNames(ctx context.Context, s pgServer) ([]string, error) {
	s.User = pgEffectiveUser(s)
	out, _, err := a.psql(ctx, s, "postgres", `SELECT datname FROM pg_database WHERE NOT datistemplate AND datname <> 'postgres' ORDER BY 1`, true, 1<<20)
	if err != nil {
		return nil, err
	}
	_, rows, _, _ := parseTable(out, 10000)
	names := make([]string, 0, len(rows))
	for _, r := range rows {
		if len(r) == 0 || !dbNameRe.MatchString(r[0]) || isSystemDB(r[0]) {
			continue
		}
		names = append(names, r[0])
	}
	sort.Strings(names)
	return names, nil
}

// fullPlan builds the manifest for a new full backup: every enabled Postgres
// server must be running and every database is listed; every configured root
// is included. Failing here is better than silently leaving data out.
func (a *Agent) fullPlan(ctx context.Context) (fullManifest, error) {
	cfg := a.cfg.get()
	m := fullManifest{Format: backupFormatFull, Version: backupFullVer, CreatedAt: time.Now().Unix(), ServerName: cfg.ServerName,
		Databases: []manifestDB{}, Roots: []manifestRoot{}}
	servers, err := a.pgServers(ctx)
	if err != nil {
		return m, err
	}
	for _, s := range servers {
		if !s.Enabled {
			continue
		}
		if s.State != "running" {
			return m, conflict("container %s tidak berjalan; backup semua data dibatalkan", s.Name)
		}
		names, err := a.pgDatabaseNames(ctx, s)
		if err != nil {
			return m, fmt.Errorf("daftar database %s: %w", s.Name, err)
		}
		user := pgEffectiveUser(s)
		for _, db := range names {
			m.Databases = append(m.Databases, manifestDB{Server: s.Name, Database: db, User: user})
		}
	}
	for _, r := range cfg.Roots {
		m.Roots = append(m.Roots, manifestRoot{ID: r.ID, Name: r.Name, Path: r.Path, ReadOnly: r.ReadOnly})
		if rel, inside, err := pathUnder(r.Path, cfg.BackupDir); err == nil && inside {
			if rel == "." {
				return m, bad("folder backup %s sama dengan folder %s; pilih folder backup lain", cfg.BackupDir, r.Name)
			}
			m.Excluded = append(m.Excluded, path.Join(r.ID, rel))
		}
	}
	return m, nil
}

// pathUnder reports whether target is base or inside base, and returns target
// relative to base ("." when equal). Both paths are absolute host paths.
func pathUnder(base, target string) (string, bool, error) {
	base, target = path.Clean(base), path.Clean(target)
	if base == target {
		return ".", true, nil
	}
	if base == "/" {
		if strings.HasPrefix(target, "/") {
			return strings.TrimPrefix(target, "/"), true, nil
		}
		return "", false, nil
	}
	if strings.HasPrefix(target, base+"/") {
		return strings.TrimPrefix(target, base+"/"), true, nil
	}
	return "", false, nil
}

// writeFullArchive streams a complete full backup into w.
func (a *Agent) writeFullArchive(ctx context.Context, root *os.Root, m fullManifest, w io.Writer, upd *progressUpdater, gate *pauseGate, sigKey []byte) error {
	cfg := a.cfg.get()
	items := len(m.Databases) + len(m.Roots)
	var total int64
	for _, db := range m.Databases {
		if gate != nil {
			if err := gate.wait(ctx); err != nil {
				return err
			}
		}
		if sz, err := a.pgDatabaseSize(ctx, db.Server, db.Database); err == nil {
			total += sz
		}
	}
	for _, r := range m.Roots {
		if gate != nil {
			if err := gate.wait(ctx); err != nil {
				return err
			}
		}
		src, _, err := a.openRoot(r.ID, false)
		if err != nil {
			return fmt.Errorf("folder %s: %w", r.Name, err)
		}
		skip := ""
		if rel, inside, _ := pathUnder(r.Path, cfg.BackupDir); inside && rel != "." {
			skip = rel
		}
		sz, _, err := treeSizeSkip(ctx, src, skip, gate)
		_ = src.Close()
		if err != nil {
			return fmt.Errorf("folder %s: %w", r.Name, err)
		}
		total += sz
	}
	upd.startPlan(items, total)
	if gate != nil {
		w = &pauseWriter{w: w, g: gate, ctx: ctx}
	}
	gz := gzip.NewWriter(w)
	sw, err := newSigWriter(gz, sigKey)
	if err != nil {
		_ = gz.Close()
		return err
	}
	tw := tar.NewWriter(sw)
	fail := func(err error) error {
		_ = tw.Close()
		_ = gz.Close()
		return err
	}
	man, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return fail(err)
	}
	now := time.Now()
	if err := writeTarBytes(tw, fullManifestName, 0o600, man, now); err != nil {
		return fail(err)
	}
	item := 0
	// Databases first: the Restore page can then stream the archive once and
	// restore databases before touching the filesystem.
	for _, db := range m.Databases {
		if err := ctx.Err(); err != nil {
			return fail(err)
		}
		if !ctrNameRe.MatchString(db.Server) || !dbNameRe.MatchString(db.Database) || isSystemDB(db.Database) {
			return fail(bad("database %s/%s tidak valid", db.Server, db.Database))
		}
		item++
		upd.setItem(item, items, "database", db.Server+" / "+db.Database, "")
		tmp := ".vpsdash-full-" + randSuffix() + ".sql.gz"
		f, err := root.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if err != nil {
			return fail(fmt.Errorf("berkas sementara backup: %w", err))
		}
		var dumpDst io.Writer = f
		if gate != nil {
			dumpDst = &pauseWriter{w: f, g: gate, ctx: ctx}
		}
		var onBytes func(int64)
		if upd != nil {
			onBytes = upd.addBytes
		}
		derr := a.pgDumpToProgress(ctx, db.Server, db.Database, dumpDst, onBytes, sigKey)
		if cerr := f.Close(); derr == nil {
			derr = cerr
		}
		if derr != nil {
			_ = root.Remove(tmp)
			return fail(fmt.Errorf("database %s/%s: %w", db.Server, db.Database, derr))
		}
		info, cerr := root.Stat(tmp)
		if cerr != nil {
			_ = root.Remove(tmp)
			return fail(cerr)
		}
		rf, err := root.Open(tmp)
		if err != nil {
			_ = root.Remove(tmp)
			return fail(err)
		}
		name := path.Join("databases", db.Server, db.Database+".sql.gz")
		err = tw.WriteHeader(&tar.Header{Typeflag: tar.TypeReg, Name: name, Mode: 0o600, Size: info.Size(), ModTime: now})
		if err == nil {
			_, err = copyCtx(ctx, tw, rf)
		}
		_ = rf.Close()
		_ = root.Remove(tmp)
		if err != nil {
			return fail(err)
		}
		upd.flush()
	}
	// Files for every configured root.
	for _, r := range m.Roots {
		if err := ctx.Err(); err != nil {
			return fail(err)
		}
		item++
		upd.setItem(item, items, "folder", r.Name, r.Path)
		src, _, err := a.openRoot(r.ID, false)
		if err != nil {
			return fail(fmt.Errorf("folder %s: %w", r.Name, err))
		}
		skip := ""
		if rel, inside, _ := pathUnder(r.Path, cfg.BackupDir); inside && rel != "." {
			skip = rel
		}
		var hooks *tarHooks
		if upd != nil {
			hooks = &tarHooks{file: func(name string, size int64) { upd.setDetail(name) }, bytes: upd.addBytes}
		}
		err = tarTreePrefixed(ctx, src, path.Join("files", r.ID), skip, tw, hooks, gate)
		_ = src.Close()
		if err != nil {
			return fail(fmt.Errorf("folder %s: %w", r.Name, err))
		}
		upd.flush()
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

// treeSizeSkip adds up the regular file sizes of a root, leaving out skip
// (a relative folder from the backup directory).
func treeSizeSkip(ctx context.Context, root *os.Root, skip string, gate *pauseGate) (int64, int, error) {
	var size int64
	var n int
	err := fs.WalkDir(root.FS(), ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if p == "." {
			return nil
		}
		if skip != "" && (p == skip || strings.HasPrefix(p, skip+"/")) {
			if d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if gate != nil {
			if err := gate.wait(ctx); err != nil {
				return err
			}
		}
		if d.Type().IsRegular() {
			if fi, err := d.Info(); err == nil {
				size += fi.Size()
			}
		}
		n++
		return nil
	})
	return size, n, err
}

func writeTarBytes(tw *tar.Writer, name string, mode int64, data []byte, mtime time.Time) error {
	if err := tw.WriteHeader(&tar.Header{Typeflag: tar.TypeReg, Name: name, Mode: mode, Size: int64(len(data)), ModTime: mtime}); err != nil {
		return err
	}
	_, err := tw.Write(data)
	return err
}

// tarTreePrefixed archives rel (a folder) of src under prefix. Paths are
// stored relative to src, prefixed by prefix, so restore can route each entry
// by root ID. skip, when set, is a relative folder left out of the archive.
func tarTreePrefixed(ctx context.Context, src *os.Root, prefix, skip string, tw *tar.Writer, hook *tarHooks, gate *pauseGate) error {
	return fs.WalkDir(src.FS(), ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if p == "." {
			return nil
		}
		if skip != "" && (p == skip || strings.HasPrefix(p, skip+"/")) {
			if d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if gate != nil {
			if err := gate.wait(ctx); err != nil {
				return err
			}
		}
		fi, err := d.Info()
		if err != nil {
			return err
		}
		link := ""
		if d.Type()&fs.ModeSymlink != 0 {
			link, _ = src.Readlink(p)
		} else if !d.IsDir() && !d.Type().IsRegular() {
			return nil
		}
		h, err := tar.FileInfoHeader(fi, link)
		if err != nil {
			return err
		}
		h.Name = path.Join(prefix, p)
		if d.IsDir() {
			h.Name += "/"
		}
		if err := tw.WriteHeader(h); err != nil {
			return err
		}
		if d.Type().IsRegular() {
			if hook != nil && hook.file != nil {
				hook.file(p, fi.Size())
			}
			f, err := src.Open(p)
			if err != nil {
				return err
			}
			var out io.Writer = tw
			if hook != nil && hook.bytes != nil {
				out = &progressWriter{w: tw, add: hook.bytes}
			}
			_, err = copyCtx(ctx, out, f)
			_ = f.Close()
			return err
		}
		return nil
	})
}

func copyCtx(ctx context.Context, dst io.Writer, src io.Reader) (int64, error) {
	buf := make([]byte, 64<<10)
	var total int64
	for {
		if err := ctx.Err(); err != nil {
			return total, err
		}
		n, rerr := src.Read(buf)
		if n > 0 {
			w, werr := dst.Write(buf[:n])
			total += int64(w)
			if werr != nil {
				return total, werr
			}
			if w != n {
				return total, io.ErrShortWrite
			}
		}
		if rerr == io.EOF {
			return total, nil
		}
		if rerr != nil {
			return total, rerr
		}
	}
}

// openArchive returns a reader over the (optionally gzip'd) tar stream of a
// backup file plus a close function.
func openArchive(f *os.File, name string) (io.Reader, func() error, error) {
	lower := strings.ToLower(name)
	if strings.HasSuffix(lower, ".tar") {
		return f, func() error { return nil }, nil
	}
	gz, err := gzip.NewReader(f)
	if err != nil {
		return nil, nil, bad("bukan file gzip yang valid")
	}
	return gz, gz.Close, nil
}

// inspectBackup describes a backup file for the Restore page. Full backups
// are recognised by their manifest (always the first entry); other tar
// archives are folder backups.
func inspectBackup(f *os.File, name string) (map[string]any, error) {
	lower := strings.ToLower(name)
	if strings.HasSuffix(lower, ".sql.gz") {
		return map[string]any{"kind": "postgres"}, nil
	}
	if !strings.HasSuffix(lower, ".tar.gz") && !strings.HasSuffix(lower, ".tgz") && !strings.HasSuffix(lower, ".tar") {
		return nil, bad("jenis file backup tidak dikenali (didukung: .sql.gz, .tar.gz)")
	}
	r, closer, err := openArchive(f, name)
	if err != nil {
		return nil, err
	}
	defer closer()
	tr := tar.NewReader(r)
	top := []string{}
	seenTop := map[string]bool{}
	// The manifest is always the first entry of a full backup, so the check
	// is cheap. For folder archives only the first few headers are read;
	// skipping a huge file would decompress the whole thing just to list names
	// the restore form does not need.
	for i := 0; i < 50; i++ {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, bad("arsip rusak: %v", err)
		}
		if h.Name == fullManifestName {
			data, err := io.ReadAll(io.LimitReader(tr, 4<<20))
			if err != nil {
				return nil, bad("arsip rusak: %v", err)
			}
			var m fullManifest
			if err := json.Unmarshal(data, &m); err != nil {
				return nil, bad("manifest backup rusak: %v", err)
			}
			if m.Format != backupFormatFull {
				return nil, bad("format backup tidak dikenal")
			}
			if m.Version != backupFullVer {
				return nil, bad("versi backup (v%d) tidak didukung oleh dashboard ini", m.Version)
			}
			return map[string]any{"kind": "full", "manifest": m}, nil
		}
		name := strings.TrimPrefix(strings.TrimSuffix(h.Name, "/"), "./")
		if name == "" || name == "." {
			continue
		}
		first := name
		if i := strings.IndexByte(name, '/'); i > 0 {
			first = name[:i]
		}
		if !seenTop[first] && len(top) < 20 {
			seenTop[first] = true
			top = append(top, first)
		}
		if (h.Typeflag == tar.TypeReg || h.Typeflag == tar.TypeRegA) && h.Size > 4<<20 {
			break
		}
	}
	return map[string]any{"kind": "files", "top": top}, nil
}
