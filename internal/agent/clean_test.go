package agent

import (
	"context"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func writeFile(t *testing.T, p string, size int) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, make([]byte, size), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestWalkUsage(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "a"), 100)
	writeFile(t, filepath.Join(dir, "sub", "b"), 250)
	if err := os.Symlink(filepath.Join(dir, "a"), filepath.Join(dir, "link")); err != nil {
		t.Fatal(err)
	}
	size, count, truncated := walkSum(dir, time.Now().Add(time.Second), 1000, regular)
	if size != 350 || count != 2 || truncated {
		t.Fatalf("walkUsage = %d %d %v, want 350 2 false", size, count, truncated)
	}
}

func TestWalkUsageTruncates(t *testing.T) {
	dir := t.TempDir()
	for i := 0; i < 10; i++ {
		writeFile(t, filepath.Join(dir, string(rune('a'+i))), 10)
	}
	_, count, truncated := walkSum(dir, time.Now().Add(time.Second), 4, regular)
	if count != 4 || !truncated {
		t.Fatalf("count=%d truncated=%v, want 4 true", count, truncated)
	}
}

func TestRemoveChildren(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "keep.txt"), 10)
	writeFile(t, filepath.Join(dir, "sub", "x"), 40)
	outside := t.TempDir()
	writeFile(t, filepath.Join(outside, "precious"), 999)
	if err := os.Symlink(filepath.Join(outside, "precious"), filepath.Join(dir, "escape")); err != nil {
		t.Fatal(err)
	}

	reclaimed := removeChildren(dir)
	if reclaimed != 50 {
		t.Fatalf("reclaimed = %d, want 50", reclaimed)
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 0 {
		t.Fatalf("dir not emptied: %d entries", len(entries))
	}
	// The symlink target outside the tree must survive.
	if _, err := os.Stat(filepath.Join(outside, "precious")); err != nil {
		t.Fatalf("symlink target was deleted: %v", err)
	}
}

func TestRemoveOlder(t *testing.T) {
	dir := t.TempDir()
	old := filepath.Join(dir, "old")
	fresh := filepath.Join(dir, "fresh")
	writeFile(t, old, 30)
	writeFile(t, fresh, 20)
	past := time.Now().Add(-48 * time.Hour)
	if err := os.Chtimes(old, past, past); err != nil {
		t.Fatal(err)
	}
	reclaimed := removeMatching(dir, olderThan(time.Now().Add(-24*time.Hour)))
	if reclaimed != 30 {
		t.Fatalf("reclaimed = %d, want 30", reclaimed)
	}
	if _, err := os.Stat(old); !os.IsNotExist(err) {
		t.Fatal("old file should be gone")
	}
	if _, err := os.Stat(fresh); err != nil {
		t.Fatal("fresh file should remain")
	}
}

func TestRemoveRotatedLogs(t *testing.T) {
	dir := t.TempDir()
	files := map[string]int{"app.log": 100, "app.log.1": 40, "app.log.2.gz": 60, "notes.txt": 50}
	past := time.Now().Add(-30 * 24 * time.Hour)
	for name, size := range files {
		p := filepath.Join(dir, name)
		writeFile(t, p, size)
		if err := os.Chtimes(p, past, past); err != nil {
			t.Fatal(err)
		}
	}
	reclaimed := removeMatching(dir, rotatedOlderThan(time.Now().Add(-14*24*time.Hour)))
	if reclaimed != 100 { // app.log.1 (40) + app.log.2.gz (60)
		t.Fatalf("reclaimed = %d, want 100", reclaimed)
	}
	for _, name := range []string{"app.log", "notes.txt"} {
		if _, err := os.Stat(filepath.Join(dir, name)); err != nil {
			t.Fatalf("%s should remain: %v", name, err)
		}
	}
}

func TestBigFiles(t *testing.T) {
	home := t.TempDir()
	// A sparse 21 MB file is enough; its size is what matters, not the bytes.
	big := filepath.Join(home, "disk.iso")
	f, err := os.Create(big)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Truncate(21 << 20); err != nil {
		t.Fatal(err)
	}
	f.Close()
	writeFile(t, filepath.Join(home, "small.txt"), 100)

	a := &Agent{opt: Options{}}
	got, trunc := a.bigFiles([]string{home}, time.Now().Add(time.Second))
	if trunc {
		t.Fatal("unexpected truncation")
	}
	if len(got) != 1 || got[0].Size != 21<<20 || filepath.Base(got[0].Path) != "disk.iso" {
		t.Fatalf("bigFiles = %+v", got)
	}
}

// TestCleanScanIntegration exercises the real scan against the host. It is
// skipped by default; run it with the host mounted:
//
//	docker run --rm -v "$PWD":/src -w /src -v /:/host:ro \
//	  -v /var/run/docker.sock:/var/run/docker.sock \
//	  -e VD_TEST_HOST_SCAN=1 golang:1.25-alpine \
//	  sh -c 'go test ./internal/agent/ -run TestCleanScanIntegration -v'
func TestCleanScanIntegration(t *testing.T) {
	if os.Getenv("VD_TEST_HOST_SCAN") == "" {
		t.Skip("set VD_TEST_HOST_SCAN=1 with the host mounted at /host")
	}
	prefix := os.Getenv("VD_HOST_PREFIX")
	if prefix == "" {
		prefix = "/host"
	}
	cfg, err := loadConfig(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	a := &Agent{opt: Options{HostPrefix: prefix}, cfg: cfg,
		docker: newDocker("/var/run/docker.sock"), log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	res, err := a.cleanScan(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	items, _ := res["items"].([]cleanItem)
	if len(items) == 0 {
		t.Fatal("no items returned")
	}
	largest, _ := res["largest"].([]bigFile)
	t.Logf("items=%d totalFree=%v largest=%d dockerErr=%q", len(items), res["totalFree"], len(largest), res["dockerError"])
	for _, it := range items {
		t.Logf("  %-18s %-8s size=%-12d count=%d", it.ID, it.Category, it.Size, it.Count)
	}
}
