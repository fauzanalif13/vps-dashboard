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
	T    int64   `json:"t"`
	CPU  float64 `json:"cpu"`
	Mem  float64 `json:"mem"` // percent used
	Load float64 `json:"load"`
	Rx   float64 `json:"rx"` // bytes per second
	Tx   float64 `json:"tx"`
}

// Metrics reads /proc every 5 s and keeps one averaged sample per minute for
// 24 hours: about 60 KB, no metrics daemon.
type Metrics struct {
	a       *Agent
	mu      sync.Mutex
	now     Sample
	hist    []Sample
	acc     []Sample
	prevCPU [2]uint64 // idle, total
	prevNet [2]uint64
	prevAt  time.Time
}

func newMetrics(a *Agent) *Metrics { return &Metrics{a: a} }

func readCPU() (idle, total uint64) {
	b, err := os.ReadFile("/proc/stat")
	if err != nil {
		return
	}
	line, _, _ := strings.Cut(string(b), "\n")
	f := strings.Fields(line)
	for i, s := range f[1:] {
		v, _ := strconv.ParseUint(s, 10, 64)
		total += v
		if i == 3 || i == 4 { // idle + iowait
			idle += v
		}
	}
	return
}

type memInfo struct{ Total, Avail, SwapTotal, SwapFree, Cached, Buffers uint64 }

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

func (m *Metrics) sample() {
	idle, total := readCPU()
	rx, tx := m.readNet()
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
		if dTotal := total - m.prevCPU[1]; dTotal > 0 {
			s.CPU = (1 - float64(idle-m.prevCPU[0])/float64(dTotal)) * 100
		}
		if dt > 0 && rx >= m.prevNet[0] && tx >= m.prevNet[1] {
			s.Rx = float64(rx-m.prevNet[0]) / dt
			s.Tx = float64(tx-m.prevNet[1]) / dt
		}
	}
	m.prevCPU = [2]uint64{idle, total}
	m.prevNet = [2]uint64{rx, tx}
	m.prevAt = now
	m.now = s
	m.acc = append(m.acc, s)
	if len(m.acc) >= 12 {
		var avg Sample
		for _, x := range m.acc {
			avg.CPU += x.CPU
			avg.Mem += x.Mem
			avg.Load += x.Load
			avg.Rx += x.Rx
			avg.Tx += x.Tx
		}
		n := float64(len(m.acc))
		avg = Sample{T: now.Unix(), CPU: avg.CPU / n, Mem: avg.Mem / n, Load: avg.Load / n, Rx: avg.Rx / n, Tx: avg.Tx / n}
		m.hist = append(m.hist, avg)
		if len(m.hist) > 1440 {
			m.hist = m.hist[len(m.hist)-1440:]
		}
		m.acc = m.acc[:0]
	}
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
		"zone": time.Now().Format("MST"),
	}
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
			var problems []map[string]string
			for _, x := range ctrs {
				states[x.State]++
				if x.State != "running" || strings.Contains(x.Status, "unhealthy") || strings.Contains(x.Status, "Restarting") {
					problems = append(problems, map[string]string{"name": ctrName(x), "state": x.State, "status": x.Status})
				}
			}
			dockerErr := ""
			if derr != nil {
				dockerErr = derr.Error()
			}
			return map[string]any{
				"host": a.hostInfo(), "serverName": a.cfg.get().ServerName,
				"cpu": now.CPU, "load": load, "rx": now.Rx, "tx": now.Tx,
				"mem":        map[string]uint64{"total": mem.Total, "used": mem.Total - mem.Avail, "avail": mem.Avail, "swapTotal": mem.SwapTotal, "swapUsed": mem.SwapTotal - mem.SwapFree, "cache": mem.Cached + mem.Buffers},
				"disks":      a.disks(),
				"containers": map[string]any{"total": len(ctrs), "states": states, "problems": problems, "error": dockerErr},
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
