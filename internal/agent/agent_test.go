package agent

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"vpsdash/internal/wire"
)

func newTestAgent(t *testing.T) (*Agent, string) {
	t.Helper()
	host := t.TempDir()
	data := t.TempDir()
	if err := os.MkdirAll(filepath.Join(host, "data", "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(host, "secret.txt"), []byte("outside"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := loadConfig(data)
	if err != nil {
		t.Fatal(err)
	}
	if err := cfg.update(func(c *Config) error {
		c.Roots = []Root{{ID: "t", Name: "Test", Path: "/data"}, {ID: "ro", Name: "RO", Path: "/data", ReadOnly: true}}
		c.Jobs = nil
		c.MinFreeBytes = 0
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	au, err := openAudit(data)
	if err != nil {
		t.Fatal(err)
	}
	a := &Agent{opt: Options{HostPrefix: host, DataDir: data}, log: slog.New(slog.NewTextHandler(io.Discard, nil)), cfg: cfg, audit: au,
		actions: map[string]*Action{}, self: map[string]bool{}, owners: newOwners(filepath.Join(host, "etc"))}
	a.registerFiles()
	a.registerSettings()
	return a, host
}

func call(a *Agent, role wire.Role, action string, params any) (int, map[string]any) {
	b, _ := json.Marshal(params)
	req := httptest.NewRequest(http.MethodPost, "/v1/"+action, bytes.NewReader(b))
	req.Header.Set(wire.HActor, "tester")
	req.Header.Set(wire.HRole, role.String())
	w := httptest.NewRecorder()
	a.ServeHTTP(w, req)
	var out map[string]any
	_ = json.Unmarshal(w.Body.Bytes(), &out)
	return w.Code, out
}

func TestRelPath(t *testing.T) {
	ok := map[string]string{"": ".", ".": ".", "a/b": "a/b", "/a/b/": "a/b", "a/./b": "a/b", "a/../b": "b"}
	for in, want := range ok {
		got, err := relPath(in)
		if err != nil || got != want {
			t.Errorf("relPath(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	for _, in := range []string{"..", "../x", "a/../../x", "x\x00y"} {
		if _, err := relPath(in); err == nil {
			t.Errorf("relPath(%q) accepted", in)
		}
	}
}

func TestConfigRejectsDangerousRoots(t *testing.T) {
	for _, p := range []string{"/proc", "/sys/kernel", "/dev", "relative", "/a/../b"} {
		c := defaultConfig()
		c.Roots = []Root{{ID: "x", Name: "X", Path: p}}
		if err := c.validate(); err == nil {
			t.Errorf("root %q accepted", p)
		}
	}
	c := defaultConfig()
	c.Roots = []Root{{ID: "x", Name: "X", Path: "/"}}
	if err := c.validate(); err == nil {
		t.Error("writable / accepted")
	}
	c.Roots[0].ReadOnly = true
	if err := c.validate(); err != nil {
		t.Errorf("read-only / refused: %v", err)
	}
}

func TestFilesStayInsideRoot(t *testing.T) {
	a, host := newTestAgent(t)
	// A symlink that points out of the root must not be followed.
	if err := os.Symlink(filepath.Join(host, "secret.txt"), filepath.Join(host, "data", "escape")); err != nil {
		t.Fatal(err)
	}
	if code, out := call(a, wire.RoleAdmin, "files.read", map[string]any{"root": "t", "path": "escape"}); code == 200 {
		t.Fatalf("read through escaping symlink: %v", out)
	}
	if code, _ := call(a, wire.RoleAdmin, "files.read", map[string]any{"root": "t", "path": "../secret.txt"}); code == 200 {
		t.Fatal("read with ..")
	}
	content := "hello"
	if code, out := call(a, wire.RoleAdmin, "files.write", map[string]any{"root": "t", "path": "escape", "content": content, "overwrite": true}); code == 200 {
		t.Fatalf("write through symlink accepted: %v", out)
	}
	b, _ := os.ReadFile(filepath.Join(host, "secret.txt"))
	if string(b) != "outside" {
		t.Fatal("file outside the root changed")
	}
}

func TestRolesAndReadOnly(t *testing.T) {
	a, host := newTestAgent(t)
	if code, _ := call(a, wire.RoleOperator, "files.write", map[string]any{"root": "t", "path": "a.txt", "content": "x"}); code != 403 {
		t.Fatalf("operator write: got %d, want 403", code)
	}
	if code, _ := call(a, wire.RoleViewer, "files.list", map[string]any{"root": "t"}); code != 403 {
		t.Fatalf("viewer list: got %d, want 403", code)
	}
	if code, _ := call(a, wire.RoleAdmin, "files.write", map[string]any{"root": "ro", "path": "a.txt", "content": "x"}); code != 403 {
		t.Fatalf("write to read-only root: got %d, want 403", code)
	}
	if code, out := call(a, wire.RoleAdmin, "files.write", map[string]any{"root": "t", "path": "a.txt", "content": "x"}); code != 200 {
		t.Fatalf("admin write: %d %v", code, out)
	}
	if b, _ := os.ReadFile(filepath.Join(host, "data", "a.txt")); string(b) != "x" {
		t.Fatal("content not written")
	}
	// Writing again without the loaded mtime is a conflict, not a silent overwrite.
	if code, _ := call(a, wire.RoleAdmin, "files.write", map[string]any{"root": "t", "path": "a.txt", "content": "y"}); code != 409 {
		t.Fatalf("second write without mtime: got %d, want 409", code)
	}
	if code, _ := call(a, wire.RoleAdmin, "files.delete", map[string]any{"root": "t", "paths": []string{"."}}); code != 400 {
		t.Fatalf("deleting the root itself: got %d, want 400", code)
	}
	if code, _ := call(a, wire.RoleAdmin, "nope.nope", nil); code != 404 {
		t.Fatalf("unknown action: got %d", code)
	}
}

func TestExtractRefusesZipSlip(t *testing.T) {
	a, host := newTestAgent(t)
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, n := range []string{"ok/inner.txt", "../../evil.txt"} {
		w, _ := zw.Create(n)
		w.Write([]byte("data"))
	}
	zw.Close()
	if err := os.WriteFile(filepath.Join(host, "data", "x.zip"), buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	code, _ := call(a, wire.RoleAdmin, "files.extract", map[string]any{"root": "t", "path": "x.zip", "to": "out"})
	if code == 200 {
		t.Fatal("archive with ../ entry extracted")
	}
	for _, p := range []string{filepath.Join(host, "evil.txt"), filepath.Join(host, "data", "evil.txt")} {
		if _, err := os.Stat(p); err == nil {
			t.Fatalf("zip slip wrote %s", p)
		}
	}
}

func TestSettingsSaveValidates(t *testing.T) {
	a, _ := newTestAgent(t)
	if code, _ := call(a, wire.RoleOperator, "settings.save", map[string]any{"serverName": "x"}); code != 403 {
		t.Fatalf("operator saved settings: %d", code)
	}
	if code, _ := call(a, wire.RoleAdmin, "settings.save", map[string]any{"roots": []Root{{ID: "p", Name: "P", Path: "/proc"}}}); code != 400 {
		t.Fatalf("/proc root saved: %d", code)
	}
	if code, _ := call(a, wire.RoleAdmin, "settings.save", map[string]any{"unknownKey": 1}); code != 400 {
		t.Fatalf("unknown key saved: %d", code)
	}
	if code, out := call(a, wire.RoleAdmin, "settings.save", map[string]any{"serverName": "Kantor"}); code != 200 {
		t.Fatalf("valid save: %d %v", code, out)
	}
	if a.cfg.get().ServerName != "Kantor" || len(a.cfg.get().Roots) != 2 {
		t.Fatal("partial save changed the wrong fields")
	}
}

func TestAuditChainDetectsTampering(t *testing.T) {
	dir := t.TempDir()
	au, err := openAudit(dir)
	if err != nil {
		t.Fatal(err)
	}
	au.Append("a", "x.one", "t", "", "ok", "")
	au.Append("a", "x.two", "t", "", "ok", "")
	au.Append("a", "x.three", "t", "", "ok", "")
	if n, err := au.Verify(); err != nil || n != 3 {
		t.Fatalf("fresh chain: %d %v", n, err)
	}
	p := filepath.Join(dir, "audit.jsonl")
	b, _ := os.ReadFile(p)
	os.WriteFile(p, []byte(strings.Replace(string(b), "x.two", "x.TWO", 1)), 0o600)
	if _, err := au.Verify(); err == nil {
		t.Fatal("edited entry not detected")
	}
	// Re-opening keeps the evidence aside and starts a new chain that says so.
	au2, err := openAudit(dir)
	if err != nil {
		t.Fatal(err)
	}
	if au2.broken == "" {
		t.Fatal("reset not reported")
	}
	if _, err := au2.Verify(); err != nil {
		t.Fatalf("new chain invalid: %v", err)
	}
	m, _ := filepath.Glob(p + ".broken-*")
	if len(m) != 1 {
		t.Fatal("broken log not kept")
	}
}

func TestParseTable(t *testing.T) {
	cols, rows, more, ok := parseTable("id,name\n1,\"a,b\"\n2,c\n", 1)
	if !ok || len(cols) != 2 || len(rows) != 1 || !more || rows[0][1] != "a,b" {
		t.Fatalf("got %v %v %v %v", cols, rows, more, ok)
	}
	if _, _, _, ok := parseTable("UPDATE 3\n", 10); !ok {
		t.Fatal("single tag line should parse")
	}
	if quoteIdent(`a"b`) != `"a""b"` {
		t.Fatal("quoteIdent")
	}
}

func TestMkdirOwned(t *testing.T) {
	base := t.TempDir()
	dir := filepath.Join(base, "a", "b", "c")
	if err := mkdirOwned(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	fi, _ := os.Stat(dir)
	if fi.Mode().Perm() != 0o700 {
		t.Fatalf("final mode %v", fi.Mode().Perm())
	}
	fi, _ = os.Stat(filepath.Join(base, "a"))
	if fi.Mode().Perm() != 0o755 {
		t.Fatalf("parent mode %v", fi.Mode().Perm())
	}
}
