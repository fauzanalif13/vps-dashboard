package panel

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"vpsdash/internal/wire"
)

// ============================================================================
// Engine notifikasi: mengambil kejadian dari agent (container, backup) dan
// hostwatch (terminal, Claude Code), mencatat semuanya ke log kegiatan,
// lalu mengirimkannya lewat wa-go sesuai kategori, template, penerima, jam
// tenang, dan saklar utama. Semua pengiriman berjalan asinkron di worker.
// ============================================================================

type pollEvent struct {
	Seq    int64             `json:"seq"`
	TS     int64             `json:"ts"`
	Cat    string            `json:"cat"`
	Event  string            `json:"event"`
	Title  string            `json:"title"`
	Detail string            `json:"detail,omitempty"`
	Data   map[string]string `json:"data,omitempty"`
}

type pollProgress struct {
	Phase   string `json:"phase"`
	Section string `json:"section"`
	Item    int    `json:"item"`
	Items   int    `json:"items"`
	Current string `json:"current"`
	Detail  string `json:"detail"`
	Done    int64  `json:"done"`
	Total   int64  `json:"total"`
	Percent int    `json:"percent"`
}

type pollRunningJob struct {
	ID        string        `json:"id"`
	Name      string        `json:"name"`
	Kind      string        `json:"kind"`
	Source    string        `json:"source"`
	Paused    bool          `json:"paused"`
	Ephemeral bool          `json:"ephemeral"`
	By        string        `json:"by"`
	Started   int64         `json:"started"`
	Progress  *pollProgress `json:"progress"`
}

type pollMem struct {
	Total   uint64  `json:"total"`
	Used    uint64  `json:"used"`
	Avail   uint64  `json:"avail"`
	Percent float64 `json:"percent"`
}

type pollDisk struct {
	Mount string `json:"mount"`
	Dev   string `json:"dev"`
	FS    string `json:"fs"`
	Total uint64 `json:"total"`
	Used  uint64 `json:"used"`
	Free  uint64 `json:"free"`
}

type pollTerminal struct {
	ID           string  `json:"id"`
	PID          int     `json:"pid"`
	Kind         string  `json:"kind"`
	KindLabel    string  `json:"kind_label"`
	CWD          string  `json:"cwd"`
	Command      string  `json:"command"`
	Active       string  `json:"active"`
	Model        string  `json:"model"`
	Status       string  `json:"status"`
	Started      int64   `json:"started"`
	Elapsed      int64   `json:"elapsed"`
	CPU          float64 `json:"cpu"`
	Procs        int     `json:"procs"`
	LastActivity int64   `json:"last_activity"`
	LastSummary  string  `json:"last_summary"`
}

type pollAgentResp struct {
	Events  []pollEvent      `json:"events"`
	Latest  int64            `json:"latest"`
	Now     int64            `json:"now"`
	Server  string           `json:"server"`
	Running []pollRunningJob `json:"running"`
	Mem     pollMem          `json:"mem"`
	Load    [3]float64       `json:"load"`
	Disks   []pollDisk       `json:"disks"`
}

type pollHostResp struct {
	Now      int64          `json:"now"`
	Latest   int64          `json:"latest"`
	Events   []pollEvent    `json:"events"`
	Sessions []pollTerminal `json:"sessions"`
}

type rawNote struct {
	ID     string
	TS     int64
	Cat    string
	Event  string
	Title  string
	Detail string
	Data   map[string]string
}

type notifyLive struct {
	AgentOK   bool
	HostOK    bool
	Server    string
	Running   []pollRunningJob
	Terminals []pollTerminal
	Mem       pollMem
	Load      [3]float64
	Disks     []pollDisk
	WA        waStatusView
	Updated   int64
	LastError string
}

type progressMark struct {
	last int
}

type notifyService struct {
	s        *Server
	store    *notifyStore
	wa       *waGoClient
	hostHC   *http.Client
	hostSock string

	mu      sync.Mutex
	live    notifyLive
	sending map[string]bool
	queue   chan string
	prog    map[string]progressMark

	botMu     sync.Mutex
	botSeen   map[string]int64
	botLocks  map[string]*sync.Mutex
	botMenu   map[string]botMenuState
	termSelID string // sesi terminal aktif bersama (bot WA + AI Assistant)

	ensured  bool
	ensuring bool
	ensureAt time.Time
	ensureMu sync.Mutex

	snapMu   sync.Mutex
	snapAt   time.Time
	snapText string
}

func newNotifyService(s *Server, store *notifyStore) *notifyService {
	sock := envOr("VD_HOSTWATCH_SOCKET", "/run/vpsdash-term/notify.sock")
	d := net.Dialer{Timeout: 1500 * time.Millisecond}
	hc := &http.Client{
		Timeout: 4 * time.Second,
		Transport: &http.Transport{
			DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
				return d.DialContext(ctx, "unix", sock)
			},
			MaxIdleConns:       2,
			IdleConnTimeout:    30 * time.Second,
			DisableCompression: true,
		},
	}
	return &notifyService{
		s: s, store: store, wa: newWAClient(), hostHC: hc, hostSock: sock,
		sending: map[string]bool{}, queue: make(chan string, 256), prog: map[string]progressMark{},
		botSeen: map[string]int64{}, botLocks: map[string]*sync.Mutex{}, botMenu: map[string]botMenuState{},
	}
}

// agentCall talks to the agent outside a browser request (background engine).
func (s *Server) agentCall(ctx context.Context, action string, in, out any) error {
	var body io.Reader = http.NoBody
	if in != nil {
		b, err := json.Marshal(in)
		if err != nil {
			return err
		}
		body = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, wire.AgentBase+action, body)
	if err != nil {
		return err
	}
	req.Header.Set(wire.HActor, "notifikasi")
	req.Header.Set(wire.HRole, "admin")
	req.Header.Set(wire.HIP, "127.0.0.1")
	req.Header.Set("Content-Type", "application/json")
	resp, err := s.agent.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return err
	}
	var env struct {
		Data  json.RawMessage `json:"data"`
		Error string          `json:"error"`
	}
	if err := json.Unmarshal(b, &env); err != nil {
		return fmt.Errorf("jawaban agent tidak valid")
	}
	if resp.StatusCode != http.StatusOK {
		if env.Error != "" {
			return fmt.Errorf("%s", env.Error)
		}
		return fmt.Errorf("agent HTTP %d", resp.StatusCode)
	}
	if out != nil && len(env.Data) > 0 {
		return json.Unmarshal(env.Data, out)
	}
	return nil
}

func (n *notifyService) ensureWASession(ctx context.Context) {
	if !n.wa.configured() {
		return
	}
	n.ensureMu.Lock()
	if n.ensured || n.ensuring || time.Since(n.ensureAt) < 15*time.Second {
		n.ensureMu.Unlock()
		return
	}
	n.ensuring = true
	n.ensureAt = time.Now()
	n.ensureMu.Unlock()
	go func() {
		c, cancel := context.WithTimeout(ctx, 30*time.Second)
		defer cancel()
		err := n.wa.ensureSession(c)
		n.ensureMu.Lock()
		n.ensuring = false
		if err == nil {
			n.ensured = true
		}
		n.ensureMu.Unlock()
		if err != nil && ctx.Err() == nil {
			n.s.log.Warn("notify: wa ensureSession", "err", err)
		}
	}()
}

func (n *notifyService) loop(ctx context.Context) {
	go n.worker(ctx)
	t := time.NewTicker(5 * time.Second)
	defer t.Stop()
	n.tick(ctx)
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			n.tick(ctx)
		}
	}
}

func (n *notifyService) tick(ctx context.Context) {
	n.ensureWASession(ctx)
	n.pollWA(ctx)
	n.pollAgent(ctx)
	n.pollHost(ctx)
	n.flushPending(ctx)
	n.mu.Lock()
	n.live.Updated = time.Now().Unix()
	n.mu.Unlock()
}

func (n *notifyService) pollWA(ctx context.Context) {
	c, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	st := n.wa.statusView(c, false)
	n.mu.Lock()
	n.live.WA = st
	n.mu.Unlock()
}

func (n *notifyService) waState() string {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.live.WA.State
}

func (n *notifyService) pollAgent(ctx context.Context) {
	curA, _ := n.store.cursors()
	c, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	var resp pollAgentResp
	err := n.s.agentCall(c, "notify.poll", map[string]any{"after": curA}, &resp)
	n.mu.Lock()
	if err != nil {
		n.live.AgentOK = false
		n.live.LastError = err.Error()
		n.mu.Unlock()
		return
	}
	n.live.AgentOK = true
	if resp.Server != "" {
		n.live.Server = resp.Server
	}
	n.live.Running = resp.Running
	n.live.Mem = resp.Mem
	n.live.Load = resp.Load
	n.live.Disks = resp.Disks
	server := n.live.Server
	n.mu.Unlock()

	if curA < 0 && resp.Latest >= 0 {
		n.store.setCursors(resp.Latest, -1)
	} else if curA >= 0 {
		for _, ev := range resp.Events {
			n.ingest(rawNote{
				ID: fmt.Sprintf("a:%d", ev.Seq), TS: ev.TS, Cat: ev.Cat, Event: ev.Event,
				Title: ev.Title, Detail: ev.Detail, Data: ev.Data,
			})
		}
		n.store.setCursors(resp.Latest, -1)
	}
	n.evaluateResources(resp, server)
	n.evaluateProgress(resp.Running)
}

func (n *notifyService) pollHost(ctx context.Context) {
	_, curH := n.store.cursors()
	c, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(c, http.MethodGet, "http://hostwatch/snapshot?after="+strconv.FormatInt(curH, 10), nil)
	if err != nil {
		return
	}
	resp, err := n.hostHC.Do(req)
	if err != nil {
		n.mu.Lock()
		n.live.HostOK = false
		n.mu.Unlock()
		return
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if resp.StatusCode != 200 {
		n.mu.Lock()
		n.live.HostOK = false
		n.mu.Unlock()
		return
	}
	var snap pollHostResp
	if err := json.Unmarshal(b, &snap); err != nil {
		return
	}
	n.mu.Lock()
	n.live.HostOK = true
	n.live.Terminals = snap.Sessions
	n.mu.Unlock()
	if curH < 0 && snap.Latest >= 0 {
		n.store.setCursors(-1, snap.Latest)
	} else if curH >= 0 {
		for _, ev := range snap.Events {
			n.ingest(rawNote{
				ID: fmt.Sprintf("h:%d", ev.Seq), TS: ev.TS, Cat: ev.Cat, Event: ev.Event,
				Title: ev.Title, Detail: ev.Detail, Data: ev.Data,
			})
		}
		n.store.setCursors(-1, snap.Latest)
	}
}

func (n *notifyService) evaluateResources(resp pollAgentResp, server string) {
	st := n.store.settings()
	alerts := n.store.alertMap()
	now := time.Now().Unix()
	changed := false
	repeat := int64(st.AlertRepeatHours) * 3600

	check := func(key, jenis, target, judul string, pct float64, used, total, free uint64, threshold int, detail string) {
		if pct >= float64(threshold) {
			last := alerts[key]
			if last == 0 || now-last >= repeat {
				alerts[key] = now
				changed = true
				pctStr := strconv.Itoa(int(pct + 0.5))
				n.ingest(rawNote{
					ID: fmt.Sprintf("res:%s:%d", key, now/60), TS: now, Cat: "resource", Event: "threshold", Title: judul, Detail: detail,
					Data: map[string]string{
						"jenis": jenis, "judul": judul, "target": target, "persen": pctStr,
						"terpakai": humanSize(int64(used)), "total": humanSize(int64(total)), "sisa": humanSize(int64(free)),
						"batas": strconv.Itoa(threshold) + "%", "detail": detail,
					},
				})
			}
		} else if pct < float64(threshold-5) && alerts[key] != 0 {
			delete(alerts, key)
			changed = true
		}
	}
	if resp.Mem.Total > 0 {
		pct := resp.Mem.Percent
		judul := fmt.Sprintf("Memori hampir penuh (%d%%)", int(pct+0.5))
		detail := fmt.Sprintf("Pemakaian RAM sudah %d%% (%s dari %s). Sisa %s. Batas peringatan: %d%%.",
			int(pct+0.5), humanSize(int64(resp.Mem.Used)), humanSize(int64(resp.Mem.Total)), humanSize(int64(resp.Mem.Avail)), st.MemPercent)
		check("mem", "Memori", "RAM", judul, pct, resp.Mem.Used, resp.Mem.Total, resp.Mem.Avail, st.MemPercent, detail)
	}
	for _, d := range resp.Disks {
		if d.Total == 0 {
			continue
		}
		pct := float64(d.Used) * 100 / float64(d.Total)
		judul := fmt.Sprintf("Disk %s hampir penuh (%d%%)", d.Mount, int(pct+0.5))
		detail := fmt.Sprintf("Pemakaian disk %s sudah %d%% (sisa %s dari %s). Batas peringatan: %d%%.",
			d.Mount, int(pct+0.5), humanSize(int64(d.Free)), humanSize(int64(d.Total)), st.DiskPercent)
		check("disk:"+d.Mount, "Disk", d.Mount, judul, pct, d.Used, d.Total, d.Free, st.DiskPercent, detail)
	}
	if changed {
		n.store.setAlerts(alerts)
	}
}

func kindLabelID(k string) string {
	switch k {
	case "postgres":
		return "Postgres"
	case "files":
		return "Folder"
	case "full":
		return "Lengkap"
	case "restore":
		return "Pemulihan"
	}
	return k
}

func (n *notifyService) evaluateProgress(running []pollRunningJob) {
	seen := map[string]bool{}
	for _, j := range running {
		if j.Progress == nil {
			continue
		}
		seen[j.ID] = true
		pct := j.Progress.Percent
		if pct < 0 {
			pct = 0
		}
		if pct > 99 {
			pct = 99
		}
		mark, known := n.prog[j.ID]
		if !known {
			n.emitProgress(j, pct)
			last := 0
			for _, m := range []int{25, 50, 75} {
				if pct >= m {
					last = m
				}
			}
			n.prog[j.ID] = progressMark{last: last}
			continue
		}
		nextMark := mark.last
		for _, m := range []int{25, 50, 75} {
			if pct >= m && nextMark < m {
				nextMark = m
			}
		}
		if nextMark != mark.last {
			mark.last = nextMark
			n.prog[j.ID] = mark
			n.emitProgress(j, pct)
		}
	}
	for id := range n.prog {
		if !seen[id] {
			delete(n.prog, id)
		}
	}
}

func (n *notifyService) emitProgress(j pollRunningJob, pct int) {
	detail := j.Progress.Current
	if j.Progress.Detail != "" {
		if detail != "" {
			detail += " · "
		}
		detail += j.Progress.Detail
	}
	if j.Progress.Items > 1 {
		detail += fmt.Sprintf(" (item %d/%d)", j.Progress.Item, j.Progress.Items)
	}
	if detail == "" {
		detail = j.Source
	}
	if j.Paused {
		detail += " (dijeda)"
	}
	title := fmt.Sprintf("Progres %s %d%%", j.Name, pct)
	data := map[string]string{
		"nama": j.Name, "jenis": kindLabelID(j.Kind), "persen": strconv.Itoa(pct), "bar": progressBar(pct),
		"detail": detail, "status": "Sedang berjalan", "sumber": j.Source, "job": j.ID, "judul": title,
	}
	n.ingest(rawNote{
		ID: fmt.Sprintf("progress:%s:%d:%d", j.ID, pct, time.Now().Unix()/60), TS: time.Now().Unix(),
		Cat: "progress", Event: "milestone", Title: title, Detail: detail, Data: data,
	})
}

func inQuietHours(now time.Time, st NotifySettings) bool {
	if !st.QuietEnabled {
		return false
	}
	loc := time.Local
	if l, err := time.LoadLocation(st.Timezone); err == nil {
		loc = l
	}
	t := now.In(loc)
	cur := t.Hour()*60 + t.Minute()
	parse := func(s string) int {
		var h, m int
		fmt.Sscanf(s, "%d:%d", &h, &m)
		return h*60 + m
	}
	start, end := parse(st.QuietStart), parse(st.QuietEnd)
	if start == end {
		return false
	}
	if start < end {
		return cur >= start && cur < end
	}
	return cur >= start || cur < end
}

// ingest records one event and queues it for WhatsApp when appropriate.
func (n *notifyService) ingest(ev rawNote) {
	cat, ok := n.store.category(ev.Cat)
	if !ok {
		return
	}
	if ev.TS == 0 {
		ev.TS = time.Now().Unix()
	}
	if ev.Data == nil {
		ev.Data = map[string]string{}
	}
	st := n.store.settings()
	recipients := n.store.recipientsFor(cat.Key)

	status, note := "menunggu", ""
	switch {
	case !cat.Enabled:
		status, note = "tercatat", "kategori nonaktif"
	case !st.Enabled:
		status, note = "tercatat", "notifikasi nonaktif"
	case len(recipients) == 0:
		status, note = "tercatat", "tidak ada penerima"
	case inQuietHours(time.Now(), st):
		note = "ditunda: jam tenang"
	case n.waState() != "connected":
		note = "menunggu WhatsApp tersambung"
	}
	detail := ev.Detail
	if len([]rune(detail)) > 4000 {
		detail = string([]rune(detail)[:4000]) + "…"
	}
	entry := n.store.appendLog(NotifyLogEntry{
		TS: ev.TS, Category: ev.Cat, Event: ev.Event, Title: ev.Title, Detail: detail, Data: ev.Data,
		Status: status, Note: note,
	})
	if status == "menunggu" && note == "" {
		n.enqueue(entry.ID)
	}
}

func (n *notifyService) enqueue(id string) {
	select {
	case n.queue <- id:
	default:
		// queue full: flushPending will retry on the next tick
	}
}

func (n *notifyService) flushPending(ctx context.Context) {
	st := n.store.settings()
	if !st.Enabled || inQuietHours(time.Now(), st) {
		return
	}
	if n.waState() != "connected" {
		return
	}
	pending := n.store.pendingLogs()
	now := time.Now().Unix()
	for _, e := range pending {
		if now-e.TS > 24*3600 {
			n.store.updateLog(e.ID, func(x *NotifyLogEntry) {
				x.Status = "gagal"
				x.Note = "kedaluwarsa: menunggu lebih dari 24 jam"
			})
			continue
		}
		n.mu.Lock()
		busy := n.sending[e.ID]
		n.mu.Unlock()
		if !busy {
			n.enqueue(e.ID)
		}
	}
}

func (n *notifyService) worker(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case id := <-n.queue:
			n.deliver(ctx, id)
		}
	}
}

func (n *notifyService) deliver(ctx context.Context, id string) {
	n.mu.Lock()
	if n.sending[id] {
		n.mu.Unlock()
		return
	}
	n.sending[id] = true
	server := n.live.Server
	n.mu.Unlock()
	defer func() {
		n.mu.Lock()
		delete(n.sending, id)
		n.mu.Unlock()
	}()

	entry, ok := n.store.getLog(id)
	if !ok || entry.Status != "menunggu" {
		return
	}
	st := n.store.settings()
	if !st.Enabled {
		n.store.updateLog(id, func(x *NotifyLogEntry) { x.Note = "notifikasi nonaktif"; x.Status = "tercatat" })
		return
	}
	if inQuietHours(time.Now(), st) {
		n.store.updateLog(id, func(x *NotifyLogEntry) { x.Note = "ditunda: jam tenang" })
		return
	}
	if n.waState() != "connected" {
		n.store.updateLog(id, func(x *NotifyLogEntry) { x.Note = "menunggu WhatsApp tersambung" })
		return
	}
	cat, ok := n.store.category(entry.Category)
	if !ok || !cat.Enabled {
		n.store.updateLog(id, func(x *NotifyLogEntry) { x.Status = "tercatat"; x.Note = "kategori nonaktif" })
		return
	}
	recipients := n.store.recipientsFor(entry.Category)
	if len(recipients) == 0 {
		n.store.updateLog(id, func(x *NotifyLogEntry) { x.Status = "tercatat"; x.Note = "tidak ada penerima" })
		return
	}
	sample := categorySampleOf(entry.Category)
	known := append(append([]string(nil), sample.Vars...), "server", "waktu", "tanggal", "kategori")
	for k := range entry.Data {
		known = append(known, k)
	}
	vars := noteTimeVars(entry.TS, st.Timezone, server, cat.Name)
	for k, v := range entry.Data {
		vars[k] = v
	}
	text := renderTemplate(cat.Template, vars, known)
	if strings.TrimSpace(text) == "" {
		n.store.updateLog(id, func(x *NotifyLogEntry) { x.Status = "gagal"; x.Note = "template menghasilkan pesan kosong" })
		return
	}
	deliveries := []Delivery{}
	success, failed := 0, 0
	waiting := false
	firstErr := ""
	for i, r := range recipients {
		if i > 0 {
			select {
			case <-ctx.Done():
				return
			case <-time.After(250 * time.Millisecond):
			}
		}
		sc, cancel := context.WithTimeout(ctx, 45*time.Second)
		err := n.wa.sendText(sc, r.Target, text)
		cancel()
		d := Delivery{RecipientID: r.ID, Name: r.Name, Target: r.Target, At: time.Now().Unix()}
		if err != nil {
			d.Status = "gagal"
			d.Error = err.Error()
			if isConnectionErr(err) {
				waiting = true
			}
			failed++
			if firstErr == "" {
				firstErr = err.Error()
			}
		} else {
			d.Status = "terkirim"
			success++
		}
		deliveries = append(deliveries, d)
	}
	if waiting && success == 0 {
		n.store.updateLog(id, func(x *NotifyLogEntry) {
			x.Status = "menunggu"
			x.Note = "menunggu WhatsApp tersambung"
		})
		return
	}
	status := "terkirim"
	note := ""
	if failed > 0 && success > 0 {
		status, note = "sebagian", fmt.Sprintf("%d gagal: %s", failed, clipRunes(firstErr, 160))
	} else if success == 0 {
		status, note = "gagal", clipRunes(firstErr, 200)
	}
	n.store.updateLog(id, func(x *NotifyLogEntry) {
		x.Status = status
		x.Note = note
		x.Deliveries = deliveries
	})
}

func isConnectionErr(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "session status") || strings.Contains(msg, "tidak bisa dihubungi") ||
		strings.Contains(msg, "connection refused") || strings.Contains(msg, "no such host") ||
		strings.Contains(msg, "timeout") || strings.Contains(msg, "eof") || strings.Contains(msg, "http 502") ||
		strings.Contains(msg, "http 503")
}

func clipRunes(s string, max int) string {
	r := []rune(s)
	if len(r) > max {
		return string(r[:max]) + "…"
	}
	return s
}

// liveState returns a copy for the status API/UI.
func (n *notifyService) liveState() notifyLive {
	n.mu.Lock()
	defer n.mu.Unlock()
	cp := n.live
	cp.Running = append([]pollRunningJob(nil), n.live.Running...)
	cp.Terminals = append([]pollTerminal(nil), n.live.Terminals...)
	cp.Disks = append([]pollDisk(nil), n.live.Disks...)
	return cp
}

// currentServerName reads the server name cached from the last agent poll.
func (n *notifyService) currentServerName() string {
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.live.Server != "" {
		return n.live.Server
	}
	return "VPS"
}
