package agent

import (
	"bufio"
	"context"
	"encoding/json"
	"os"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"vpsdash/internal/wire"
)

// Sample is one point of the metrics history.
type Sample struct {
	T      int64   `json:"t"`
	CPU    float64 `json:"cpu"`
	User   float64 `json:"user"`   // percent of all CPU time
	Sys    float64 `json:"sys"`    // kernel
	Iowait float64 `json:"iowait"` // waiting on disk
	Steal  float64 `json:"steal"`  // taken by the hypervisor
	Mem    float64 `json:"mem"`    // percent used
	Load   float64 `json:"load"`
	Rx     float64 `json:"rx"`    // network in, bytes per second
	Tx     float64 `json:"tx"`    // network out, bytes per second
	DiskR  float64 `json:"diskR"` // disk read, bytes per second
	DiskW  float64 `json:"diskW"` // disk write, bytes per second
}

// Metrics reads /proc every 5 s and keeps one averaged sample per minute for
// 24 hours: a few hundred KB, no metrics daemon.
type Metrics struct {
	a        *Agent
	mu       sync.Mutex
	now      Sample
	hist     []Sample
	acc      []Sample
	prevCPU  cpuTimes
	prevDisk [2]uint64 // sectors read, sectors written
	prevNet  [2]uint64
	prevAt   time.Time
	lastPeak float64 // highest 5 s CPU reading in the last finished minute
}

func newMetrics(a *Agent) *Metrics { return &Metrics{a: a} }

// cpuTimes is the aggregate "cpu" line of /proc/stat.
type cpuTimes struct {
	user, nice, system, idle, iowait, irq, softirq, steal uint64
}

func (c cpuTimes) total() uint64 {
	return c.user + c.nice + c.system + c.idle + c.iowait + c.irq + c.softirq + c.steal
}

func parseCPUTimes(line string) cpuTimes {
	f := strings.Fields(line)
	if len(f) < 2 {
		return cpuTimes{}
	}
	var v [8]uint64
	for i := 0; i < 8 && i+1 < len(f); i++ {
		v[i], _ = strconv.ParseUint(f[i+1], 10, 64)
	}
	return cpuTimes{v[0], v[1], v[2], v[3], v[4], v[5], v[6], v[7]}
}

func readCPU() cpuTimes {
	b, err := os.ReadFile("/proc/stat")
	if err != nil {
		return cpuTimes{}
	}
	line, _, _ := strings.Cut(string(b), "\n")
	return parseCPUTimes(line)
}

func delta(a, b uint64) uint64 {
	if a < b {
		return 0
	}
	return a - b
}

// cpuSample turns two /proc/stat readings into percentages. Idle and iowait
// count as not busy, matching the original CPU figure.
func cpuSample(prev, cur cpuTimes) (cpu, user, sys, iowait, steal float64) {
	total := delta(cur.total(), prev.total())
	if total == 0 {
		return 0, 0, 0, 0, 0
	}
	t := float64(total)
	cpu = 100 - float64(delta(cur.idle, prev.idle)+delta(cur.iowait, prev.iowait))/t*100
	user = float64(delta(cur.user, prev.user)) / t * 100
	sys = float64(delta(cur.system, prev.system)) / t * 100
	iowait = float64(delta(cur.iowait, prev.iowait)) / t * 100
	steal = float64(delta(cur.steal, prev.steal)) / t * 100
	return
}

type memInfo struct{ Total, Free, Avail, SwapTotal, SwapFree, Cached, Buffers, SReclaimable, Dirty uint64 }

func readMem() memInfo {
	var m memInfo
	f, err := os.Open("/proc/meminfo")
	if err != nil {
		return m
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		k, v, _ := strings.Cut(sc.Text(), ":")
		n, _ := strconv.ParseUint(strings.TrimSuffix(strings.TrimSpace(v), " kB"), 10, 64)
		n *= 1024
		switch k {
		case "MemTotal":
			m.Total = n
		case "MemFree":
			m.Free = n
		case "MemAvailable":
			m.Avail = n
		case "SwapTotal":
			m.SwapTotal = n
		case "SwapFree":
			m.SwapFree = n
		case "Cached":
			m.Cached = n
		case "Buffers":
			m.Buffers = n
		case "SReclaimable":
			m.SReclaimable = n
		case "Dirty":
			m.Dirty = n
		}
	}
	return m
}

func readLoad() [3]float64 {
	var l [3]float64
	b, _ := os.ReadFile("/proc/loadavg")
	f := strings.Fields(string(b))
	for i := 0; i < 3 && i < len(f); i++ {
		l[i], _ = strconv.ParseFloat(f[i], 64)
	}
	return l
}

// readNet sums the host's interfaces, skipping loopback and container veths.
func (m *Metrics) readNet() (rx, tx uint64) {
	p := m.a.host("/proc/1/net/dev")
	if m.a.opt.HostPrefix == "" {
		p = "/proc/net/dev"
	}
	b, err := os.ReadFile(p)
	if err != nil {
		return
	}
	for _, line := range strings.Split(string(b), "\n")[2:] {
		name, rest, ok := strings.Cut(line, ":")
		name = strings.TrimSpace(name)
		if !ok || name == "lo" || strings.HasPrefix(name, "veth") || strings.HasPrefix(name, "br-") || strings.HasPrefix(name, "docker") {
			continue
		}
		f := strings.Fields(rest)
		if len(f) < 9 {
			continue
		}
		r, _ := strconv.ParseUint(f[0], 10, 64)
		t, _ := strconv.ParseUint(f[8], 10, 64)
		rx += r
		tx += t
	}
	return
}

// readDisk counts bytes read and written since boot on the host's real block
// devices. LVM/dm devices are skipped so their traffic is not counted twice.
func (m *Metrics) readDisk() (read, write uint64) {
	var allow map[string]bool
	if ents, err := os.ReadDir(m.a.host("/sys/block")); err == nil {
		allow = make(map[string]bool, len(ents))
		for _, e := range ents {
			if realBlockDevice(e.Name()) {
				allow[e.Name()] = true
			}
		}
	}
	p := m.a.host("/proc/diskstats")
	if m.a.opt.HostPrefix == "" {
		p = "/proc/diskstats"
	}
	b, err := os.ReadFile(p)
	if err != nil {
		return 0, 0
	}
	for _, line := range strings.Split(string(b), "\n") {
		f := strings.Fields(line)
		if len(f) < 10 || (allow != nil && !allow[f[2]]) {
			continue
		}
		// Fields 6 and 10 are sectors (always 512 bytes) read and written.
		if v, err := strconv.ParseUint(f[5], 10, 64); err == nil {
			read += v * 512
		}
		if v, err := strconv.ParseUint(f[9], 10, 64); err == nil {
			write += v * 512
		}
	}
	return read, write
}

// realBlockDevice reports whether a /sys/block entry is a physical disk, not a
// loopback, optical drive, RAM disk, RAID or device-mapper layer.
func realBlockDevice(name string) bool {
	for _, p := range []string{"loop", "ram", "sr", "fd", "dm-", "md"} {
		if strings.HasPrefix(name, p) {
			return false
		}
	}
	return true
}

func (m *Metrics) sample() {
	cur := readCPU()
	rx, tx := m.readNet()
	dr, dw := m.readDisk()
	mem := readMem()
	load := readLoad()
	now := time.Now()
	m.mu.Lock()
	defer m.mu.Unlock()
	s := Sample{T: now.Unix(), Load: load[0]}
	if mem.Total > 0 {
		s.Mem = float64(mem.Total-mem.Avail) / float64(mem.Total) * 100
	}
	if !m.prevAt.IsZero() {
		dt := now.Sub(m.prevAt).Seconds()
		s.CPU, s.User, s.Sys, s.Iowait, s.Steal = cpuSample(m.prevCPU, cur)
		if dt > 0 && rx >= m.prevNet[0] && tx >= m.prevNet[1] {
			s.Rx = float64(rx-m.prevNet[0]) / dt
			s.Tx = float64(tx-m.prevNet[1]) / dt
		}
		if dt > 0 {
			s.DiskR = float64(delta(dr, m.prevDisk[0])) / dt
			s.DiskW = float64(delta(dw, m.prevDisk[1])) / dt
		}
	}
	m.prevCPU = cur
	m.prevNet = [2]uint64{rx, tx}
	m.prevDisk = [2]uint64{dr, dw}
	m.prevAt = now
	m.now = s
	m.acc = append(m.acc, s)
	if len(m.acc) >= 12 {
		var avg Sample
		for _, x := range m.acc {
			avg.CPU += x.CPU
			avg.User += x.User
			avg.Sys += x.Sys
			avg.Iowait += x.Iowait
			avg.Steal += x.Steal
			avg.Mem += x.Mem
			avg.Load += x.Load
			avg.Rx += x.Rx
			avg.Tx += x.Tx
			avg.DiskR += x.DiskR
			avg.DiskW += x.DiskW
		}
		n := float64(len(m.acc))
		m.lastPeak = 0
		for _, x := range m.acc {
			if x.CPU > m.lastPeak {
				m.lastPeak = x.CPU
			}
		}
		avg = Sample{T: now.Unix(), CPU: avg.CPU / n, User: avg.User / n, Sys: avg.Sys / n, Iowait: avg.Iowait / n,
			Steal: avg.Steal / n, Mem: avg.Mem / n, Load: avg.Load / n, Rx: avg.Rx / n, Tx: avg.Tx / n,
			DiskR: avg.DiskR / n, DiskW: avg.DiskW / n}
		m.hist = append(m.hist, avg)
		if len(m.hist) > 1440 {
			m.hist = m.hist[len(m.hist)-1440:]
		}
		m.acc = m.acc[:0]
	}
}

func (m *Metrics) peakCPU() float64 {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.lastPeak
}

func (m *Metrics) loop(ctx context.Context) {
	t := time.NewTicker(5 * time.Second)
	defer t.Stop()
	m.sample()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			m.sample()
		}
	}
}

type diskUse struct {
	Mount string `json:"mount"`
	Dev   string `json:"dev"`
	FS    string `json:"fs"`
	Total uint64 `json:"total"`
	Used  uint64 `json:"used"`
	Free  uint64 `json:"free"`
}

func statfs(p string) (total, free uint64, ok bool) {
	var st syscall.Statfs_t
	if syscall.Statfs(p, &st) != nil {
		return 0, 0, false
	}
	return st.Blocks * uint64(st.Bsize), st.Bavail * uint64(st.Bsize), true
}

// disks lists the host's real file systems, one per device.
func (a *Agent) disks() []diskUse {
	p := a.host("/proc/1/mounts")
	if a.opt.HostPrefix == "" {
		p = "/proc/mounts"
	}
	b, err := os.ReadFile(p)
	if err != nil {
		return nil
	}
	real := map[string]bool{"ext4": true, "ext3": true, "xfs": true, "btrfs": true, "vfat": true, "zfs": true, "f2fs": true}
	seen := map[string]bool{}
	var out []diskUse
	for _, line := range strings.Split(string(b), "\n") {
		f := strings.Fields(line)
		if len(f) < 3 || !real[f[2]] || seen[f[0]] {
			continue
		}
		mnt := strings.ReplaceAll(f[1], `\040`, " ")
		if strings.HasPrefix(mnt, "/var/lib/docker/") || strings.HasPrefix(mnt, "/snap") {
			continue
		}
		total, free, ok := statfs(a.host(mnt))
		if !ok || total == 0 {
			continue
		}
		seen[f[0]] = true
		out = append(out, diskUse{Mount: mnt, Dev: f[0], FS: f[2], Total: total, Free: free, Used: total - free})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Mount < out[j].Mount })
	return out
}

func readTrim(p string) string {
	b, err := os.ReadFile(p)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

// cpuSpec is the host's processor as the OS sees it. On a VM the counts are
// the vCPUs the hypervisor assigned.
type cpuSpec struct {
	Model      string  `json:"model"`
	Vendor     string  `json:"vendor"`
	Logical    int     `json:"logical"`
	Physical   int     `json:"physical"`
	CacheKB    uint64  `json:"cacheKB"`
	MHz        float64 `json:"mhz"`
	MaxMHz     float64 `json:"maxMHz"`
	Hypervisor bool    `json:"hypervisor"`
}

func parseCacheKB(s string) uint64 {
	f := strings.Fields(s)
	if len(f) == 0 {
		return 0
	}
	n, err := strconv.ParseUint(f[0], 10, 64)
	if err != nil {
		return 0
	}
	if len(f) > 1 && strings.EqualFold(f[1], "MB") {
		n *= 1024
	}
	return n
}

func parseCPUInfo(b []byte) cpuSpec {
	var sp cpuSpec
	phys := map[string]bool{}
	var seenCPU bool
	var coreID, physID string
	flush := func() {
		if !seenCPU {
			return
		}
		sp.Logical++
		if coreID != "" && physID != "" {
			phys[physID+":"+coreID] = true
		}
		seenCPU, coreID, physID = false, "", ""
	}
	for _, line := range strings.Split(string(b), "\n") {
		k, v, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		k, v = strings.TrimSpace(k), strings.TrimSpace(v)
		if k == "processor" {
			flush()
			seenCPU = true
			continue
		}
		switch k {
		case "model name":
			if sp.Model == "" {
				sp.Model = v
			}
		case "vendor_id":
			if sp.Vendor == "" {
				sp.Vendor = v
			}
		case "cache size":
			if sp.CacheKB == 0 {
				sp.CacheKB = parseCacheKB(v)
			}
		case "cpu MHz":
			if m, err := strconv.ParseFloat(v, 64); err == nil && m > sp.MHz {
				sp.MHz = m
			}
		case "core id":
			coreID = v
		case "physical id":
			physID = v
		case "flags":
			if strings.Contains(" "+v+" ", " hypervisor ") {
				sp.Hypervisor = true
			}
		}
	}
	flush()
	if len(phys) > 0 {
		sp.Physical = len(phys)
	} else {
		sp.Physical = sp.Logical
	}
	return sp
}

func (a *Agent) cpuSpecs() cpuSpec {
	sp := parseCPUInfo([]byte(readTrim(a.host("/proc/cpuinfo"))))
	if sp.Logical == 0 {
		sp.Logical = runtime.NumCPU()
		sp.Physical = sp.Logical
	}
	for _, p := range []string{
		"/sys/devices/system/cpu/cpu0/cpufreq/cpuinfo_max_freq",
		"/sys/devices/system/cpu/cpu0/cpufreq/scaling_max_freq",
	} {
		if v, err := strconv.ParseFloat(readTrim(a.host(p)), 64); err == nil && v > 0 {
			sp.MaxMHz = v / 1000 // kHz -> MHz
			break
		}
	}
	if sp.MaxMHz < sp.MHz {
		sp.MaxMHz = sp.MHz
	}
	return sp
}

func (a *Agent) platformInfo() map[string]any {
	read := func(n string) string { return readTrim(a.host("/sys/class/dmi/id/" + n)) }
	vendor, product := read("sys_vendor"), read("product_name")
	bios := strings.TrimSpace(read("bios_vendor") + " " + read("bios_version"))
	if vendor == "" && product == "" && bios == "" {
		return nil
	}
	return map[string]any{"vendor": vendor, "product": product, "bios": bios}
}

func (a *Agent) blockDevices() []map[string]any {
	ents, err := os.ReadDir(a.host("/sys/block"))
	if err != nil {
		return nil
	}
	out := make([]map[string]any, 0, len(ents))
	for _, e := range ents {
		name := e.Name()
		if strings.HasPrefix(name, "loop") || strings.HasPrefix(name, "ram") || strings.HasPrefix(name, "sr") || strings.HasPrefix(name, "fd") || strings.HasPrefix(name, "md") {
			continue
		}
		base := a.host("/sys/block/" + name)
		var size uint64
		if v, err := strconv.ParseUint(readTrim(base+"/size"), 10, 64); err == nil {
			size = v * 512
		}
		model := readTrim(base + "/device/model")
		if model == "" {
			model = readTrim(base + "/device/name")
		}
		if model == "" && strings.HasPrefix(name, "dm-") {
			model = "LVM"
		}
		out = append(out, map[string]any{
			"name": name, "size": size, "model": model,
			"rotational": readTrim(base+"/queue/rotational") == "1",
			"virtual":    strings.HasPrefix(name, "dm-"),
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i]["name"].(string) < out[j]["name"].(string) })
	return out
}

func (a *Agent) netSpecs() []map[string]any {
	// /proc/net is per network namespace, so read PID 1's view of the host
	// rather than the agent's own (the agent has no network).
	p := a.host("/proc/1/net/dev")
	if a.opt.HostPrefix == "" {
		p = "/proc/net/dev"
	}
	b, err := os.ReadFile(p)
	if err != nil {
		return nil
	}
	totals := map[string][2]uint64{}
	for _, line := range strings.Split(string(b), "\n")[2:] {
		name, rest, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		f := strings.Fields(rest)
		if len(f) < 9 {
			continue
		}
		rx, _ := strconv.ParseUint(f[0], 10, 64)
		tx, _ := strconv.ParseUint(f[8], 10, 64)
		totals[strings.TrimSpace(name)] = [2]uint64{rx, tx}
	}
	ents, err := os.ReadDir(a.host("/sys/class/net"))
	if err != nil {
		return nil
	}
	out := make([]map[string]any, 0, len(ents))
	for _, e := range ents {
		name := e.Name()
		if name == "lo" || strings.HasPrefix(name, "veth") || strings.HasPrefix(name, "br-") || strings.HasPrefix(name, "docker") {
			continue
		}
		base := a.host("/sys/class/net/" + name)
		speed, _ := strconv.ParseInt(readTrim(base+"/speed"), 10, 64)
		mtu, _ := strconv.Atoi(readTrim(base + "/mtu"))
		state := readTrim(base + "/operstate")
		t := totals[name]
		out = append(out, map[string]any{"name": name, "speed": speed, "mtu": mtu, "state": state, "rx": t[0], "tx": t[1]})
	}
	sort.Slice(out, func(i, j int) bool { return out[i]["name"].(string) < out[j]["name"].(string) })
	return out
}

// procInfo counts processes and threads and reports kernel work queues.
func (a *Agent) procInfo() map[string]any {
	out := map[string]any{}
	if f := strings.Fields(readTrim(a.host("/proc/loadavg"))); len(f) >= 4 {
		if r, t, ok := strings.Cut(f[3], "/"); ok {
			out["running"], _ = strconv.Atoi(r)
			out["threads"], _ = strconv.Atoi(t)
		}
	}
	if b, err := os.ReadFile(a.host("/proc/stat")); err == nil {
		for _, line := range strings.Split(string(b), "\n") {
			k, v, ok := strings.Cut(line, " ")
			if !ok {
				continue
			}
			n, _ := strconv.ParseUint(strings.TrimSpace(v), 10, 64)
			switch k {
			case "procs_blocked":
				out["blocked"] = n
			case "processes":
				out["forks"] = n
			case "ctxt":
				out["contextSwitches"] = n
			}
		}
	}
	return out
}

func (a *Agent) hostInfo() map[string]any {
	hn, _ := os.ReadFile(a.host("/etc/hostname"))
	osName := ""
	if b, err := os.ReadFile(a.host("/etc/os-release")); err == nil {
		for _, l := range strings.Split(string(b), "\n") {
			if v, ok := strings.CutPrefix(l, "PRETTY_NAME="); ok {
				osName = strings.Trim(v, `"`)
			}
		}
	}
	kern, _ := os.ReadFile("/proc/sys/kernel/osrelease")
	up, _ := os.ReadFile("/proc/uptime")
	upSec, _ := strconv.ParseFloat(strings.Fields(string(up) + " 0")[0], 64)
	return map[string]any{
		"hostname": strings.TrimSpace(string(hn)), "os": osName, "kernel": strings.TrimSpace(string(kern)),
		"uptime": int64(upSec), "cpus": runtime.NumCPU(), "time": time.Now().Format(time.RFC3339),
		"zone": time.Now().Format("MST"), "location": time.Now().Location().String(),
		"arch": runtime.GOARCH, "bootedAt": time.Now().Unix() - int64(upSec),
		"cpuSpec": a.cpuSpecs(), "platform": a.platformInfo(),
		"blockDevices": a.blockDevices(), "nets": a.netSpecs(),
	}
}

// containerProblem reports whether a container needs attention. A clean stop
// (exit 0) is not a problem: for example, only one AI router runs at a time.
func containerProblem(x apiContainer) bool {
	if x.State == "dead" || x.State == "restarting" {
		return true
	}
	st := strings.ToLower(x.Status)
	if strings.Contains(st, "unhealthy") || strings.Contains(st, "restarting") {
		return true
	}
	if x.State == "exited" {
		return !strings.Contains(x.Status, "Exited (0)")
	}
	return false
}

func (a *Agent) registerSystem() {
	a.register(
		&Action{Name: "agent.ping", Min: wire.RoleNone, Method: "GET", Run: func(c *Call, p json.RawMessage) (any, error) {
			return "pong", nil
		}},
		&Action{Name: "system.overview", Min: wire.RoleViewer, Run: func(c *Call, p json.RawMessage) (any, error) {
			a.metrics.mu.Lock()
			now := a.metrics.now
			a.metrics.mu.Unlock()
			mem := readMem()
			load := readLoad()
			ctrs, derr := a.listContainers(c.Ctx)
			states := map[string]int{}
			var running []string
			var problems []map[string]string
			for _, x := range ctrs {
				states[x.State]++
				if x.State == "running" {
					running = append(running, x.ID)
				}
				if containerProblem(x) {
					problems = append(problems, map[string]string{"name": ctrName(x), "state": x.State, "status": x.Status})
				}
			}
			// Resource use comes from the stats the Docker page keeps warm;
			// if it has gone stale, refresh it for the next poll.
			stats.mu.Lock()
			stale := time.Since(stats.last) > 8*time.Second
			top := make([]map[string]any, 0, len(running))
			for _, x := range ctrs {
				if s, ok := stats.m[x.ID]; ok && x.State == "running" {
					item := map[string]any{"name": ctrName(x), "cpu": s.CPU, "mem": s.Mem}
					if lim, ok := stats.limits[x.ID]; ok {
						if lim.Mem > 0 {
							item["memLimit"] = lim.Mem
						}
					} else if s.MemLimit > 0 && s.MemLimit < mem.Total {
						item["memLimit"] = s.MemLimit
					}
					top = append(top, item)
				}
			}
			stats.mu.Unlock()
			if stale && len(running) > 0 {
				go a.refreshStats(running)
			}
			sort.Slice(top, func(i, j int) bool { return top[i]["mem"].(uint64) > top[j]["mem"].(uint64) })
			if len(top) > 5 {
				top = top[:5]
			}
			dockerErr := ""
			if derr != nil {
				dockerErr = derr.Error()
			}
			return map[string]any{
				"host": a.hostInfo(), "serverName": a.cfg.get().ServerName,
				"cpu": now.CPU, "load": load, "rx": now.Rx, "tx": now.Tx,
				"cpuBreakdown": map[string]float64{"user": now.User, "sys": now.Sys, "iowait": now.Iowait, "steal": now.Steal, "idle": 100 - now.CPU},
				"diskIO":       map[string]float64{"read": now.DiskR, "write": now.DiskW},
				"procs":        a.procInfo(),
				"mem": map[string]uint64{
					"total": mem.Total, "used": mem.Total - mem.Avail, "free": mem.Free, "avail": mem.Avail,
					"buffers": mem.Buffers, "cache": mem.Cached + mem.Buffers + mem.SReclaimable, "dirty": mem.Dirty,
					"swapTotal": mem.SwapTotal, "swapUsed": mem.SwapTotal - mem.SwapFree,
				},
				"disks":      a.disks(),
				"containers": map[string]any{"total": len(ctrs), "states": states, "problems": problems, "top": top, "error": dockerErr},
				"backup":     a.backups.lastSummary(),
			}, nil
		}},
		&Action{Name: "system.history", Min: wire.RoleViewer, Run: func(c *Call, p json.RawMessage) (any, error) {
			var q struct {
				Minutes int `json:"minutes"`
			}
			_ = decode(p, &q)
			if q.Minutes <= 0 || q.Minutes > 1440 {
				q.Minutes = 1440
			}
			a.metrics.mu.Lock()
			defer a.metrics.mu.Unlock()
			h := a.metrics.hist
			if len(h) > q.Minutes {
				h = h[len(h)-q.Minutes:]
			}
			return append([]Sample(nil), h...), nil
		}},
		&Action{Name: "audit.list", Min: wire.RoleAdmin, Run: func(c *Call, p json.RawMessage) (any, error) {
			var q struct {
				Q      string `json:"q"`
				Offset int    `json:"offset"`
				Limit  int    `json:"limit"`
			}
			if err := decode(p, &q); err != nil {
				return nil, err
			}
			if q.Limit <= 0 || q.Limit > 500 {
				q.Limit = 100
			}
			list, total, err := a.audit.List(q.Q, q.Offset, q.Limit)
			if err != nil {
				return nil, err
			}
			if list == nil {
				list = []AuditEntry{}
			}
			return map[string]any{"entries": list, "total": total}, nil
		}},
		&Action{Name: "audit.verify", Min: wire.RoleAdmin, Run: func(c *Call, p json.RawMessage) (any, error) {
			n, err := a.audit.Verify()
			res := map[string]any{"entries": n, "ok": err == nil, "reset": a.audit.broken}
			if err != nil {
				res["error"] = err.Error()
			}
			return res, nil
		}},
		// audit.note lets the panel write its own events (sign-ins, users) into
		// the same chain. Only the panel can reach the socket.
		&Action{Name: "audit.note", Min: wire.RoleNone, Run: func(c *Call, p json.RawMessage) (any, error) {
			var q struct {
				Action string `json:"action"`
				Target string `json:"target"`
				Result string `json:"result"`
				Detail string `json:"detail"`
			}
			if err := decode(p, &q); err != nil {
				return nil, err
			}
			if !strings.HasPrefix(q.Action, "panel.") || len(q.Action) > 64 || len(q.Target) > 200 || len(q.Result) > 32 {
				return nil, bad("catatan tidak valid")
			}
			a.audit.Append(c.Actor, q.Action, q.Target, c.IP, q.Result, q.Detail)
			return nil, nil
		}},
	)
}

// owners maps uids and gids to names from the host's passwd and group files.
type owners struct {
	dir   string
	mu    sync.Mutex
	users map[uint32]string
	grps  map[uint32]string
	at    time.Time
}

func newOwners(dir string) *owners { return &owners{dir: dir} }

func parseIDs(path string) map[uint32]string {
	m := map[uint32]string{}
	b, err := os.ReadFile(path)
	if err != nil {
		return m
	}
	for _, l := range strings.Split(string(b), "\n") {
		f := strings.Split(l, ":")
		if len(f) >= 3 {
			if id, err := strconv.ParseUint(f[2], 10, 32); err == nil {
				m[uint32(id)] = f[0]
			}
		}
	}
	return m
}

func (o *owners) names(uid, gid uint32) (string, string) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if time.Since(o.at) > 5*time.Minute {
		o.users = parseIDs(o.dir + "/passwd")
		o.grps = parseIDs(o.dir + "/group")
		o.at = time.Now()
	}
	u, ok := o.users[uid]
	if !ok {
		u = strconv.Itoa(int(uid))
	}
	g, ok := o.grps[gid]
	if !ok {
		g = strconv.Itoa(int(gid))
	}
	return u, g
}
