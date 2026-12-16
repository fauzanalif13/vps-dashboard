package hostwatch

import (
	"bytes"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

type procInfo struct {
	pid     int
	comm    string
	state   byte
	ppid    int
	pgrp    int
	sid     int
	tty     int
	utime   uint64
	stime   uint64
	start   uint64
	rssPage int64
}

func readProcStat(pid int) (*procInfo, bool) {
	b, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
	if err != nil {
		return nil, false
	}
	i := bytes.LastIndexByte(b, ')')
	if i < 0 || i+2 >= len(b) {
		return nil, false
	}
	commStart := bytes.IndexByte(b, '(')
	comm := ""
	if commStart >= 0 && commStart < i {
		comm = string(b[commStart+1 : i])
	}
	f := strings.Fields(string(b[i+2:]))
	if len(f) < 22 {
		return nil, false
	}
	atoi := func(s string) int { n, _ := strconv.Atoi(s); return n }
	atou := func(s string) uint64 { n, _ := strconv.ParseUint(s, 10, 64); return n }
	p := &procInfo{pid: pid, comm: comm}
	if len(f[0]) > 0 {
		p.state = f[0][0]
	}
	p.ppid = atoi(f[1])
	p.pgrp = atoi(f[2])
	p.sid = atoi(f[3])
	p.tty = atoi(f[4])
	p.utime = atou(f[11])
	p.stime = atou(f[12])
	p.start = atou(f[19])
	p.rssPage = int64(atoi(f[21]))
	return p, true
}

func procHasEnv(pid int, want string) bool {
	b, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/environ")
	if err != nil {
		return false
	}
	for _, kv := range bytes.Split(b, []byte{0}) {
		if string(kv) == want {
			return true
		}
	}
	return false
}

func procCmdline(pid int) []string {
	b, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/cmdline")
	if err != nil || len(b) == 0 {
		return nil
	}
	parts := bytes.Split(b, []byte{0})
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if len(p) == 0 {
			continue
		}
		out = append(out, string(p))
	}
	return out
}

func cmdString(args []string) string {
	if len(args) == 0 {
		return ""
	}
	s := strings.Join(args, " ")
	// For `bash -c "<long>"` show the inner command instead of the wrapper.
	if len(args) >= 3 && (filepath.Base(args[0]) == "bash" || filepath.Base(args[0]) == "sh") {
		for i := 1; i < len(args)-1; i++ {
			if args[i] == "-c" || args[i] == "-lc" {
				s = args[i+1]
				break
			}
		}
	}
	s = strings.Join(strings.Fields(s), " ")
	if rs := []rune(s); len(rs) > 140 {
		s = string(rs[:140]) + "…"
	}
	return s
}

func procCWD(pid int) string {
	p, err := os.Readlink("/proc/" + strconv.Itoa(pid) + "/cwd")
	if err != nil {
		return ""
	}
	return p
}

func bootTime() int64 {
	b, err := os.ReadFile("/proc/uptime")
	if err != nil {
		return 0
	}
	f := strings.Fields(string(b))
	if len(f) == 0 {
		return 0
	}
	up, _ := strconv.ParseFloat(f[0], 64)
	return time.Now().Unix() - int64(up)
}

const clockTicks = 100.0

// scan reads /proc and refreshes the session list. When announce is true,
// terminal.start / terminal.exit events are emitted for changes.
func (w *watcher) scan(announce bool) {
	w.scanMu.Lock()
	defer w.scanMu.Unlock()
	now := time.Now()
	boot := bootTime()

	ents, err := os.ReadDir("/proc")
	if err != nil {
		return
	}
	procs := map[int]*procInfo{}
	for _, e := range ents {
		if !e.IsDir() {
			continue
		}
		pid, err := strconv.Atoi(e.Name())
		if err != nil || pid <= 0 {
			continue
		}
		if p, ok := readProcStat(pid); ok {
			procs[pid] = p
		}
	}

	// Root processes of terminal sessions: session leader with a tty and the
	// marker environment variable set by vpsdash-term.
	var roots []*procInfo
	for _, p := range procs {
		if p.sid != p.pid || p.tty == 0 || p.state == 'Z' {
			continue
		}
		if procHasEnv(p.pid, "VPSDASH_TERM=1") {
			roots = append(roots, p)
		}
	}
	sort.Slice(roots, func(i, j int) bool { return roots[i].pid < roots[j].pid })

	type groupProc struct {
		p    *procInfo
		args []string
	}
	groups := map[int][]groupProc{}
	for _, p := range procs {
		groups[p.sid] = append(groups[p.sid], groupProc{p: p})
	}
	for sid, g := range groups {
		for i := range g {
			g[i].args = procCmdline(g[i].p.pid)
		}
		groups[sid] = g
	}

	isShell := func(p *procInfo) bool {
		switch p.comm {
		case "bash", "sh", "dash", "zsh", "fish", "ash":
			return true
		}
		return false
	}
	isClaude := func(g groupProc) bool {
		if g.p.comm == "claude" {
			return true
		}
		if len(g.args) > 0 && filepath.Base(g.args[0]) == "claude" {
			return true
		}
		return false
	}

	elapsedSec := 0.0
	if !w.lastScan.IsZero() {
		elapsedSec = now.Sub(w.lastScan).Seconds()
	}
	w.lastScan = now

	next := make([]TerminalSession, 0, len(roots))
	seenMap := map[int]TerminalSession{}
	for _, root := range roots {
		g := groups[root.pid]
		if len(g) == 0 {
			continue
		}
		var claudeProc *groupProc
		for i := range g {
			if isClaude(g[i]) && g[i].p.pid != root.pid {
				claudeProc = &g[i]
				break
			}
		}
		kind, kindLabel := "shell", "Shell"
		mainPID := root.pid
		var mainArgs []string
		for _, x := range g {
			if x.p.pid == mainPID {
				mainArgs = x.args
				break
			}
		}
		if claudeProc != nil {
			kind, kindLabel = "claude", "Claude Code"
			mainPID = claudeProc.p.pid
			mainArgs = claudeProc.args
		}
		cwd := procCWD(mainPID)
		if cwd == "" {
			cwd = procCWD(root.pid)
		}
		// Build children maps for active command detection.
		children := map[int][]groupProc{}
		for _, x := range g {
			children[x.p.ppid] = append(children[x.p.ppid], x)
		}
		active := ""
		if kind == "claude" {
			// deepest non-shell descendant of claude, or the direct child shell command
			var cand []groupProc
			queue := append([]groupProc(nil), children[mainPID]...)
			for len(queue) > 0 {
				x := queue[0]
				queue = queue[1:]
				if x.p.pid != mainPID {
					cand = append(cand, x)
					queue = append(queue, children[x.p.pid]...)
				}
			}
			// prefer a leaf-ish command that is not just a shell wrapper
			var best *groupProc
			for i := range cand {
				if isShell(cand[i].p) && len(children[cand[i].p.pid]) > 0 {
					continue
				}
				if cmdString(cand[i].args) != "" {
					best = &cand[i]
				}
			}
			if best == nil {
				for i := range cand {
					if cmdString(cand[i].args) != "" {
						best = &cand[i]
						break
					}
				}
			}
			if best != nil {
				active = cmdString(best.args)
			}
		} else {
			var best *groupProc
			for i := range g {
				if g[i].p.pid == root.pid || g[i].p.state == 'Z' {
					continue
				}
				if isShell(g[i].p) && len(children[g[i].p.pid]) > 0 {
					continue
				}
				if cmdString(g[i].args) != "" {
					best = &g[i]
				}
			}
			if best != nil {
				active = cmdString(best.args)
			}
		}
		command := cmdString(mainArgs)
		model := ""
		for i := 0; i < len(mainArgs)-1; i++ {
			if mainArgs[i] == "--model" {
				model = mainArgs[i+1]
			} else if strings.HasPrefix(mainArgs[i], "--model=") {
				model = strings.TrimPrefix(mainArgs[i], "--model=")
			}
		}
		// CPU over the last scan interval.
		var ticks uint64
		for _, x := range g {
			if x.p.state != 'Z' {
				ticks += x.p.utime + x.p.stime
			}
		}
		cpu := 0.0
		prev, had := w.prevCPU[root.pid]
		if had && elapsedSec > 0 && ticks >= prev {
			cpu = float64(ticks-prev) / clockTicks / elapsedSec * 100
			if cpu > 100*float64(len(g)+1) {
				cpu = 0
			}
		}
		w.prevCPU[root.pid] = ticks
		started := boot + int64(float64(root.start)/clockTicks)

		lastActivity := int64(0)
		lastSummary := ""
		if kind == "claude" && cwd != "" {
			lastActivity, lastSummary = w.claudeActivity(cwd)
		}
		busy := (had && ticks > prev) || (lastActivity > 0 && now.Unix()-lastActivity < 30)
		status := "menunggu"
		if busy {
			status = "aktif"
		}
		s := TerminalSession{
			ID: "pid:" + strconv.Itoa(root.pid), PID: root.pid, Kind: kind, KindLabel: kindLabel,
			CWD: cwd, Command: command, Active: active, Model: model, Status: status,
			Started: started, Elapsed: int64(now.Sub(time.Unix(started, 0)).Seconds()),
			CPU: cpu, Procs: len(g), LastActivity: lastActivity, LastSummary: lastSummary,
		}
		next = append(next, s)
		seenMap[root.pid] = s
	}

	w.mu.Lock()
	old := w.seen
	w.seen = seenMap
	w.sessions = next
	w.mu.Unlock()

	if !announce {
		return
	}
	for pid, s := range seenMap {
		if _, had := old[pid]; !had {
			cmd := s.Active
			if cmd == "" {
				cmd = s.Command
			}
			if cmd == "" {
				cmd = s.KindLabel
			}
			detail := s.CWD
			if detail != "" && cmd != "" {
				detail += " · " + cmd
			} else if cmd != "" {
				detail = cmd
			}
			title := "Sesi " + s.KindLabel + " dimulai"
			w.events.emit("terminal", "start", title, detail, map[string]string{
				"sesi": "#" + strconv.Itoa(pid), "jenis": s.KindLabel, "perintah": cmd,
				"lokasi": s.CWD, "pid": strconv.Itoa(pid), "judul": title, "detail": detail,
			})
		}
	}
	for pid, s := range old {
		if _, still := seenMap[pid]; !still {
			dur := humanDuration(now.Unix() - s.Started)
			title := "Sesi " + s.KindLabel + " selesai"
			detail := humanDuration(now.Unix() - s.Started)
			if s.CWD != "" {
				detail = s.CWD + " · " + dur
			}
			w.events.emit("terminal", "exit", title, detail, map[string]string{
				"sesi": "#" + strconv.Itoa(pid), "jenis": s.KindLabel, "perintah": s.Active,
				"lokasi": s.CWD, "pid": strconv.Itoa(pid), "durasi": dur, "judul": title, "detail": detail,
			})
		}
	}
	// Forget CPU counters of ended sessions.
	for pid := range w.prevCPU {
		if _, ok := seenMap[pid]; !ok {
			delete(w.prevCPU, pid)
		}
	}
}
