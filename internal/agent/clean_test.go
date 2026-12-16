package agent

import (
	"context"
	"encoding/json"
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

func TestEntryCollectorKeepsLargest(t *testing.T) {
	ec := &entryCollector{}
	for i := 1; i <= cleanEntryLimit+20; i++ {
		ec.add("f", int64(i))
	}
	got := ec.list()
	if len(got) != cleanEntryLimit {
		t.Fatalf("len = %d, want %d", len(got), cleanEntryLimit)
	}
	for i := 1; i < len(got); i++ {
		if got[i-1].Size < got[i].Size {
			t.Fatalf("entries not sorted descending at %d", i)
		}
	}
	if got[0].Size != cleanEntryLimit+20 || got[len(got)-1].Size != 21 {
		t.Fatalf("range = %d..%d, want %d..21", got[len(got)-1].Size, got[0].Size, cleanEntryLimit+20)
	}
}

func TestBuildDockerItemsMatchesPrune(t *testing.T) {
	const raw = `{
		"Images": [
			{"Id":"sha256:aaaa1111bbbb2222","RepoTags":null,"Size":1000,"SharedSize":600},
			{"Id":"sha256:cccc3333dddd4444","RepoTags":["app:latest"],"Size":5000,"SharedSize":0}
		],
		"Containers": [
			{"Id":"c1","Names":["/old"],"State":"exited","SizeRw":300},
			{"Id":"c2","Names":["/live"],"State":"running","SizeRw":900}
		],
		"Volumes": [
			{"Name":"unused","Options":null,"UsageData":{"Size":400,"RefCount":0}},
			{"Name":"withopts","Options":{"o":"bind"},"UsageData":{"Size":500,"RefCount":0}},
			{"Name":"used","Options":null,"UsageData":{"Size":600,"RefCount":1}}
		],
		"BuildCache": [
			{"ID":"b1","Size":70,"InUse":false,"Shared":false,"Type":"regular","Description":"RUN build"},
			{"ID":"b2","Size":800,"InUse":false,"Shared":true,"Type":"regular","Description":"shared layer"},
			{"ID":"b3","Size":90,"InUse":true,"Shared":false,"Type":"regular","Description":"active"}
		]
	}`
	var df dockerDF
	if err := json.Unmarshal([]byte(raw), &df); err != nil {
		t.Fatal(err)
	}
	items := buildDockerItems(df)
	byID := map[string]cleanItem{}
	for _, it := range items {
		byID[it.ID] = it
	}
	if it := byID["docker-images"]; it.Size != 400 || it.Count != 1 || len(it.Entries) != 1 {
		t.Fatalf("docker-images = %+v", it)
	}
	if it := byID["docker-build"]; it.Size != 70 || it.Count != 1 || it.Entries[0].Name != "RUN build" {
		t.Fatalf("docker-build = %+v", it)
	}
	if it := byID["docker-containers"]; it.Size != 300 || it.Count != 1 || it.Entries[0].Name != "old" || it.Entries[0].Meta != "exited" {
		t.Fatalf("docker-containers = %+v", it)
	}
	if it := byID["docker-volumes"]; it.Size != 400 || it.Count != 1 || it.Entries[0].Name != "unused" {
		t.Fatalf("docker-volumes = %+v", it)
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
