package agent

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"
	"testing"

	"vpsdash/internal/wire"
)

func newBackupTestAgent(t *testing.T) (*Agent, string) {
	t.Helper()
	a, host := newTestAgent(t)
	if err := a.cfg.update(func(c *Config) error {
		c.Roots = []Root{{ID: "t", Name: "Test", Path: "/data"}}
		c.BackupDir = "/backups"
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	a.backups = newBackupRunner(a)
	a.registerBackups()
	return a, host
}

func TestFullArchiveInspectAndRestore(t *testing.T) {
	a, host := newBackupTestAgent(t)
	if err := os.WriteFile(filepath.Join(host, "data", "a.txt"), []byte("hello"), 0o640); err != nil {
		t.Fatal(err)
	}
	// The backup folder lives inside the root in this test; it must be left out.
	if err := a.cfg.update(func(c *Config) error { c.BackupDir = "/data/backups"; c.Roots[0].Path = "/data"; return nil }); err != nil {
		t.Fatal(err)
	}
	root, dir, err := a.backups.openDir()
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	m := fullManifest{Format: backupFormatFull, Version: backupFullVer, CreatedAt: 1, Databases: []manifestDB{},
		Roots: []manifestRoot{{ID: "t", Name: "Test", Path: "/data"}}, Excluded: []string{"t:backups"}}
	var buf bytes.Buffer
	if err := a.writeFullArchive(context.Background(), root, m, &buf); err != nil {
		t.Fatal(err)
	}
	name := "full__20260101-000000.tar.gz"
	if err := os.WriteFile(filepath.Join(dir, name), buf.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	f, err := os.Open(filepath.Join(dir, name))
	if err != nil {
		t.Fatal(err)
	}
	info, err := inspectBackup(f, name)
	f.Close()
	if err != nil {
		t.Fatal(err)
	}
	if info["kind"] != "full" {
		t.Fatalf("kind = %v", info["kind"])
	}
	// Verify the backup folder was not archived.
	f, _ = os.Open(filepath.Join(dir, name))
	gz, _ := gzip.NewReader(f)
	tr := tar.NewReader(gz)
	for {
		h, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(h.Name, "backups") {
			t.Fatalf("backup dir archived: %s", h.Name)
		}
	}
	gz.Close()
	f.Close()

	// Change the file, then restore it from the full archive.
	if err := os.WriteFile(filepath.Join(host, "data", "a.txt"), []byte("changed"), 0o600); err != nil {
		t.Fatal(err)
	}
	plan, err := a.prepareRestore(context.Background(), restoreParams{File: name, Kind: "full", Roots: []string{"t"}})
	if err != nil {
		t.Fatal(err)
	}
	detail, err := a.backups.runRestore(context.Background(), plan)
	if err != nil {
		t.Fatalf("restore: %v (%s)", err, detail)
	}
	b, _ := os.ReadFile(filepath.Join(host, "data", "a.txt"))
	if string(b) != "hello" {
		t.Fatalf("restored content = %q", b)
	}
}

func TestFolderRestoreAndTraversal(t *testing.T) {
	a, host := newBackupTestAgent(t)
	// A folder backup made by the existing files job (no manifest).
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	write := func(name, content string) {
		tw.WriteHeader(&tar.Header{Name: name, Mode: 0o644, Size: int64(len(content))})
		tw.Write([]byte(content))
	}
	write("sub/one.txt", "one")
	tw.Close()
	gz.Close()
	root, dir, err := a.backups.openDir()
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	name := "files__20260101-000000.tar.gz"
	if err := os.WriteFile(filepath.Join(dir, name), buf.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	plan, err := a.prepareRestore(context.Background(), restoreParams{File: name, Root: "t", Path: "target"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.backups.runRestore(context.Background(), plan); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join(host, "data", "target", "sub", "one.txt"))
	if err != nil || string(b) != "one" {
		t.Fatalf("restored file: %q %v", b, err)
	}

	// An archive with an escaping name must be refused and write nothing.
	var bad bytes.Buffer
	gz2 := gzip.NewWriter(&bad)
	tw2 := tar.NewWriter(gz2)
	tw2.WriteHeader(&tar.Header{Name: "../evil.txt", Mode: 0o644, Size: 3})
	tw2.Write([]byte("bad"))
	tw2.Close()
	gz2.Close()
	badName := "bad__20260101-000000.tar.gz"
	if err := os.WriteFile(filepath.Join(dir, badName), bad.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	plan, err = a.prepareRestore(context.Background(), restoreParams{File: badName, Root: "t", Path: "target2"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.backups.runRestore(context.Background(), plan); err == nil {
		t.Fatal("traversal archive accepted")
	}
	if _, err := os.Stat(filepath.Join(host, "data", "evil.txt")); err == nil {
		t.Fatal("file written outside target")
	}
}

func TestRestoreValidationAndRoles(t *testing.T) {
	a, host := newBackupTestAgent(t)
	root, dir, err := a.backups.openDir()
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	name := "x__20260101-000000.sql.gz"
	if err := os.WriteFile(filepath.Join(dir, name), []byte("not really"), 0o600); err != nil {
		t.Fatal(err)
	}
	// Operator cannot restore.
	if code, _ := call(a, wire.RoleOperator, "backups.restore", map[string]any{"file": name}); code != 403 {
		t.Fatalf("operator restore: %d", code)
	}
	// System database is refused even before talking to Docker.
	if code, _ := call(a, wire.RoleAdmin, "backups.restore", map[string]any{"file": name, "kind": "postgres", "server": "db", "database": "postgres"}); code != 400 {
		t.Fatalf("system db restore: %d", code)
	}
	// Missing file.
	if code, _ := call(a, wire.RoleAdmin, "backups.inspect", map[string]any{"file": "nope__x.sql.gz"}); code != 404 {
		t.Fatalf("missing inspect: %d", code)
	}
	// Folder target outside the root.
	plan, err := a.prepareRestore(context.Background(), restoreParams{File: name, Root: "t", Path: "../x"})
	if err == nil {
		_ = plan
		t.Fatal("escaping target accepted")
	}
	_ = host
}

func TestConfigAcceptsFullJob(t *testing.T) {
	c := defaultConfig()
	c.Roots = []Root{{ID: "home", Name: "Home", Path: "/home/x"}}
	c.Jobs = []BackupJob{{ID: "all", Name: "All", Kind: "full", Schedule: "daily", Time: "02:00", Keep: 3, Server: "ignored", Root: "ignored", Path: "ignored"}}
	if err := c.validate(); err != nil {
		t.Fatalf("full job refused: %v", err)
	}
	if c.Jobs[0].Server != "" || c.Jobs[0].Root != "" || c.Jobs[0].Path != "" {
		t.Fatalf("full job kept source fields: %+v", c.Jobs[0])
	}
}

func TestInspectFolderArchive(t *testing.T) {
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	tw.WriteHeader(&tar.Header{Name: "uploads/a.txt", Mode: 0o644, Size: 1})
	tw.Write([]byte("x"))
	tw.Close()
	gz.Close()
	f, err := os.CreateTemp(t.TempDir(), "*.tar.gz")
	if err != nil {
		t.Fatal(err)
	}
	name := path.Base(f.Name())
	f.Write(buf.Bytes())
	f.Seek(0, io.SeekStart)
	info, err := inspectBackup(f, name)
	f.Close()
	if err != nil {
		t.Fatal(err)
	}
	if info["kind"] != "files" {
		t.Fatalf("kind = %v", info["kind"])
	}
	top, _ := info["top"].([]string)
	if len(top) != 1 || top[0] != "uploads" {
		t.Fatalf("top = %v", info["top"])
	}
	_ = json.Valid
}
