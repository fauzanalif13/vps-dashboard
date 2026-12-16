package agent

import (
	"context"
	"fmt"
	"math"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Time ranges the report can cover.
var monRanges = map[string]time.Duration{
	"1h": time.Hour, "6h": 6 * time.Hour, "1d": 24 * time.Hour, "7d": 7 * 24 * time.Hour, "30d": 30 * 24 * time.Hour,
}

// Stat summarises one metric over the range.
type Stat struct {
	Avg   float64 `json:"avg"`
	P95   float64 `json:"p95"`
	Max   float64 `json:"max"`
	Min   float64 `json:"min"`
	MaxAt int64   `json:"maxAt"`
}

type Point struct {
	T      int64   `json:"t"`
	CPU    float64 `json:"cpu"`
	Mem    float64 `json:"mem"`
	Load   float64 `json:"load"`
	Iowait float64 `json:"iowait"`
	Rx     float64 `json:"rx"`
	Tx     float64 `json:"tx"`
	DiskR  float64 `json:"diskR"`
	DiskW  float64 `json:"diskW"`
}

type CtrAgg struct {
	Name     string  `json:"name"`
	CPUAvg   float64 `json:"cpuAvg"`
	CPUMax   float64 `json:"cpuMax"`
	MemAvg   uint64  `json:"memAvg"`
	MemMax   uint64  `json:"memMax"`
	MemLimit uint64  `json:"memLimit,omitempty"`
	MemShare float64 `json:"memShare"` // average memory as % of host RAM
	CPUShare float64 `json:"cpuShare"` // average CPU as % of the whole host (all cores)
	Presence float64 `json:"presence"` // % of the range the container was seen running
	Running  bool    `json:"running"`
	State    string  `json:"state,omitempty"`
}

type DiskAgg struct {
	Mount      string  `json:"mount"`
	Total      uint64  `json:"total"`
	Used       uint64  `json:"used"`
	Free       uint64  `json:"free"`
	UsedPct    float64 `json:"usedPct"`
	StartUsed  uint64  `json:"startUsed"`
	Delta      int64   `json:"delta"`
	PerDay     float64 `json:"perDay"`
	DaysToFull float64 `json:"daysToFull"` // 0 = not growing / unknown
	PeakPct    float64 `json:"peakPct"`
}

type ProcRow struct {
	PID       int    `json:"pid"`
	Name      string `json:"name"`
	User      string `json:"user"`
	RSS       uint64 `json:"rss"`
	Container string `json:"container,omitempty"`
}

type NameSize struct {
	Name   string   `json:"name"`
	Size   int64    `json:"size"`
	Unused bool     `json:"unused,omitempty"`
	Users  []string `json:"users,omitempty"`
}

type DirRow struct {
	Path      string `json:"path"`
	Size      int64  `json:"size"`
	Truncated bool   `json:"truncated,omitempty"`
}

type DockerPart struct {
	Size        int64 `json:"size"`
	Count       int   `json:"count"`
	Reclaimable int64 `json:"reclaimable"`
}

// Storage is what is using the disk right now (not a history).
type Storage struct {
	At        int64      `json:"at"`
	DockerErr string     `json:"dockerErr,omitempty"`
	Images    DockerPart `json:"images"`
	Ctrs      DockerPart `json:"containers"`
	Volumes   DockerPart `json:"volumes"`
	Build     DockerPart `json:"buildCache"`
	TopImages []NameSize `json:"topImages"`
	TopVols   []NameSize `json:"topVolumes"`
	TopCtrs   []NameSize `json:"topContainers"`
	Dirs      []DirRow   `json:"dirs"`
	Largest   []bigFile  `json:"largest,omitempty"`
	Truncated bool       `json:"truncated,omitempty"`
}

type EventRow struct {
	T      int64  `json:"t"`
	Kind   string `json:"kind"`
	Name   string `json:"name"`
	Detail string `json:"detail,omitempty"`
}

type Insight struct {
	Level string `json:"level"` // crit, warn, info, ok
	Title string `json:"title"`
	Text  string `json:"text"`
}

type Coverage struct {
	First   int64   `json:"first"`
	Last    int64   `json:"last"`
	Points  int     `json:"points"`
	Percent float64 `json:"percent"` // share of the requested range that has data
}

type HostRow struct {
	Name    string `json:"name"`
	OS      string `json:"os"`
	Kernel  string `json:"kernel"`
	CPUs    int    `json:"cpus"`
	CPUName string `json:"cpuName"`
	MemTot  uint64 `json:"memTotal"`
	SwapTot uint64 `json:"swapTotal"`
	Uptime  int64  `json:"uptime"`
	Zone    string `json:"zone"`
}

// Report is everything the Source Monitoring page and the PDF show.
type Report struct {
	Range      string          `json:"range"`
	Lang       string          `json:"lang"`
	Since      int64           `json:"since"`
	Until      int64           `json:"until"`
	Server     string          `json:"server"`
	Host       HostRow         `json:"host"`
	Coverage   Coverage        `json:"coverage"`
	Stats      map[string]Stat `json:"stats"`
	Series     []Point         `json:"series"`
	Ctrs       []CtrAgg        `json:"containers"`
	OutsideMem uint64          `json:"outsideMem"` // host memory not accounted to containers (avg)
	Disks      []DiskAgg       `json:"disks"`
	NetIn      uint64          `json:"netIn"` // bytes moved in the range (estimated from rates)
	NetOut     uint64          `json:"netOut"`
	DiskRead   uint64          `json:"diskRead"`
	DiskWrite  uint64          `json:"diskWrite"`
	SwapAvg    uint64          `json:"swapAvg"`
	SwapMax    uint64          `json:"swapMax"`
	CPUHigh    float64         `json:"cpuHighPct"` // % of samples with CPU above 80
	MemHigh    float64         `json:"memHighPct"` // % of samples with memory above 85
	Events     []EventRow      `json:"events"`
	Procs      []ProcRow       `json:"procs"`
	Storage    *Storage        `json:"storage,omitempty"`
	Insights   []Insight       `json:"insights"`
	Generated  int64           `json:"generated"`
	Loc        *time.Location  `json:"-"` // viewer's timezone: all rendered times use it
}

func percentile(vs []float64, p float64) float64 {
	if len(vs) == 0 {
		return 0
	}
	s := append([]float64(nil), vs...)
	sort.Float64s(s)
	i := int(math.Ceil(p*float64(len(s)))) - 1
	if i < 0 {
		i = 0
	}
	if i >= len(s) {
		i = len(s) - 1
	}
	return s[i]
}

func mkStat(recs []monRec, val, peak func(monRec) float64) Stat {
	if len(recs) == 0 {
		return Stat{}
	}
	st := Stat{Min: math.MaxFloat64}
	var sum float64
	vs := make([]float64, 0, len(recs))
	for _, r := range recs {
		v := val(r)
		sum += v
		vs = append(vs, v)
		if v < st.Min {
			st.Min = v
		}
		pk := v
		if peak != nil {
			pk = maxf(v, peak(r))
		}
		if pk > st.Max {
			st.Max, st.MaxAt = pk, r.S.T
		}
	}
	st.Avg = sum / float64(len(recs))
	st.P95 = percentile(vs, 0.95)
	return st
}

// downsample averages recs into at most n points.
func downsample(recs []monRec, n int, cores float64) []Point {
	if len(recs) == 0 {
		return []Point{}
	}
	per := (len(recs) + n - 1) / n
	var out []Point
	for i := 0; i < len(recs); i += per {
		end := i + per
		if end > len(recs) {
			end = len(recs)
		}
		var p Point
		for _, r := range recs[i:end] {
			p.CPU += r.S.CPU
			p.Mem += r.S.Mem
			p.Load += r.S.Load / cores * 100
			p.Iowait += r.S.Iowait
			p.Rx += r.S.Rx
			p.Tx += r.S.Tx
			p.DiskR += r.S.DiskR
			p.DiskW += r.S.DiskW
		}
		k := float64(end - i)
		out = append(out, Point{T: recs[end-1].S.T, CPU: p.CPU / k, Mem: p.Mem / k, Load: p.Load / k, Iowait: p.Iowait / k,
			Rx: p.Rx / k, Tx: p.Tx / k, DiskR: p.DiskR / k, DiskW: p.DiskW / k})
	}
	return out
}

type reportOpt struct {
	Range   string
	Lang    string
	Storage bool // include the (slower, cached) storage scan
	Files   bool // may list file paths (operator and above)
	// Viewer's timezone (from the browser). Optional: zero values keep the
	// server's local zone. TZOff is seconds east of UTC.
	TZName string
	TZOff  int
}

// zoneRe keeps the browser-supplied zone label short and printable (WITA, UTC,
// GMT+8, …): it is written verbatim into the PDF.
var zoneRe = regexp.MustCompile(`^[A-Za-z0-9+\-/]{1,16}$`)

func (a *Agent) buildReport(ctx context.Context, o reportOpt) (*Report, error) {
	dur, ok := monRanges[o.Range]
	if !ok {
		return nil, bad("rentang waktu tidak valid")
	}
	if o.Lang != "en" {
		o.Lang = "id"
	}
	now := time.Now()
	since := now.Add(-dur)
	recs, evs := a.mon.window(since)

	host := a.hostInfo()
	cores := 1.0
	cpuModel := ""
	if cs, ok := host["cpuSpec"].(cpuSpec); ok {
		if cs.Logical > 0 {
			cores = float64(cs.Logical)
		}
		cpuModel = cs.Model
	}
	if n, ok := host["cpus"].(int); ok && cores == 1 && n > 0 {
		cores = float64(n)
	}
	mem := readMem()
	r := &Report{Range: o.Range, Lang: o.Lang, Since: since.Unix(), Until: now.Unix(), Server: a.cfg.get().ServerName,
		Generated: now.Unix(), Stats: map[string]Stat{}, Series: []Point{}, Ctrs: []CtrAgg{}, Disks: []DiskAgg{}, Events: []EventRow{}, Procs: []ProcRow{}, Insights: []Insight{}}
	r.Host = HostRow{CPUs: int(cores), CPUName: cpuModel, MemTot: mem.Total, SwapTot: mem.SwapTotal, Zone: now.Format("MST")}
	r.Loc = time.Local
	if zoneRe.MatchString(o.TZName) && o.TZOff >= -14*3600 && o.TZOff <= 14*3600 {
		r.Loc = time.FixedZone(o.TZName, o.TZOff)
		r.Host.Zone = o.TZName
	}
	r.Host.Name, _ = host["hostname"].(string)
	r.Host.OS, _ = host["os"].(string)
	r.Host.Kernel, _ = host["kernel"].(string)
	r.Host.Uptime, _ = host["uptime"].(int64)

	if len(recs) > 0 {
		r.Coverage = Coverage{First: recs[0].S.T, Last: recs[len(recs)-1].S.T, Points: len(recs)}
		span := float64(r.Coverage.Last-r.Coverage.First) + 60
		r.Coverage.Percent = math.Min(100, span/dur.Seconds()*100)
	}
	for _, e := range evs {
		r.Events = append(r.Events, EventRow{T: e.T, Kind: e.Kind, Name: e.Name, Detail: e.Detail})
	}
	sort.Slice(r.Events, func(i, j int) bool { return r.Events[i].T > r.Events[j].T })
	if len(r.Events) > 200 {
		r.Events = r.Events[:200]
	}

	if len(recs) > 0 {
		sf := func(f func(Sample) float64) func(monRec) float64 { return func(x monRec) float64 { return f(x.S) } }
		r.Stats["cpu"] = mkStat(recs, sf(func(s Sample) float64 { return s.CPU }), func(x monRec) float64 { return x.MaxCPU })
		r.Stats["mem"] = mkStat(recs, sf(func(s Sample) float64 { return s.Mem }), func(x monRec) float64 { return x.MaxMem })
		r.Stats["load"] = mkStat(recs, sf(func(s Sample) float64 { return s.Load }), nil)
		r.Stats["iowait"] = mkStat(recs, sf(func(s Sample) float64 { return s.Iowait }), nil)
		r.Stats["steal"] = mkStat(recs, sf(func(s Sample) float64 { return s.Steal }), nil)
		r.Stats["rx"] = mkStat(recs, sf(func(s Sample) float64 { return s.Rx }), nil)
		r.Stats["tx"] = mkStat(recs, sf(func(s Sample) float64 { return s.Tx }), nil)
		r.Stats["diskR"] = mkStat(recs, sf(func(s Sample) float64 { return s.DiskR }), nil)
		r.Stats["diskW"] = mkStat(recs, sf(func(s Sample) float64 { return s.DiskW }), nil)
		r.Series = downsample(recs, 240, cores)

		var hiC, hiM int
		var swapSum uint64
		for i, x := range recs {
			dt := 60.0
			if i > 0 {
				dt = math.Min(float64(x.S.T-recs[i-1].S.T), 600)
			}
			r.NetIn += uint64(x.S.Rx * dt)
			r.NetOut += uint64(x.S.Tx * dt)
			r.DiskRead += uint64(x.S.DiskR * dt)
			r.DiskWrite += uint64(x.S.DiskW * dt)
			swapSum += x.Swap
			r.SwapMax = maxu(r.SwapMax, x.Swap)
			if x.S.CPU > 80 {
				hiC++
			}
			if x.S.Mem > 85 {
				hiM++
			}
		}
		n := float64(len(recs))
		r.SwapAvg = swapSum / uint64(len(recs))
		r.CPUHigh = float64(hiC) / n * 100
		r.MemHigh = float64(hiM) / n * 100
		r.aggregateCtrs(recs, cores)
		r.aggregateDisks(recs)
	}
	// Containers that exist now but produced no sample (stopped) still matter.
	a.addStoppedCtrs(ctx, r)
	r.Procs = a.topProcs(ctx, 10)
	if o.Storage {
		st := a.mon.storage(ctx, o.Files)
		if !o.Files && st != nil {
			cp := *st
			cp.Largest = nil
			st = &cp
		}
		r.Storage = st
	}
	r.Insights = r.buildInsights()
	return r, nil
}

func (r *Report) aggregateCtrs(recs []monRec, cores float64) {
	type acc struct {
		c, cMax float64
		m, mMax uint64
		lim     uint64
		n       int
	}
	by := map[string]*acc{}
	var outside float64
	for _, x := range recs {
		var inCtr uint64
		for _, c := range x.Ctrs {
			a := by[c.N]
			if a == nil {
				a = &acc{}
				by[c.N] = a
			}
			a.c += c.CPU
			a.m += c.Mem
			a.n++
			a.cMax = maxf(a.cMax, maxf(c.MaxC, c.CPU))
			a.mMax = maxu(a.mMax, maxu(c.MaxM, c.Mem))
			if c.Lim > 0 {
				a.lim = c.Lim
			}
			inCtr += c.Mem
		}
		if x.MemUsed > inCtr {
			outside += float64(x.MemUsed - inCtr)
		}
	}
	r.OutsideMem = uint64(outside / float64(len(recs)))
	for name, a := range by {
		row := CtrAgg{Name: name, CPUAvg: a.c / float64(a.n), CPUMax: a.cMax, MemAvg: a.m / uint64(a.n), MemMax: a.mMax, MemLimit: a.lim,
			Presence: float64(a.n) / float64(len(recs)) * 100, Running: true}
		if r.Host.MemTot > 0 {
			row.MemShare = float64(row.MemAvg) / float64(r.Host.MemTot) * 100
		}
		row.CPUShare = row.CPUAvg / cores
		r.Ctrs = append(r.Ctrs, row)
	}
	sort.Slice(r.Ctrs, func(i, j int) bool { return r.Ctrs[i].MemAvg > r.Ctrs[j].MemAvg })
}

func (r *Report) aggregateDisks(recs []monRec) {
	first, last := recs[0], recs[len(recs)-1]
	firstBy := map[string]diskSample{}
	for _, d := range first.Disks {
		firstBy[d.M] = d
	}
	peak := map[string]float64{}
	for _, x := range recs {
		for _, d := range x.Disks {
			if d.Total > 0 {
				peak[d.M] = maxf(peak[d.M], float64(d.Used)/float64(d.Total)*100)
			}
		}
	}
	span := float64(last.S.T - first.S.T)
	for _, d := range last.Disks {
		row := DiskAgg{Mount: d.M, Total: d.Total, Used: d.Used, PeakPct: peak[d.M]}
		if d.Total >= d.Used {
			row.Free = d.Total - d.Used
		}
		if d.Total > 0 {
			row.UsedPct = float64(d.Used) / float64(d.Total) * 100
		}
		if f, ok := firstBy[d.M]; ok {
			row.StartUsed = f.Used
			row.Delta = int64(d.Used) - int64(f.Used)
			if span >= 1800 {
				row.PerDay = float64(row.Delta) / span * 86400
				if row.PerDay > 0 {
					row.DaysToFull = float64(row.Free) / row.PerDay
				}
			}
		}
		r.Disks = append(r.Disks, row)
	}
}

// addStoppedCtrs lists containers that did not run in the range so the report
// also shows what is stopped or failing.
func (a *Agent) addStoppedCtrs(ctx context.Context, r *Report) {
	cctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	ctrs, err := a.listContainers(cctx)
	if err != nil {
		return
	}
	have := map[string]int{}
	for i, c := range r.Ctrs {
		have[c.Name] = i
	}
	for _, x := range ctrs {
		name := ctrName(x)
		if i, ok := have[name]; ok {
			r.Ctrs[i].Running = x.State == "running"
			r.Ctrs[i].State = x.Status
			continue
		}
		r.Ctrs = append(r.Ctrs, CtrAgg{Name: name, Running: x.State == "running", State: x.Status})
	}
}

// ---------- processes ----------

var cidRe = regexp.MustCompile(`[0-9a-f]{64}`)

// topProcs reads the host's /proc and returns the largest processes by
// resident memory, with the container each belongs to.
func (a *Agent) topProcs(ctx context.Context, n int) []ProcRow {
	entries, err := os.ReadDir(a.host("/proc"))
	if err != nil {
		return nil
	}
	names := map[string]string{}
	cctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	if ctrs, err := a.listContainers(cctx); err == nil {
		for _, x := range ctrs {
			names[x.ID] = ctrName(x)
		}
	}
	cancel()
	var rows []ProcRow
	for _, e := range entries {
		pid, err := strconv.Atoi(e.Name())
		if err != nil {
			continue
		}
		b, err := os.ReadFile(a.host("/proc/" + e.Name() + "/status"))
		if err != nil {
			continue
		}
		var name string
		var rss, uid uint64
		kernel := false
		for _, line := range strings.Split(string(b), "\n") {
			k, v, ok := strings.Cut(line, ":")
			if !ok {
				continue
			}
			v = strings.TrimSpace(v)
			switch k {
			case "Name":
				name = v
			case "VmRSS":
				f := strings.Fields(v)
				if len(f) > 0 {
					rss, _ = strconv.ParseUint(f[0], 10, 64)
					rss *= 1024
				}
			case "Uid":
				f := strings.Fields(v)
				if len(f) > 0 {
					uid, _ = strconv.ParseUint(f[0], 10, 64)
				}
			case "Kthread":
				kernel = v == "1"
			}
		}
		if kernel || rss == 0 {
			continue
		}
		row := ProcRow{PID: pid, Name: name, RSS: rss}
		row.User, _ = a.owners.names(uint32(uid), 0)
		if row.User == "" {
			row.User = strconv.FormatUint(uid, 10)
		}
		if cg, err := os.ReadFile(a.host("/proc/" + e.Name() + "/cgroup")); err == nil {
			if id := cidRe.FindString(string(cg)); id != "" {
				row.Container = names[id]
				if row.Container == "" {
					row.Container = id[:12]
				}
			}
		}
		rows = append(rows, row)
	}
	sort.Slice(rows, func(i, j int) bool { return rows[i].RSS > rows[j].RSS })
	if len(rows) > n {
		rows = rows[:n]
	}
	return rows
}

// ---------- storage ----------

const storageCacheFor = 10 * time.Minute

// storage returns the cached scan, or runs a new one. Only one scan runs at a
// time; others wait for it and reuse the result.
func (m *Monitor) storage(ctx context.Context, withFiles bool) *Storage {
	m.stMu.Lock()
	defer m.stMu.Unlock()
	if m.st != nil && time.Since(m.stAt) < storageCacheFor && (!withFiles || m.st.Largest != nil) {
		return m.st
	}
	st := m.a.scanStorage(ctx, withFiles)
	m.st, m.stAt = st, time.Now()
	return st
}

func (a *Agent) scanStorage(ctx context.Context, withFiles bool) *Storage {
	st := &Storage{At: time.Now().Unix(), TopImages: []NameSize{}, TopVols: []NameSize{}, TopCtrs: []NameSize{}, Dirs: []DirRow{}}
	deadline := time.Now().Add(28 * time.Second)

	// Docker: one engine call for sizes, one for who mounts which volume.
	var df struct {
		Images []struct {
			ID         string   `json:"Id"`
			RepoTags   []string `json:"RepoTags"`
			Size       int64    `json:"Size"`
			SharedSize int64    `json:"SharedSize"`
			Containers int64    `json:"Containers"`
		} `json:"Images"`
		Containers []struct {
			ID     string   `json:"Id"`
			Names  []string `json:"Names"`
			State  string   `json:"State"`
			SizeRw int64    `json:"SizeRw"`
		} `json:"Containers"`
		Volumes []struct {
			Name      string `json:"Name"`
			UsageData struct {
				Size     int64 `json:"Size"`
				RefCount int64 `json:"RefCount"`
			} `json:"UsageData"`
		} `json:"Volumes"`
		BuildCache []struct {
			Size   int64 `json:"Size"`
			InUse  bool  `json:"InUse"`
			Shared bool  `json:"Shared"`
		} `json:"BuildCache"`
	}
	dctx, cancel := context.WithTimeout(ctx, 25*time.Second)
	if err := a.docker.get(dctx, "/system/df", nil, &df); err != nil {
		st.DockerErr = err.Error()
	} else {
		for _, im := range df.Images {
			st.Images.Size += im.Size
			st.Images.Count++
			unused := im.Containers == 0
			if unused {
				unique := im.Size
				if im.SharedSize > 0 {
					unique = im.Size - im.SharedSize
					if unique < 0 {
						unique = 0
					}
				}
				st.Images.Reclaimable += unique
			}
			name := "<none>"
			if len(im.RepoTags) > 0 && !isDangling(im.RepoTags) {
				name = im.RepoTags[0]
			} else if len(im.ID) > 19 {
				name = "<none> " + strings.TrimPrefix(im.ID, "sha256:")[:12]
			}
			st.TopImages = append(st.TopImages, NameSize{Name: name, Size: im.Size, Unused: unused})
		}
		for _, c := range df.Containers {
			st.Ctrs.Size += c.SizeRw
			st.Ctrs.Count++
			name := c.ID
			if len(c.Names) > 0 {
				name = strings.TrimPrefix(c.Names[0], "/")
			} else if len(name) > 12 {
				name = name[:12]
			}
			if c.State != "running" && c.State != "paused" {
				st.Ctrs.Reclaimable += c.SizeRw
			}
			st.TopCtrs = append(st.TopCtrs, NameSize{Name: name, Size: c.SizeRw})
		}
		users := a.volumeUsers(dctx)
		for _, v := range df.Volumes {
			if v.UsageData.Size < 0 {
				continue
			}
			st.Volumes.Size += v.UsageData.Size
			st.Volumes.Count++
			unused := v.UsageData.RefCount == 0
			if unused {
				st.Volumes.Reclaimable += v.UsageData.Size
			}
			st.TopVols = append(st.TopVols, NameSize{Name: v.Name, Size: v.UsageData.Size, Unused: unused, Users: users[v.Name]})
		}
		for _, b := range df.BuildCache {
			st.Build.Size += b.Size
			st.Build.Count++
			if !b.InUse && !b.Shared {
				st.Build.Reclaimable += b.Size
			}
		}
	}
	cancel()
	for _, l := range []*[]NameSize{&st.TopImages, &st.TopVols, &st.TopCtrs} {
		sort.Slice(*l, func(i, j int) bool { return (*l)[i].Size > (*l)[j].Size })
		if len(*l) > 8 {
			*l = (*l)[:8]
		}
	}

	// Directories: the children of each home plus the usual system suspects.
	var cands []string
	for _, h := range a.homeDirs() {
		if es, err := os.ReadDir(a.host(h)); err == nil {
			for _, e := range es {
				cands = append(cands, h+"/"+e.Name())
			}
		}
	}
	cands = append(cands, "/var/log", "/var/cache", "/var/tmp", "/tmp", "/opt", "/srv", "/root")
	if es, err := os.ReadDir(a.host("/var/lib")); err == nil {
		for _, e := range es {
			if n := e.Name(); n != "docker" && n != "containerd" {
				cands = append(cands, "/var/lib/"+n)
			}
		}
	}
	for _, p := range cands {
		left := time.Until(deadline)
		if left <= 0 {
			st.Truncated = true
			break
		}
		per := 3 * time.Second
		if left < per {
			per = left
		}
		fi, err := os.Lstat(a.host(p))
		if err != nil || fi.Mode()&os.ModeSymlink != 0 {
			continue
		}
		var size int64
		var trunc bool
		if fi.IsDir() {
			size, _, trunc = walkSum(a.host(p), time.Now().Add(per), cleanMaxEntries, regular)
		} else {
			size = fi.Size()
		}
		if size > 0 {
			st.Dirs = append(st.Dirs, DirRow{Path: p, Size: size, Truncated: trunc})
		}
		st.Truncated = st.Truncated || trunc
	}
	sort.Slice(st.Dirs, func(i, j int) bool { return st.Dirs[i].Size > st.Dirs[j].Size })
	if len(st.Dirs) > 12 {
		st.Dirs = st.Dirs[:12]
	}
	if withFiles {
		big, tr := a.bigFiles(a.homeDirs(), time.Now().Add(5*time.Second))
		st.Largest = big
		st.Truncated = st.Truncated || tr
	}
	return st
}

// volumeUsers maps volume name -> containers that mount it.
func (a *Agent) volumeUsers(ctx context.Context) map[string][]string {
	out := map[string][]string{}
	var list []struct {
		Names  []string `json:"Names"`
		Mounts []struct {
			Type string `json:"Type"`
			Name string `json:"Name"`
		} `json:"Mounts"`
	}
	if err := a.docker.get(ctx, "/containers/json", url.Values{"all": {"1"}}, &list); err != nil {
		return out
	}
	for _, c := range list {
		if len(c.Names) == 0 {
			continue
		}
		for _, m := range c.Mounts {
			if m.Type == "volume" && m.Name != "" {
				out[m.Name] = append(out[m.Name], strings.TrimPrefix(c.Names[0], "/"))
			}
		}
	}
	return out
}

var _ = filepath.Join
var _ = fmt.Sprintf

func sortCtrByCPU(c []CtrAgg) {
	sort.SliceStable(c, func(i, j int) bool { return c[i].CPUAvg > c[j].CPUAvg })
}
