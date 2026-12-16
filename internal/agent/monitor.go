package agent

// Source Monitoring: a persistent, longer-lived record of what the VPS spent.
//
// The Metrics type keeps one sample per minute for 24 h in memory. That is
// enough for the Overview chart but not for a 7- or 30-day report, and it is
// lost on every restart. The Monitor below keeps
//   - "fine" records, one per minute for 24 h, in memory only, and
//   - "coarse" records, the average/peak of 5 minutes, for 30 days, in
//     monitor.jsonl in the agent's data volume (about 10 MB at most),
// together with container state changes ("events"). Each record carries the
// host figures, every running container's CPU and memory, and each file
// system's use, so a report can say which container filled the memory and how
// fast the disk is growing.

import (
	"bufio"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

const (
	monFineKeep    = 24 * time.Hour
	monCoarseKeep  = 30 * 24 * time.Hour
	monCoarseEvery = 5
	monMaxEvents   = 3000
)

type ctrSample struct {
	N    string  `json:"n"`
	CPU  float64 `json:"c"`
	Mem  uint64  `json:"m"`
	Lim  uint64  `json:"l,omitempty"`
	MaxC float64 `json:"xc,omitempty"`
	MaxM uint64  `json:"xm,omitempty"`
}

type diskSample struct {
	M     string `json:"m"`
	Used  uint64 `json:"u"`
	Total uint64 `json:"t"`
}

// monRec is one point of the monitor history.
type monRec struct {
	S       Sample       `json:"s"`
	MemUsed uint64       `json:"mu"`
	MemTot  uint64       `json:"mt"`
	Swap    uint64       `json:"sw"`
	SwapTot uint64       `json:"st"`
	MaxCPU  float64      `json:"xc"`
	MaxMem  float64      `json:"xm"`
	Ctrs    []ctrSample  `json:"ctr,omitempty"`
	Disks   []diskSample `json:"dk,omitempty"`
}

// monEvent is a container state change.
type monEvent struct {
	T      int64  `json:"t"`
	Kind   string `json:"kind"` // new, gone, recreated, started, stopped, unhealthy, restarting
	Name   string `json:"name"`
	Detail string `json:"detail,omitempty"`
}

type ctrSeen struct {
	ID     string
	State  string
	Status string
}

// Monitor owns the history and the collector loop.
type Monitor struct {
	a      *Agent
	path   string
	mu     sync.Mutex
	fine   []monRec
	coarse []monRec
	events []monEvent
	seen   map[string]ctrSeen
	lastT  int64
	// storage scan cache
	stMu sync.Mutex
	st   *Storage
	stAt time.Time
}

func newMonitor(a *Agent) *Monitor {
	return &Monitor{a: a, path: filepath.Join(a.opt.DataDir, "monitor.jsonl"), seen: map[string]ctrSeen{}}
}

type monLine struct {
	K string `json:"k"`
	monRec
	Ev *monEvent `json:"ev,omitempty"`
}

// load reads the file, dropping what is past retention.
func (m *Monitor) load() {
	f, err := os.Open(m.path)
	if err != nil {
		return
	}
	defer f.Close()
	cut := time.Now().Add(-monCoarseKeep).Unix()
	dropped := false
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1<<20), 8<<20)
	for sc.Scan() {
		var l monLine
		if json.Unmarshal(sc.Bytes(), &l) != nil {
			dropped = true
			continue
		}
		switch l.K {
		case "s":
			if l.S.T < cut {
				dropped = true
				continue
			}
			m.coarse = append(m.coarse, l.monRec)
		case "e":
			if l.Ev == nil || l.Ev.T < cut {
				dropped = true
				continue
			}
			m.events = append(m.events, *l.Ev)
		}
	}
	sort.SliceStable(m.coarse, func(i, j int) bool { return m.coarse[i].S.T < m.coarse[j].S.T })
	if dropped {
		m.rewrite()
	}
}

func (m *Monitor) appendLine(l monLine) {
	b, err := json.Marshal(l)
	if err != nil {
		return
	}
	f, err := os.OpenFile(m.path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		m.a.log.Warn("monitor: cannot write history", "err", err)
		return
	}
	defer f.Close()
	_, _ = f.Write(append(b, '\n'))
}

// rewrite replaces the file with what is held in memory (caller must not hold mu).
func (m *Monitor) rewrite() {
	tmp := m.path + ".tmp"
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return
	}
	w := bufio.NewWriter(f)
	enc := json.NewEncoder(w)
	for _, r := range m.coarse {
		_ = enc.Encode(monLine{K: "s", monRec: r})
	}
	for i := range m.events {
		_ = enc.Encode(monLine{K: "e", Ev: &m.events[i]})
	}
	ok := w.Flush() == nil
	_ = f.Close()
	if ok {
		_ = os.Rename(tmp, m.path)
	} else {
		_ = os.Remove(tmp)
	}
}

func (m *Monitor) loop(ctx context.Context) {
	m.load()
	select {
	case <-ctx.Done():
		return
	case <-time.After(20 * time.Second): // let Metrics gather a first minute
	}
	t := time.NewTicker(time.Minute)
	defer t.Stop()
	n := 0
	for {
		m.collect(ctx)
		n++
		if n%(6*60) == 0 {
			m.mu.Lock()
			m.trimLocked()
			m.rewrite()
			m.mu.Unlock()
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

func (m *Monitor) trimLocked() {
	now := time.Now()
	cf := now.Add(-monFineKeep).Unix()
	i := 0
	for i < len(m.fine) && m.fine[i].S.T < cf {
		i++
	}
	m.fine = append([]monRec(nil), m.fine[i:]...)
	cc := now.Add(-monCoarseKeep).Unix()
	i = 0
	for i < len(m.coarse) && m.coarse[i].S.T < cc {
		i++
	}
	m.coarse = append([]monRec(nil), m.coarse[i:]...)
	i = 0
	for i < len(m.events) && m.events[i].T < cc {
		i++
	}
	m.events = append([]monEvent(nil), m.events[i:]...)
	if len(m.events) > monMaxEvents {
		m.events = append([]monEvent(nil), m.events[len(m.events)-monMaxEvents:]...)
	}
}

// collect takes one per-minute record.
func (m *Monitor) collect(ctx context.Context) {
	a := m.a
	cctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()

	// Host figures: the Metrics minute average, or the live sample at start.
	a.metrics.mu.Lock()
	s := a.metrics.now
	if n := len(a.metrics.hist); n > 0 {
		s = a.metrics.hist[n-1]
	}
	a.metrics.mu.Unlock()
	mem := readMem()
	now := time.Now().Unix()
	if now <= m.lastT {
		return
	}
	m.lastT = now
	s.T = now
	rec := monRec{S: s, MemUsed: mem.Total - mem.Avail, MemTot: mem.Total, Swap: mem.SwapTotal - mem.SwapFree, SwapTot: mem.SwapTotal,
		MaxCPU: a.metrics.peakCPU(), MaxMem: s.Mem}
	if rec.MaxCPU < s.CPU {
		rec.MaxCPU = s.CPU
	}

	// Containers: refresh the stats cache (parallel, bounded) and read it.
	if ctrs, err := a.listContainers(cctx); err == nil {
		var running []string
		for _, x := range ctrs {
			if x.State == "running" {
				running = append(running, x.ID)
			}
		}
		if len(running) > 0 {
			a.refreshStats(running)
		}
		stats.mu.Lock()
		for _, x := range ctrs {
			if x.State != "running" {
				continue
			}
			st, ok := stats.m[x.ID]
			if !ok || time.Since(st.at) > 3*time.Minute {
				continue
			}
			cs := ctrSample{N: ctrName(x), CPU: st.CPU, Mem: st.Mem, MaxC: st.CPU, MaxM: st.Mem}
			if lim, ok := stats.limits[x.ID]; ok && lim.Mem > 0 {
				cs.Lim = lim.Mem
			} else if st.MemLimit > 0 && st.MemLimit < mem.Total {
				cs.Lim = st.MemLimit
			}
			rec.Ctrs = append(rec.Ctrs, cs)
		}
		stats.mu.Unlock()
		sort.Slice(rec.Ctrs, func(i, j int) bool { return rec.Ctrs[i].N < rec.Ctrs[j].N })
		m.diffEvents(ctrs, now)
	}
	for _, d := range a.disks() {
		rec.Disks = append(rec.Disks, diskSample{M: d.Mount, Used: d.Used, Total: d.Total})
	}

	m.mu.Lock()
	m.fine = append(m.fine, rec)
	var write *monRec
	if len(m.fine) >= monCoarseEvery && now/60%monCoarseEvery == 0 {
		c := mergeRecs(m.fine[len(m.fine)-monCoarseEvery:])
		m.coarse = append(m.coarse, c)
		write = &c
	}
	if len(m.fine) > int(monFineKeep/time.Minute)+10 {
		m.trimLocked()
	}
	m.mu.Unlock()
	if write != nil {
		m.appendLine(monLine{K: "s", monRec: *write})
	}
}

// diffEvents compares container states with the previous minute.
func (m *Monitor) diffEvents(ctrs []apiContainer, now int64) {
	cur := map[string]ctrSeen{}
	var evs []monEvent
	for _, x := range ctrs {
		name := ctrName(x)
		cs := ctrSeen{ID: x.ID, State: x.State, Status: x.Status}
		cur[name] = cs
		old, had := m.seen[name]
		if len(m.seen) == 0 {
			continue // first look: just a baseline
		}
		switch {
		case !had:
			evs = append(evs, monEvent{T: now, Kind: "new", Name: name, Detail: x.State})
		case old.ID != cs.ID:
			evs = append(evs, monEvent{T: now, Kind: "recreated", Name: name, Detail: x.State})
		case old.State != cs.State:
			switch {
			case cs.State == "running":
				evs = append(evs, monEvent{T: now, Kind: "started", Name: name})
			case cs.State == "restarting":
				evs = append(evs, monEvent{T: now, Kind: "restarting", Name: name, Detail: cs.Status})
			default:
				evs = append(evs, monEvent{T: now, Kind: "stopped", Name: name, Detail: cs.Status})
			}
		default:
			lo, ln := strings.ToLower(old.Status), strings.ToLower(cs.Status)
			if strings.Contains(ln, "unhealthy") && !strings.Contains(lo, "unhealthy") {
				evs = append(evs, monEvent{T: now, Kind: "unhealthy", Name: name, Detail: cs.Status})
			}
		}
	}
	for name := range m.seen {
		if _, ok := cur[name]; !ok && len(m.seen) > 0 {
			evs = append(evs, monEvent{T: now, Kind: "gone", Name: name})
		}
	}
	m.seen = cur
	if len(evs) == 0 {
		return
	}
	m.mu.Lock()
	m.events = append(m.events, evs...)
	m.mu.Unlock()
	for i := range evs {
		m.appendLine(monLine{K: "e", Ev: &evs[i]})
		m.a.noteContainerEvent(&evs[i])
	}
}

// mergeRecs averages records (peaks keep their maximum).
func mergeRecs(rs []monRec) monRec {
	n := float64(len(rs))
	out := monRec{}
	last := rs[len(rs)-1]
	out.S.T = last.S.T
	out.MemTot, out.SwapTot, out.Disks = last.MemTot, last.SwapTot, last.Disks
	type acc struct {
		c, cMax float64
		m, mMax uint64
		lim     uint64
		n       int
	}
	byName := map[string]*acc{}
	var memUsed, swap uint64
	for _, r := range rs {
		out.S.CPU += r.S.CPU
		out.S.User += r.S.User
		out.S.Sys += r.S.Sys
		out.S.Iowait += r.S.Iowait
		out.S.Steal += r.S.Steal
		out.S.Mem += r.S.Mem
		out.S.Load += r.S.Load
		out.S.Rx += r.S.Rx
		out.S.Tx += r.S.Tx
		out.S.DiskR += r.S.DiskR
		out.S.DiskW += r.S.DiskW
		memUsed += r.MemUsed
		swap += r.Swap
		out.MaxCPU = maxf(out.MaxCPU, maxf(r.MaxCPU, r.S.CPU))
		out.MaxMem = maxf(out.MaxMem, maxf(r.MaxMem, r.S.Mem))
		for _, c := range r.Ctrs {
			x := byName[c.N]
			if x == nil {
				x = &acc{}
				byName[c.N] = x
			}
			x.c += c.CPU
			x.m += c.Mem
			x.n++
			x.cMax = maxf(x.cMax, maxf(c.MaxC, c.CPU))
			if v := maxu(c.MaxM, c.Mem); v > x.mMax {
				x.mMax = v
			}
			if c.Lim > 0 {
				x.lim = c.Lim
			}
		}
	}
	out.S.CPU /= n
	out.S.User /= n
	out.S.Sys /= n
	out.S.Iowait /= n
	out.S.Steal /= n
	out.S.Mem /= n
	out.S.Load /= n
	out.S.Rx /= n
	out.S.Tx /= n
	out.S.DiskR /= n
	out.S.DiskW /= n
	out.MemUsed = uint64(float64(memUsed) / n)
	out.Swap = uint64(float64(swap) / n)
	for name, x := range byName {
		out.Ctrs = append(out.Ctrs, ctrSample{N: name, CPU: x.c / float64(x.n), Mem: x.m / uint64(x.n), Lim: x.lim, MaxC: x.cMax, MaxM: x.mMax})
	}
	sort.Slice(out.Ctrs, func(i, j int) bool { return out.Ctrs[i].N < out.Ctrs[j].N })
	return out
}

func maxf(a, b float64) float64 {
	if a > b {
		return a
	}
	return b
}

func maxu(a, b uint64) uint64 {
	if a > b {
		return a
	}
	return b
}

// window returns the records since the given time, oldest first. Coarse
// records fill in before the fine ones begin, so a restart leaves no hole.
func (m *Monitor) window(since time.Time) ([]monRec, []monEvent) {
	m.mu.Lock()
	defer m.mu.Unlock()
	st := since.Unix()
	var out []monRec
	fineStart := int64(1 << 62)
	if len(m.fine) > 0 {
		fineStart = m.fine[0].S.T
	}
	for _, r := range m.coarse {
		if r.S.T >= st && r.S.T < fineStart {
			out = append(out, r)
		}
	}
	for _, r := range m.fine {
		if r.S.T >= st {
			out = append(out, r)
		}
	}
	var evs []monEvent
	for _, e := range m.events {
		if e.T >= st {
			evs = append(evs, e)
		}
	}
	return out, evs
}
