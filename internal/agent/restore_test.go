package agent

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strings"
	"testing"
	"time"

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
	a.backups.mu.Lock()
	a.backups.state["t"] = &jobState{Running: true}
	a.backups.mu.Unlock()
	upd := &progressUpdater{b: a.backups, id: "t"}
	var buf bytes.Buffer
	if err := a.writeFullArchive(context.Background(), root, m, &buf, upd, newPauseGate(), a.backups.sigKey); err != nil {
		t.Fatal(err)
	}
	if snap := a.backups.snapshot()["t"]; snap.Progress == nil || snap.Progress.Current != "Test" || snap.Progress.Total != int64(len("hello")) || snap.Progress.Done != int64(len("hello")) {
		t.Fatalf("progress = %+v", snap.Progress)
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

func signedTarGz(t *testing.T, key []byte, files map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	sw, err := newSigWriter(gz, key)
	if err != nil {
		t.Fatal(err)
	}
	tw := tar.NewWriter(sw)
	for name, content := range files {
		if err := tw.WriteHeader(&tar.Header{Name: name, Mode: 0o644, Size: int64(len(content))}); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write([]byte(content)); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := sw.finish(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestFolderRestoreAndTraversal(t *testing.T) {
	a, host := newBackupTestAgent(t)
	// A folder backup made by the existing files job (signed, no manifest).
	buf := signedTarGz(t, a.backups.sigKey, map[string]string{"sub/one.txt": "one"})
	root, dir, err := a.backups.openDir()
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	name := "files__20260101-000000.tar.gz"
	if err := os.WriteFile(filepath.Join(dir, name), buf, 0o600); err != nil {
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
	bad := signedTarGz(t, a.backups.sigKey, map[string]string{"../evil.txt": "bad"})
	badName := "bad__20260101-000000.tar.gz"
	if err := os.WriteFile(filepath.Join(dir, badName), bad, 0o600); err != nil {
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

func TestManualFilesBackupIsEphemeralAndDownloaded(t *testing.T) {
	a, host := newBackupTestAgent(t)
	if err := os.WriteFile(filepath.Join(host, "data", "manual.txt"), []byte("manual-data"), 0o644); err != nil {
		t.Fatal(err)
	}
	code, out := call(a, wire.RoleOperator, "backups.quick", map[string]any{"kind": "files", "root": "t", "path": ""})
	if code != 200 {
		t.Fatalf("quick backup: %d %v", code, out)
	}
	data, _ := out["data"].(map[string]any)
	id, _ := data["id"].(string)
	if id == "" {
		t.Fatalf("missing id: %v", out)
	}
	var st map[string]any
	for i := 0; i < 100; i++ {
		_, list := call(a, wire.RoleOperator, "backups.list", map[string]any{})
		d, _ := list["data"].(map[string]any)
		states, _ := d["state"].(map[string]any)
		s, _ := states[id].(map[string]any)
		if s != nil && s["running"] == false {
			st = s
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if st == nil {
		t.Fatal("backup did not finish")
	}
	if st["lastOk"] != true || st["downloadReady"] != true {
		t.Fatalf("manual backup state: %v", st)
	}
	if p, _ := st["progress"].(map[string]any); p == nil || p["percent"].(float64) != 100 {
		t.Fatalf("progress: %v", st["progress"])
	}
	// Hidden temporary file exists; the normal backup listing does not show it.
	root, dir, err := a.backups.openDir()
	if err != nil {
		t.Fatal(err)
	}
	root.Close()
	ents, _ := os.ReadDir(dir)
	foundHidden := false
	for _, e := range ents {
		if strings.HasPrefix(e.Name(), ".vpsdash-dl-") {
			foundHidden = true
		} else if strings.Contains(e.Name(), id) {
			t.Fatalf("manual backup saved visibly: %s", e.Name())
		}
	}
	if !foundHidden {
		t.Fatal("hidden temporary backup not found")
	}
	params, _ := json.Marshal(map[string]any{"id": id})
	req := httptest.NewRequest(http.MethodGet, "/v1/backups.fetch?p="+url.QueryEscape(string(params)), nil)
	req.Header.Set(wire.HActor, "tester")
	req.Header.Set(wire.HRole, "operator")
	w := httptest.NewRecorder()
	a.ServeHTTP(w, req)
	if w.Code != 200 {
		t.Fatalf("fetch: %d %s", w.Code, w.Body.String())
	}
	if !strings.Contains(w.Header().Get("Content-Disposition"), "attachment") {
		t.Fatalf("missing attachment header: %v", w.Header())
	}
	gz, err := gzip.NewReader(bytes.NewReader(w.Body.Bytes()))
	if err != nil {
		t.Fatalf("download not gzip: %v", err)
	}
	tr := tar.NewReader(gz)
	found := false
	for {
		h, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		if h.Name == "manual.txt" {
			b, _ := io.ReadAll(tr)
			if string(b) != "manual-data" {
				t.Fatalf("download content: %q", b)
			}
			found = true
		}
	}
	gz.Close()
	if !found {
		t.Fatal("downloaded archive missing file")
	}
	// After a complete fetch the temporary file is deleted and the flag cleared.
	ents, _ = os.ReadDir(dir)
	for _, e := range ents {
		if strings.HasPrefix(e.Name(), ".vpsdash-dl-") {
			t.Fatalf("temporary file kept after download: %s", e.Name())
		}
	}
	_, list := call(a, wire.RoleOperator, "backups.list", map[string]any{})
	d, _ := list["data"].(map[string]any)
	states, _ := d["state"].(map[string]any)
	s, _ := states[id].(map[string]any)
	if s == nil || s["downloadReady"] == true {
		t.Fatalf("downloadReady not cleared: %v", s)
	}
}

func TestPauseGateBlocksWrites(t *testing.T) {
	g := newPauseGate()
	var buf bytes.Buffer
	pw := &pauseWriter{w: &buf, g: g, ctx: context.Background()}
	g.pause()
	done := make(chan error, 1)
	go func() {
		_, err := pw.Write([]byte("blocked"))
		done <- err
	}()
	select {
	case <-done:
		t.Fatal("write was not paused")
	case <-time.After(50 * time.Millisecond):
	}
	g.resume()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if buf.String() != "blocked" {
		t.Fatalf("buffer = %q", buf.String())
	}
	// A context cancellation unblocks a paused writer.
	g.pause()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	pw2 := &pauseWriter{w: &buf, g: g, ctx: ctx}
	if _, err := pw2.Write([]byte("x")); err == nil {
		t.Fatal("cancelled pause write succeeded")
	}
	g.resume()
}

func uploadReq(a *Agent, role wire.Role, name string, data []byte) (int, map[string]any) {
	params, _ := json.Marshal(map[string]any{"name": name})
	req := httptest.NewRequest(http.MethodPost, "/v1/backups.upload?p="+url.QueryEscape(string(params)), bytes.NewReader(data))
	req.Header.Set(wire.HActor, "tester")
	req.Header.Set(wire.HRole, role.String())
	w := httptest.NewRecorder()
	a.ServeHTTP(w, req)
	var out map[string]any
	_ = json.Unmarshal(w.Body.Bytes(), &out)
	return w.Code, out
}

func TestUploadRestoreHandshake(t *testing.T) {
	a, host := newBackupTestAgent(t)
	good := signedTarGz(t, a.backups.sigKey, map[string]string{"up/hello.txt": "from-upload"})
	// Unsigned archive (arbitrary file) must be rejected.
	var rawTar bytes.Buffer
	gz := gzip.NewWriter(&rawTar)
	tw := tar.NewWriter(gz)
	tw.WriteHeader(&tar.Header{Name: "x.txt", Mode: 0o644, Size: 1})
	tw.Write([]byte("x"))
	tw.Close()
	gz.Close()
	if code, out := uploadReq(a, wire.RoleAdmin, "evil.tar.gz", rawTar.Bytes()); code != 400 {
		t.Fatalf("unsigned upload accepted: %d %v", code, out)
	}
	// Tampered signed archive must be rejected.
	tampered := append([]byte(nil), good...)
	tampered[len(tampered)/2] ^= 0xff
	if code, out := uploadReq(a, wire.RoleAdmin, "tampered.tar.gz", tampered); code != 400 {
		t.Fatalf("tampered upload accepted: %d %v", code, out)
	}
	// Valid signed backup from this dashboard is accepted and can be restored.
	code, out := uploadReq(a, wire.RoleAdmin, "my backup.tar.gz", good)
	if code != 200 {
		t.Fatalf("valid upload refused: %d %v", code, out)
	}
	data, _ := out["data"].(map[string]any)
	id, _ := data["id"].(string)
	if id == "" || data["kind"] != "files" {
		t.Fatalf("upload response: %v", out)
	}
	_, ups := call(a, wire.RoleAdmin, "backups.uploads", nil)
	ud, _ := ups["data"].(map[string]any)
	list, _ := ud["uploads"].([]any)
	if len(list) != 1 {
		t.Fatalf("uploads list: %v", ups)
	}
	if code, out := call(a, wire.RoleAdmin, "backups.inspect", map[string]any{"upload": id}); code != 200 || out["data"].(map[string]any)["kind"] != "files" {
		t.Fatalf("inspect upload: %d %v", code, out)
	}
	code, out = call(a, wire.RoleAdmin, "backups.restore", map[string]any{"upload": id, "kind": "files", "root": "t", "path": "fromup"})
	if code != 200 {
		t.Fatalf("restore upload: %d %v", code, out)
	}
	for i := 0; i < 200; i++ {
		rst := a.backups.restoreSnapshot()
		if !rst.Running && rst.LastEnd > 0 {
			if !rst.LastOK {
				t.Fatalf("restore failed: %s", rst.LastError)
			}
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	b, err := os.ReadFile(filepath.Join(host, "data", "fromup", "up", "hello.txt"))
	if err != nil || string(b) != "from-upload" {
		t.Fatalf("restored upload file: %q %v", b, err)
	}
	// Successful restore removes the uploaded temporary file.
	_, ups = call(a, wire.RoleAdmin, "backups.uploads", nil)
	ud, _ = ups["data"].(map[string]any)
	list, _ = ud["uploads"].([]any)
	if len(list) != 0 {
		t.Fatalf("upload kept after restore: %v", ups)
	}
}
