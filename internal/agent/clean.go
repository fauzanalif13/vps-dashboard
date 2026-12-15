package agent

import (
	"context"
	"encoding/json"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"vpsdash/internal/wire"
)

// Cleaning: find what is taking space on the host and offer a small, closed
// set of safe deletions. The scan only reads sizes and paths; the prune runs
// fixed, whitelisted cleanups (never a path sent by the browser), so the panel
// can not be tricked into removing anything else.

const (
	cleanScanBudget   = 20 * time.Second
	cleanPerDirBudget = 2500 * time.Millisecond
	cleanMaxEntries   = 200000
	bigFileMin        = 20 << 20 // 20 MB
	bigFileLimit      = 20
)

type cleanItem struct {
	ID        string   `json:"id"`
	Label     string   `json:"label"`
	Category  string   `json:"category"` // docker | cache | files
	Paths     []string `json:"paths"`
	Size      int64    `json:"size"`
	Count     int      `json:"count"`
	Deletable bool     `json:"deletable"`
	Dangerous bool     `json:"dangerous"` // needs the user to type the name
	Desc      string   `json:"desc"`
	Truncated bool     `json:"truncated,omitempty"`
}

type bigFile struct {
	Path string `json:"path"`
	Size int64  `json:"size"`
}

// keepFn selects which files count or get removed.
type keepFn func(name string, info fs.FileInfo) bool

func regular(_ string, info fs.FileInfo) bool { return info.Mode().IsRegular() }

func olderThan(cutoff time.Time) keepFn {
	return func(_ string, info fs.FileInfo) bool {
		return info.Mode().IsRegular() && info.ModTime().Before(cutoff)
	}
}

var rotatedLogRe = regexp.MustCompile(`(\.\d+(\.gz)?|\.gz)$`)

func rotatedOlderThan(cutoff time.Time) keepFn {
	return func(name string, info fs.FileInfo) bool {
		return info.Mode().IsRegular() && rotatedLogRe.MatchString(name) && info.ModTime().Before(cutoff)
	}
}

// walkSum sums matching regular-file sizes under p, skipping symlinks, and
// stops at a deadline or an entry cap so a huge tree can never stall the
// request.
func walkSum(p string, deadline time.Time, maxEntries int, keep keepFn) (size int64, count int, truncated bool) {
	filepath.WalkDir(p, func(_ string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if time.Now().After(deadline) {
			truncated = true
			return filepath.SkipAll
		}
		if d.Type()&fs.ModeSymlink != 0 || d.IsDir() {
			return nil
		}
		info, err := d.Info()
		if err != nil || !keep(d.Name(), info) {
			return nil
		}
		size += info.Size()
		count++
		if count >= maxEntries {
			truncated = true
			return filepath.SkipAll
		}
		return nil
	})
	return
}

// homeDirs returns the host-absolute home directories worth scanning.
func (a *Agent) homeDirs() []string {
	var out []string
	seen := map[string]bool{}
	for _, r := range a.cfg.get().Roots {
		if r.ID == "home" && r.Path != "" && !seen[r.Path] {
			seen[r.Path] = true
			out = append(out, r.Path)
		}
	}
	if len(out) > 0 {
		return out
	}
	entries, err := os.ReadDir(a.host("/home"))
	if err != nil {
		return nil
	}
	for _, e := range entries {
		if e.IsDir() {
			out = append(out, "/home/"+e.Name())
		}
	}
	return out
}

// uploadsSubdir is the terminal upload folder relative to each home
// directory (VD_UPLOADS_DIR, default "vpsdash-uploads").
func uploadsSubdir() string {
	if d := strings.Trim(os.Getenv("VD_UPLOADS_DIR"), "/"); d != "" {
		return d
	}
	return "vpsdash-uploads"
}

func (a *Agent) homePaths(suffix string) []string {
	var out []string
	for _, h := range a.homeDirs() {
		out = append(out, h+"/"+suffix)
	}
	return out
}

func (a *Agent) sumPaths(paths []string, keep keepFn) (size int64, count int, truncated bool) {
	for _, p := range paths {
		s, c, t := walkSum(a.host(p), time.Now().Add(cleanPerDirBudget), cleanMaxEntries, keep)
		size += s
		count += c
		truncated = truncated || t
	}
	return
}

func (a *Agent) item(id, label, category string, paths []string, deletable, dangerous bool, desc string) cleanItem {
	sz, n, tr := a.sumPaths(paths, regular)
	return cleanItem{ID: id, Label: label, Category: category, Paths: paths,
		Size: sz, Count: n, Deletable: deletable, Dangerous: dangerous, Desc: desc, Truncated: tr}
}

// ageItem measures only what an age-limited prune would actually remove.
func (a *Agent) ageItem(id, label, category string, paths []string, age time.Duration, desc string) cleanItem {
	sz, n, tr := a.sumPaths(paths, olderThan(time.Now().Add(-age)))
	return cleanItem{ID: id, Label: label, Category: category, Paths: paths,
		Size: sz, Count: n, Deletable: true, Desc: desc, Truncated: tr}
}

func (a *Agent) rotatedItem(id, label, dir string, age time.Duration, desc string) cleanItem {
	sz, n, tr := a.sumPaths([]string{dir}, rotatedOlderThan(time.Now().Add(-age)))
	return cleanItem{ID: id, Label: label, Category: "files", Paths: []string{dir},
		Size: sz, Count: n, Deletable: true, Desc: desc, Truncated: tr}
}

// dockerUsageItems reads `docker system df` sizes in one engine call.
type dockerDF struct {
	Images []struct {
		ID       string   `json:"Id"`
		RepoTags []string `json:"RepoTags"`
		Size     int64    `json:"Size"`
	} `json:"Images"`
	Containers []struct {
		ID     string `json:"Id"`
		State  string `json:"State"`
		SizeRw int64  `json:"SizeRw"`
	} `json:"Containers"`
	Volumes []struct {
		Name      string `json:"Name"`
		UsageData struct {
			Size     int64 `json:"Size"`
			RefCount int64 `json:"RefCount"`
		} `json:"UsageData"`
	} `json:"Volumes"`
	BuildCache []struct {
		ID    string `json:"ID"`
		Size  int64  `json:"Size"`
		InUse bool   `json:"InUse"`
	} `json:"BuildCache"`
}

func isDangling(tags []string) bool {
	if len(tags) == 0 {
		return true
	}
	return len(tags) == 1 && (tags[0] == "<none>:<none>" || tags[0] == "")
}

func (a *Agent) dockerUsageItems(ctx context.Context) ([]cleanItem, error) {
	var df dockerDF
	if err := a.docker.get(ctx, "/system/df", nil, &df); err != nil {
		return nil, err
	}
	var imgSize, imgCount int64
	for _, im := range df.Images {
		if isDangling(im.RepoTags) {
			imgSize += im.Size
			imgCount++
		}
	}
	var buildSize, buildCount int64
	for _, b := range df.BuildCache {
		if !b.InUse {
			buildSize += b.Size
			buildCount++
		}
	}
	var ctrSize, ctrCount int64
	for _, c := range df.Containers {
		if c.State != "running" && c.State != "paused" {
			ctrSize += c.SizeRw
			ctrCount++
		}
	}
	var volSize, volCount int64
	for _, v := range df.Volumes {
		if v.UsageData.RefCount == 0 && v.UsageData.Size > 0 {
			volSize += v.UsageData.Size
			volCount++
		}
	}
	return []cleanItem{
		{ID: "docker-images", Label: "Image Docker menggantung", Category: "docker", Size: imgSize, Count: int(imgCount),
			Deletable: true, Desc: "Image tanpa tag (dangling) yang tidak dipakai container mana pun. Image bisa ditarik/dibangun lagi bila perlu."},
		{ID: "docker-build", Label: "Cache build Docker", Category: "docker", Size: buildSize, Count: int(buildCount),
			Deletable: true, Desc: "Cache BuildKit. Build berikutnya jadi lebih lambat, tetapi hasilnya sama."},
		{ID: "docker-containers", Label: "Container yang berhenti", Category: "docker", Size: ctrSize, Count: int(ctrCount),
			Deletable: true, Desc: "Container berstatus exited/created beserta lapisan tulisnya. Data di volume tetap aman."},
		{ID: "docker-volumes", Label: "Volume Docker tak terpakai", Category: "docker", Size: volSize, Count: int(volCount),
			Deletable: true, Dangerous: true, Desc: "Volume yang tidak dipakai container mana pun. Bisa berisi data penting: periksa dulu."},
	}, nil
}

func (a *Agent) cleanScan(ctx context.Context) (map[string]any, error) {
	start := time.Now()
	deadline := start.Add(cleanScanBudget)
	homes := a.homeDirs()

	items := []cleanItem{}

	// Docker (all in one engine call, no directory walking).
	dockerErr := ""
	if di, err := a.dockerUsageItems(ctx); err != nil {
		dockerErr = err.Error()
	} else {
		items = append(items, di...)
	}

	// Package caches.
	items = append(items,
		a.item("apt-cache", "Cache paket APT", "cache", []string{"/var/cache/apt/archives"}, true, false,
			"Berkas .deb yang sudah terpasang. Aman dihapus; apt mengunduh lagi bila perlu."),
		a.item("apt-lists", "Daftar paket APT", "cache", []string{"/var/lib/apt/lists"}, true, false,
			"Indeks paket. Dihapus pun aman; `apt update` membuatnya lagi."),
	)

	// User caches and trash (per home directory).
	var cachePaths, npmPaths, trashPaths, uploadPaths []string
	for _, h := range homes {
		cachePaths = append(cachePaths, h+"/.cache")
		npmPaths = append(npmPaths, h+"/.npm/_cacache")
		trashPaths = append(trashPaths, h+"/.local/share/Trash/files", h+"/.local/share/Trash/info")
		uploadPaths = append(uploadPaths, h+"/"+uploadsSubdir())
	}
	items = append(items,
		a.item("user-cache", "Cache aplikasi (per pengguna)", "cache", cachePaths, true, true,
			"~/.cache: thumbnail, cache pip/go/npm, dan sejenisnya. Muncul lagi saat aplikasi dipakai."),
		a.item("npm-cache", "Cache npm", "cache", npmPaths, true, false,
			"Cache unduhan paket npm. Aman dihapus; npm mengunduh ulang bila perlu."),
		a.item("trash", "Tong sampah", "files", trashPaths, true, false,
			"Berkas di Trash yang belum dikosongkan."),
	)

	// Age-limited cleanups: the size below is exactly what the prune removes.
	items = append(items,
		a.ageItem("tmp", "Berkas sementara /tmp & /var/tmp", "files", []string{"/tmp", "/var/tmp"}, 7*24*time.Hour,
			"Hanya berkas biasa yang lebih tua dari 7 hari yang dihapus."),
		a.ageItem("uploads", "Unggahan lama (vpsdash)", "files", uploadPaths, 30*24*time.Hour,
			"Gambar yang diunggah lewat Terminal, lebih tua dari 30 hari."),
		a.rotatedItem("logs", "Log lama di /var/log", "/var/log", 14*24*time.Hour,
			"Hanya log terotasi (*.gz, *.1 …) yang lebih tua dari 14 hari. Log aktif tidak disentuh."),
	)

	sort.SliceStable(items, func(i, j int) bool { return items[i].Size > items[j].Size })

	largest, bigTrunc := a.bigFiles(homes, deadline)

	disks := a.disks()
	var totalSize, totalFree uint64
	for _, d := range disks {
		totalSize += d.Total
		totalFree += d.Free
	}
	return map[string]any{
		"disks":            disks,
		"totalSize":        totalSize,
		"totalFree":        totalFree,
		"items":            items,
		"largest":          largest,
		"largestTruncated": bigTrunc,
		"dockerError":      dockerErr,
		"scannedAt":        time.Now().Unix(),
	}, nil
}

// bigFiles returns the largest regular files under the home directories.
func (a *Agent) bigFiles(homes []string, deadline time.Time) ([]bigFile, bool) {
	if len(homes) == 0 {
		return []bigFile{}, false
	}
	// Give the largest-file pass the rest of the scan budget, capped.
	dl := time.Now().Add(4 * time.Second)
	if dl.After(deadline) {
		dl = deadline
	}
	var found []bigFile
	truncated := false
	entries := 0
	for _, h := range homes {
		filepath.WalkDir(a.host(h), func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				return nil
			}
			if time.Now().After(dl) {
				truncated = true
				return filepath.SkipAll
			}
			if d.Type()&fs.ModeSymlink != 0 || d.IsDir() {
				return nil
			}
			info, err := d.Info()
			if err != nil || !info.Mode().IsRegular() {
				return nil
			}
			entries++
			if entries > cleanMaxEntries {
				truncated = true
				return filepath.SkipAll
			}
			if info.Size() < bigFileMin {
				return nil
			}
			found = append(found, bigFile{Path: strings.TrimPrefix(p, a.opt.HostPrefix), Size: info.Size()})
			if len(found) > 5000 {
				sort.Slice(found, func(i, j int) bool { return found[i].Size > found[j].Size })
				found = found[:bigFileLimit*4]
			}
			return nil
		})
	}
	sort.Slice(found, func(i, j int) bool { return found[i].Size > found[j].Size })
	if len(found) > bigFileLimit {
		found = found[:bigFileLimit]
	}
	if found == nil {
		found = []bigFile{}
	}
	return found, truncated
}

// ---------- prune ----------

type cleanReq struct {
	Target string `json:"target"`
}

// pathBytes measures a path for reporting reclaimed space, without following
// symlinks.
func pathBytes(p string) int64 {
	fi, err := os.Lstat(p)
	if err != nil || fi.Mode()&os.ModeSymlink != 0 {
		return 0
	}
	if !fi.IsDir() {
		return fi.Size()
	}
	var n int64
	filepath.WalkDir(p, func(_ string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.Type()&fs.ModeSymlink != 0 || d.IsDir() {
			return nil
		}
		if info, err := d.Info(); err == nil && info.Mode().IsRegular() {
			n += info.Size()
		}
		return nil
	})
	return n
}

// removeChildren deletes everything inside dir (not dir itself), never
// following symlinks.
func removeChildren(dir string) int64 {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return 0
	}
	var n int64
	for _, e := range entries {
		p := filepath.Join(dir, e.Name())
		n += pathBytes(p)
		_ = os.RemoveAll(p)
	}
	return n
}

// removeMatching deletes files that keep() accepts, returning the bytes freed.
func removeMatching(dir string, keep keepFn) int64 {
	var n int64
	filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || d.Type()&fs.ModeSymlink != 0 {
			return nil
		}
		info, err := d.Info()
		if err != nil || !keep(d.Name(), info) {
			return nil
		}
		n += info.Size()
		_ = os.Remove(p)
		return nil
	})
	return n
}

func (a *Agent) cleanPrune(c *Call, p json.RawMessage) (any, error) {
	var q cleanReq
	if err := decode(p, &q); err != nil {
		return nil, err
	}
	// Docker prunes are the same engine calls the Docker page uses.
	if strings.HasPrefix(q.Target, "docker-") {
		var path string
		filters := ""
		switch q.Target {
		case "docker-images":
			path, filters = "/images/prune", `{"dangling":["true"]}`
		case "docker-build":
			path = "/build/prune"
		case "docker-containers":
			path = "/containers/prune"
		case "docker-volumes":
			path = "/volumes/prune"
		default:
			return nil, bad("target tidak dikenal")
		}
		v := url.Values{}
		if filters != "" {
			v.Set("filters", filters)
		}
		var r struct {
			SpaceReclaimed int64 `json:"SpaceReclaimed"`
		}
		if err := a.docker.post(c.Ctx, path, v, nil, &r); err != nil {
			return nil, err
		}
		return map[string]any{"reclaimed": r.SpaceReclaimed}, nil
	}

	var reclaimed int64
	switch q.Target {
	case "apt-cache":
		reclaimed = removeChildren(a.host("/var/cache/apt/archives"))
	case "apt-lists":
		reclaimed = removeChildren(a.host("/var/lib/apt/lists"))
	case "npm-cache":
		for _, d := range a.homePaths(".npm/_cacache") {
			reclaimed += removeChildren(a.host(d))
		}
	case "user-cache":
		for _, d := range a.homePaths(".cache") {
			reclaimed += removeChildren(a.host(d))
		}
	case "trash":
		for _, d := range append(a.homePaths(".local/share/Trash/files"), a.homePaths(".local/share/Trash/info")...) {
			reclaimed += removeChildren(a.host(d))
		}
	case "tmp":
		reclaimed += removeMatching(a.host("/tmp"), olderThan(time.Now().Add(-7*24*time.Hour)))
		reclaimed += removeMatching(a.host("/var/tmp"), olderThan(time.Now().Add(-7*24*time.Hour)))
	case "uploads":
		for _, d := range a.homePaths(uploadsSubdir()) {
			reclaimed += removeMatching(a.host(d), olderThan(time.Now().Add(-30*24*time.Hour)))
		}
	case "logs":
		reclaimed += removeMatching(a.host("/var/log"), rotatedOlderThan(time.Now().Add(-14*24*time.Hour)))
	default:
		return nil, bad("target tidak dikenal")
	}
	return map[string]any{"reclaimed": reclaimed}, nil
}

func (a *Agent) registerClean() {
	a.register(
		&Action{Name: "clean.scan", Min: wire.RoleOperator, Timeout: 40 * time.Second,
			Run: func(c *Call, p json.RawMessage) (any, error) { return a.cleanScan(c.Ctx) }},
		&Action{Name: "clean.prune", Min: wire.RoleAdmin, Audit: auditChange, Timeout: 5 * time.Minute,
			Target: func(p json.RawMessage) string { return field(p, "target") },
			Run:    a.cleanPrune},
	)
}
