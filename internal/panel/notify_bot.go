package panel

import (
	"context"
	"crypto/hmac"
	"crypto/sha512"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode"
)

// ============================================================================
// Bot asisten WhatsApp di atas sesi wa-go: pesan masuk dari webhook wa-go
// diverifikasi HMAC, dicocokkan dengan kata kunci (gaya JELITA), lalu dijawab
// dengan data nyata dari agent/hostwatch. Hanya nomor di daftar izin yang
// dilayani; nomor lain diabaikan tanpa balasan.
// ============================================================================

type botMenuState struct{ at int64 }

type waInboundEvent struct {
	Event   string `json:"event"`
	Session string `json:"session"`
	Payload struct {
		ID        string `json:"id"`
		From      string `json:"from"`
		FromMe    bool   `json:"fromMe"`
		Body      string `json:"body"`
		Timestamp int64  `json:"timestamp"`
		Data      struct {
			PushName string `json:"pushName"`
		} `json:"_data"`
	} `json:"payload"`
}

func (s *Server) handleWAInbound(w http.ResponseWriter, r *http.Request) {
	if s.notify == nil {
		writeErr(w, 503, "notifikasi belum siap")
		return
	}
	if r.Method != http.MethodPost {
		writeErr(w, 405, "metode tidak didukung")
		return
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	if err != nil {
		writeErr(w, 400, "body tidak terbaca")
		return
	}
	secret := s.notify.wa.hookSecret()
	got := r.Header.Get("X-Webhook-Hmac")
	if secret == "" || got == "" {
		writeErr(w, 401, "tanda tangan webhook tidak ada")
		return
	}
	mac := hmac.New(sha512.New, []byte(secret))
	mac.Write(body)
	want := hex.EncodeToString(mac.Sum(nil))
	if !hmac.Equal([]byte(want), []byte(got)) {
		writeErr(w, 401, "tanda tangan webhook salah")
		return
	}
	var ev waInboundEvent
	if err := json.Unmarshal(body, &ev); err != nil {
		writeErr(w, 400, "JSON tidak valid")
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true})
	if ev.Event != "message" || ev.Payload.FromMe || strings.TrimSpace(ev.Payload.Body) == "" {
		return
	}
	from := ev.Payload.From
	if strings.Contains(from, "@g.us") || strings.Contains(from, "@newsletter") || from == "status@broadcast" {
		return
	}
	user := from
	if i := strings.IndexByte(user, '@'); i > 0 {
		user = user[:i]
	}
	phone := normalizePhoneDigits(user)
	if phone == "" {
		return
	}
	bot := s.notify.store.botConfig()
	if !bot.Enabled || !botAllowed(bot.Allow, phone) {
		return
	}
	// Deduplicate webhook retries by message id.
	msgID := ev.Payload.ID
	if msgID == "" {
		msgID = fmt.Sprintf("%s|%s", from, ev.Payload.Body)
	}
	s.notify.botMu.Lock()
	now := time.Now().Unix()
	for id, t := range s.notify.botSeen {
		if now-t > 600 {
			delete(s.notify.botSeen, id)
		}
	}
	if _, dup := s.notify.botSeen[msgID]; dup {
		s.notify.botMu.Unlock()
		return
	}
	s.notify.botSeen[msgID] = now
	s.notify.botMu.Unlock()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
		defer cancel()
		s.notify.botReply(ctx, from, phone, ev.Payload.Data.PushName, ev.Payload.Body)
	}()
}

func botAllowed(allow []string, phone string) bool {
	for _, a := range allow {
		if normalizePhoneDigits(a) == phone || a == phone {
			return true
		}
	}
	return false
}

func (n *notifyService) chatLock(chat string) *sync.Mutex {
	n.botMu.Lock()
	defer n.botMu.Unlock()
	m := n.botLocks[chat]
	if m == nil {
		m = &sync.Mutex{}
		n.botLocks[chat] = m
	}
	return m
}

func normalizeText(s string) string {
	s = strings.ToLower(s)
	var b strings.Builder
	for _, r := range s {
		if unicode.IsLetter(r) || unicode.IsDigit(r) || unicode.IsSpace(r) {
			b.WriteRune(r)
		} else {
			b.WriteByte(' ')
		}
	}
	return strings.Join(strings.Fields(b.String()), " ")
}

func hasAny(s string, words ...string) bool {
	for _, w := range words {
		if strings.Contains(s, w) {
			return true
		}
	}
	return false
}

type botContainerTop struct {
	Name     string  `json:"name"`
	CPU      float64 `json:"cpu"`
	Mem      uint64  `json:"mem"`
	MemLimit uint64  `json:"memLimit"`
}

type botOverview struct {
	Host struct {
		Hostname string `json:"hostname"`
		Uptime   int64  `json:"uptime"`
		OS       string `json:"os"`
	} `json:"host"`
	ServerName string     `json:"serverName"`
	CPU        float64    `json:"cpu"`
	Load       [3]float64 `json:"load"`
	Rx         float64    `json:"rx"`
	Tx         float64    `json:"tx"`
	Mem        struct {
		Total    uint64 `json:"total"`
		Used     uint64 `json:"used"`
		Free     uint64 `json:"free"`
		Avail    uint64 `json:"avail"`
		SwapTot  uint64 `json:"swapTotal"`
		SwapUsed uint64 `json:"swapUsed"`
	} `json:"mem"`
	Disks      []pollDisk `json:"disks"`
	Containers struct {
		Total    int            `json:"total"`
		States   map[string]int `json:"states"`
		Problems []struct {
			Name   string `json:"name"`
			State  string `json:"state"`
			Status string `json:"status"`
		} `json:"problems"`
		Top []botContainerTop `json:"top"`
	} `json:"containers"`
	Backup struct {
		Jobs  int    `json:"jobs"`
		Job   string `json:"job"`
		At    int64  `json:"at"`
		OK    bool   `json:"ok"`
		Size  int64  `json:"size"`
		Error string `json:"error"`
	} `json:"backup"`
}

func (n *notifyService) botReply(ctx context.Context, chatID, phone, pushName, body string) {
	mu := n.chatLock(chatID)
	mu.Lock()
	defer mu.Unlock()

	bot := n.store.botConfig()
	server := n.currentServerName()
	text := strings.TrimSpace(body)
	norm := normalizeText(text)
	intent := "unknown"
	reply := ""

	// Numeric menu shortcut (valid 10 minutes after a menu was shown).
	if len(norm) == 1 && norm[0] >= '1' && norm[0] <= '7' {
		n.botMu.Lock()
		st, ok := n.botMenu[chatID]
		n.botMu.Unlock()
		if ok && time.Now().Unix()-st.at < 600 {
			norm = map[string]string{"1": "status", "2": "monitoring", "3": "docker", "4": "backup", "5": "terminal", "6": "notifikasi", "7": "ringkasan claude"}[norm]
		}
	}

	menuLines := []string{
		"1. Status VPS — kondisi ringkas CPU, RAM, dan disk",
		"2. Source Monitoring — pemakaian sumber daya & container teratas",
		"3. Docker — daftar container (atau ketik \"docker <nama>\")",
		"4. Backup — progres dan ringkasan backup",
		"5. Terminal & Claude — sesi terminal yang sedang berjalan",
		"6. Notifikasi & WhatsApp — status gateway dan pengiriman",
		"7. Ringkasan Claude — ringkasan terakhir dari Claude Code",
	}
	daftar := strings.Join(menuLines, "\n") + "\n\n*Kirim langsung ke terminal:* awali pesan dengan ! (contoh: !lanjutkan pekerjaan). Pilih sesi: !#2 teks. Sesi baru: !baru claude atau !baru shell."
	fill := func(tpl string) string {
		r := strings.ReplaceAll(tpl, "{server}", server)
		r = strings.ReplaceAll(r, "{daftar}", daftar)
		loc, _ := time.LoadLocation(n.store.settings().Timezone)
		if loc == nil {
			loc = time.Local
		}
		r = strings.ReplaceAll(r, "{waktu}", time.Now().In(loc).Format("02 Jan 2006 15:04"))
		return r
	}

	rawTrim := strings.TrimSpace(text)
	lowerRaw := strings.ToLower(rawTrim)
	switch {
	case strings.HasPrefix(rawTrim, "!") || strings.HasPrefix(lowerRaw, "/term ") || strings.HasPrefix(lowerRaw, "/t "):
		intent = "terminal_forward"
		reply = n.handleTerminalForward(ctx, rawTrim, server, bot)

	case norm == "ping":
		intent = "ping"
		reply = fmt.Sprintf("pong! Asisten VPS %s aktif.", server)

	case hasAny(norm, "monitoring", "monitor", "sumber daya", "source monitoring", "resource"):
		intent = "monitoring"
		reply = n.answerMonitoring(ctx, server, true)

	case hasAny(norm, "ram", "memori", "memory", "cpu", "load", "disk", "penyimpanan", "storage", "kapasitas"):
		intent = "monitoring"
		reply = n.answerMonitoring(ctx, server, false)

	case hasAny(norm, "backup", "cadangan"):
		intent = "backup"
		reply = n.answerBackup(ctx, server)

	case hasAny(norm, "docker", "container", "kontainer"):
		intent = "docker"
		reply = n.answerDocker(ctx, server, norm)

	case hasAny(norm, "terminal", "sesi", "progres", "progress"):
		intent = "terminal"
		reply = n.answerTerminal(ctx, server)

	case hasAny(norm, "claude"):
		intent = "claude"
		reply = n.answerClaude(server)

	case hasAny(norm, "notifikasi", "notif", "whatsapp", "gateway", "penerima", "template", "kategori"):
		intent = "notifikasi"
		reply = n.answerNotify(server)

	case hasAny(norm, "status", "ringkasan", "vps", "server", "kondisi", "sehat", "health", "info"):
		intent = "status"
		reply = n.answerStatus(ctx, server)

	case norm == "menu" || norm == "bantuan" || norm == "help" || norm == "start" || norm == "?" || norm == "":
		intent = "menu"
		reply = fill(bot.Templates.Help)

	case hasAny(norm, "halo", "hai", "hi", "hello", "assalamualaikum", "selamat pagi", "selamat siang", "selamat sore", "selamat malam", "pagi", "siang", "sore", "malam"):
		intent = "sapaan"
		reply = fill(bot.Templates.Greeting)

	default:
		intent = "unknown"
		reply = fill(bot.Templates.Unknown)
	}
	if reply == "" {
		reply = fill(bot.Templates.Unknown)
	}
	// Remember that a menu was just offered, for numeric replies.
	if intent == "menu" || intent == "sapaan" || intent == "unknown" {
		n.botMu.Lock()
		n.botMenu[chatID] = botMenuState{at: time.Now().Unix()}
		n.botMu.Unlock()
	}
	if len([]rune(reply)) > 3800 {
		reply = string([]rune(reply)[:3800]) + "…"
	}
	sc, cancel := context.WithTimeout(ctx, 20*time.Second)
	err := n.wa.sendText(sc, chatID, reply)
	cancel()
	logOut := reply
	if len([]rune(logOut)) > 500 {
		logOut = string([]rune(logOut)[:500]) + "…"
	}
	entry := BotLogEntry{Chat: phone, Name: pushName, In: clipRunes(text, 500), Out: logOut, Intent: intent, OK: err == nil}
	if err != nil {
		entry.Error = clipRunes(err.Error(), 200)
	}
	n.store.appendBotLog(entry)
}

func pct1(v float64) string {
	if v >= 10 {
		return fmt.Sprintf("%.0f%%", v)
	}
	return fmt.Sprintf("%.1f%%", v)
}

func durID(sec int64) string {
	if sec < 0 {
		sec = 0
	}
	d, h, m := sec/86400, (sec%86400)/3600, (sec%3600)/60
	switch {
	case d > 0:
		return fmt.Sprintf("%d hari %d jam", d, h)
	case h > 0:
		return fmt.Sprintf("%d jam %d mnt", h, m)
	case m > 0:
		return fmt.Sprintf("%d mnt", m)
	default:
		return fmt.Sprintf("%d dtk", sec)
	}
}

func (n *notifyService) getOverview(ctx context.Context) (botOverview, error) {
	var ov botOverview
	c, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	err := n.s.agentCall(c, "system.overview", nil, &ov)
	return ov, err
}

func (n *notifyService) answerStatus(ctx context.Context, server string) string {
	ov, err := n.getOverview(ctx)
	if err != nil {
		return fmt.Sprintf("Maaf, data status VPS %s belum bisa diambil: %s", server, err.Error())
	}
	var b strings.Builder
	fmt.Fprintf(&b, "Status VPS %s sekarang:\n", server)
	fmt.Fprintf(&b, "• CPU: %s (load %.2f, %.2f, %.2f)\n", pct1(ov.CPU), ov.Load[0], ov.Load[1], ov.Load[2])
	if ov.Mem.Total > 0 {
		pct := float64(ov.Mem.Used) * 100 / float64(ov.Mem.Total)
		fmt.Fprintf(&b, "• RAM: %s dari %s (%s), tersedia %s\n", humanSize(int64(ov.Mem.Used)), humanSize(int64(ov.Mem.Total)), pct1(pct), humanSize(int64(ov.Mem.Avail)))
	}
	if len(ov.Disks) > 0 {
		d := ov.Disks[0]
		for _, x := range ov.Disks {
			if x.Mount == "/" {
				d = x
				break
			}
		}
		if d.Total > 0 {
			pct := float64(d.Used) * 100 / float64(d.Total)
			fmt.Fprintf(&b, "• Disk %s: %s terpakai (%s), sisa %s\n", d.Mount, pct1(pct), humanSize(int64(d.Used)), humanSize(int64(d.Free)))
		}
	}
	running := ov.Containers.States["running"]
	fmt.Fprintf(&b, "• Container: %d berjalan dari %d · %d bermasalah\n", running, ov.Containers.Total, len(ov.Containers.Problems))
	if len(ov.Containers.Problems) > 0 {
		names := make([]string, 0, len(ov.Containers.Problems))
		for _, p := range ov.Containers.Problems {
			names = append(names, p.Name)
		}
		fmt.Fprintf(&b, "  Perlu dicek: %s\n", strings.Join(names, ", "))
	}
	fmt.Fprintf(&b, "• Uptime: %s\n", durID(ov.Host.Uptime))
	b.WriteString("\nKetik *monitoring* untuk data sumber daya lengkap, atau *menu* untuk daftar perintah.")
	return b.String()
}

func (n *notifyService) answerMonitoring(ctx context.Context, server string, withPeak bool) string {
	ov, err := n.getOverview(ctx)
	if err != nil {
		return fmt.Sprintf("Maaf, data monitoring VPS %s belum bisa diambil: %s", server, err.Error())
	}
	var b strings.Builder
	fmt.Fprintf(&b, "Penggunaan sekarang VPS %s:\n", server)
	if ov.Mem.Total > 0 {
		pct := float64(ov.Mem.Used) * 100 / float64(ov.Mem.Total)
		fmt.Fprintf(&b, "• RAM: %s dari %s (%s) — tersedia %s\n", humanSize(int64(ov.Mem.Used)), humanSize(int64(ov.Mem.Total)), pct1(pct), humanSize(int64(ov.Mem.Avail)))
		if ov.Mem.SwapTot > 0 {
			sp := float64(ov.Mem.SwapUsed) * 100 / float64(ov.Mem.SwapTot)
			fmt.Fprintf(&b, "• Swap: %s dari %s (%s)\n", humanSize(int64(ov.Mem.SwapUsed)), humanSize(int64(ov.Mem.SwapTot)), pct1(sp))
		}
	}
	fmt.Fprintf(&b, "• CPU: %s · load %.2f / %.2f / %.2f (1/5/15 mnt)\n", pct1(ov.CPU), ov.Load[0], ov.Load[1], ov.Load[2])
	fmt.Fprintf(&b, "• Jaringan: masuk %s/s · keluar %s/s\n", humanSize(int64(ov.Rx)), humanSize(int64(ov.Tx)))
	for _, d := range ov.Disks {
		if d.Total == 0 {
			continue
		}
		pct := float64(d.Used) * 100 / float64(d.Total)
		fmt.Fprintf(&b, "• Disk %s: %s terpakai (%s dari %s, sisa %s)\n", d.Mount, pct1(pct), humanSize(int64(d.Used)), humanSize(int64(d.Total)), humanSize(int64(d.Free)))
	}
	running := ov.Containers.States["running"]
	fmt.Fprintf(&b, "• Container: %d berjalan dari %d · %d bermasalah\n", running, ov.Containers.Total, len(ov.Containers.Problems))
	if len(ov.Containers.Top) > 0 {
		top := append([]botContainerTop(nil), ov.Containers.Top...)
		sort.SliceStable(top, func(i, j int) bool { return top[i].Mem > top[j].Mem })
		parts := make([]string, 0, 3)
		for i, x := range top {
			if i >= 3 {
				break
			}
			parts = append(parts, fmt.Sprintf("%s (%s)", x.Name, humanSize(int64(x.Mem))))
		}
		if len(parts) > 0 {
			fmt.Fprintf(&b, "• Pemakai RAM terbesar: %s\n", strings.Join(parts, ", "))
		}
		sort.SliceStable(top, func(i, j int) bool { return top[i].CPU > top[j].CPU })
		parts = parts[:0]
		for i, x := range top {
			if i >= 3 || x.CPU <= 0 {
				break
			}
			parts = append(parts, fmt.Sprintf("%s (%s)", x.Name, pct1(x.CPU)))
		}
		if len(parts) > 0 {
			fmt.Fprintf(&b, "• Pemakai CPU terbesar: %s\n", strings.Join(parts, ", "))
		}
	}
	if ov.Backup.Job != "" {
		st := "berhasil"
		if !ov.Backup.OK {
			st = "gagal"
		}
		fmt.Fprintf(&b, "• Backup terakhir: %s — %s (%s)\n", ov.Backup.Job, st, humanSize(ov.Backup.Size))
	}
	if withPeak {
		var hist []struct {
			CPU float64 `json:"cpu"`
			Mem float64 `json:"mem"`
		}
		c, cancel := context.WithTimeout(ctx, 8*time.Second)
		err := n.s.agentCall(c, "system.history", map[string]any{"minutes": 1440}, &hist)
		cancel()
		if err == nil && len(hist) > 0 {
			var maxCPU, maxMem float64
			for _, h := range hist {
				if h.CPU > maxCPU {
					maxCPU = h.CPU
				}
				if h.Mem > maxMem {
					maxMem = h.Mem
				}
			}
			fmt.Fprintf(&b, "• Puncak 24 jam: CPU %s · RAM %s\n", pct1(maxCPU), pct1(maxMem))
		}
	}
	fmt.Fprintf(&b, "• Uptime: %s\n", durID(ov.Host.Uptime))
	return b.String()
}

type botDockerItem struct {
	Name     string   `json:"name"`
	Image    string   `json:"image"`
	State    string   `json:"state"`
	Status   string   `json:"status"`
	Project  string   `json:"project"`
	CPU      float64  `json:"cpu"`
	Mem      uint64   `json:"mem"`
	MemLimit uint64   `json:"memLimit"`
	Ports    []string `json:"ports"`
}

func (n *notifyService) answerDocker(ctx context.Context, server, norm string) string {
	c, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	var list []botDockerItem
	if err := n.s.agentCall(c, "docker.list", nil, &list); err != nil {
		return fmt.Sprintf("Maaf, daftar container belum bisa diambil: %s", err.Error())
	}
	// Detail one container when its name appears in the message.
	for _, x := range list {
		if strings.Contains(norm, strings.ToLower(x.Name)) {
			var b strings.Builder
			fmt.Fprintf(&b, "Container %s (%s):\n", x.Name, x.Project)
			fmt.Fprintf(&b, "• Status: %s\n", x.Status)
			fmt.Fprintf(&b, "• Image: %s\n", x.Image)
			if x.State == "running" {
				fmt.Fprintf(&b, "• CPU: %s · Memori: %s\n", pct1(x.CPU), humanSize(int64(x.Mem)))
			}
			if len(x.Ports) > 0 {
				fmt.Fprintf(&b, "• Port: %s\n", strings.Join(x.Ports, ", "))
			}
			return b.String()
		}
	}
	running, stopped, problems := 0, 0, 0
	for _, x := range list {
		if x.State == "running" {
			running++
			if strings.Contains(strings.ToLower(x.Status), "unhealthy") {
				problems++
			}
		} else if x.State != "paused" && x.State != "restarting" {
			stopped++
		} else {
			problems++
		}
	}
	var b strings.Builder
	fmt.Fprintf(&b, "Container di VPS %s: %d berjalan, %d berhenti, %d bermasalah.\n", server, running, stopped, problems)
	for _, x := range list {
		if x.State == "running" {
			fmt.Fprintf(&b, "• %s — %s · RAM %s · CPU %s\n", x.Name, x.State, humanSize(int64(x.Mem)), pct1(x.CPU))
		} else {
			fmt.Fprintf(&b, "• %s — %s (%s)\n", x.Name, x.State, x.Status)
		}
	}
	b.WriteString("\nKetik *docker <nama>* untuk detail satu container.")
	return b.String()
}

type botBackupState struct {
	Running   bool          `json:"running"`
	Name      string        `json:"name"`
	Kind      string        `json:"kind"`
	LastStart int64         `json:"lastStart"`
	LastEnd   int64         `json:"lastEnd"`
	LastOK    bool          `json:"lastOk"`
	LastError string        `json:"lastError"`
	LastSize  int64         `json:"lastSize"`
	LastFile  string        `json:"lastFile"`
	Progress  *pollProgress `json:"progress"`
}

type botBackupLast struct {
	Name string
	At   int64
	OK   bool
	Size int64
	Err  string
}

func (n *notifyService) answerBackup(ctx context.Context, server string) string {
	c, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	var data struct {
		Dir  string `json:"dir"`
		Free uint64 `json:"free"`
		Jobs []struct {
			ID       string `json:"id"`
			Name     string `json:"name"`
			Kind     string `json:"kind"`
			Schedule string `json:"schedule"`
			Time     string `json:"time"`
		} `json:"jobs"`
		State map[string]botBackupState `json:"state"`
		Files []any                     `json:"files"`
	}
	if err := n.s.agentCall(c, "backups.list", nil, &data); err != nil {
		return fmt.Sprintf("Maaf, data backup belum bisa diambil: %s", err.Error())
	}
	var b strings.Builder
	fmt.Fprintf(&b, "Backup di VPS %s:\n", server)
	fmt.Fprintf(&b, "• Jadwal: %d · file tersimpan: %d\n", len(data.Jobs), len(data.Files))
	var running []string
	var last *botBackupLast
	for _, s := range data.State {
		if s.Running {
			pct := 0
			detail := ""
			if s.Progress != nil {
				pct = s.Progress.Percent
				if s.Progress.Current != "" {
					detail = s.Progress.Current
				} else if s.Progress.Detail != "" {
					detail = s.Progress.Detail
				}
			}
			line := fmt.Sprintf("%s — %d%%", s.Name, pct)
			if detail != "" {
				line += " (" + detail + ")"
			}
			running = append(running, line)
		}
		if s.LastEnd > 0 && (last == nil || s.LastEnd > last.At) {
			last = &botBackupLast{Name: s.Name, At: s.LastEnd, OK: s.LastOK, Size: s.LastSize, Err: s.LastError}
		}
	}
	if len(running) > 0 {
		fmt.Fprintf(&b, "• Sedang berjalan: %s\n", strings.Join(running, "; "))
	} else {
		b.WriteString("• Sedang berjalan: tidak ada\n")
	}
	if last != nil {
		status := "berhasil"
		if !last.OK {
			status = "gagal: " + clipRunes(last.Err, 120)
		}
		fmt.Fprintf(&b, "• Terakhir: %s — %s (%s) %s\n", last.Name, status, humanSize(last.Size), time.Unix(last.At, 0).Format("02 Jan 15:04"))
	}
	if data.Dir != "" {
		fmt.Fprintf(&b, "• Folder: %s · sisa disk %s\n", data.Dir, humanSize(int64(data.Free)))
	}
	return b.String()
}

type termView struct {
	sess termSessionInfo
	kind string // claude | shell (detected from the live process when possible)
	hw   *pollTerminal
}

func (n *notifyService) termViews(ctx context.Context) ([]termView, error) {
	c, cancel := context.WithTimeout(ctx, 6*time.Second)
	sessions, err := n.listTermSessions(c)
	cancel()
	if err != nil {
		return nil, err
	}
	live := n.liveState().Terminals
	used := map[int]bool{}
	var out []termView
	for _, s := range sessions {
		if !s.Alive {
			continue
		}
		v := termView{sess: s, kind: s.Kind}
		best, bestDiff := -1, int64(6)
		for hi, hw := range live {
			if used[hi] {
				continue
			}
			diff := hw.Started - s.Started/1000
			if diff < 0 {
				diff = -diff
			}
			if diff <= bestDiff {
				best, bestDiff = hi, diff
			}
		}
		if best >= 0 {
			used[best] = true
			hw := live[best]
			v.hw = &hw
			if hw.Kind != "" {
				v.kind = hw.Kind
			}
		}
		out = append(out, v)
	}
	return out, nil
}

func kindLabelBot(kind string) string {
	if kind == "claude" {
		return "Claude Code"
	}
	return "Shell"
}

func (n *notifyService) answerTerminal(ctx context.Context, server string) string {
	views, err := n.termViews(ctx)
	var b strings.Builder
	if err == nil && len(views) > 0 {
		fmt.Fprintf(&b, "Sesi terminal aktif di VPS %s (%d):\n", server, len(views))
		for i, v := range views {
			fmt.Fprintf(&b, "%d) %s — %s\n", i+1, kindLabelBot(v.kind), v.sess.Title)
			if v.hw != nil {
				hw := v.hw
				cmd := hw.Active
				if cmd == "" {
					cmd = hw.Command
				}
				if hw.CWD != "" {
					fmt.Fprintf(&b, "   Lokasi: %s\n", hw.CWD)
				}
				if cmd != "" {
					fmt.Fprintf(&b, "   Perintah: %s\n", cmd)
				}
				fmt.Fprintf(&b, "   Status: %s · %s · CPU %s\n", hw.Status, durID(hw.Elapsed), pct1(hw.CPU))
				if hw.LastSummary != "" {
					fmt.Fprintf(&b, "   Cuplikan: %s\n", clipRunes(strings.ReplaceAll(hw.LastSummary, "\n", " "), 150))
				}
			}
		}
		b.WriteString("\nKirim pesan ke terminal: *!teks* (otomatis ke Claude Code terbaru) atau *!#2 teks* untuk sesi nomor 2. Sesi baru: *!baru claude* / *!baru shell*.")
		return b.String()
	}
	if err == nil {
		fmt.Fprintf(&b, "Tidak ada sesi terminal aktif di VPS %s. Buat sesi baru lewat chat: !baru claude atau !baru shell.", server)
		return b.String()
	}
	// Terminal service unavailable: fall back to the hostwatch process view.
	live := n.liveState()
	if len(live.Terminals) == 0 {
		fmt.Fprintf(&b, "Tidak ada sesi terminal yang sedang berjalan di VPS %s.", server)
		return b.String()
	}
	fmt.Fprintf(&b, "Sesi terminal aktif di VPS %s (%d):\n", server, len(live.Terminals))
	for i, s := range live.Terminals {
		cmd := s.Active
		if cmd == "" {
			cmd = s.Command
		}
		fmt.Fprintf(&b, "%d) %s — %s\n", i+1, s.KindLabel, s.CWD)
		if cmd != "" {
			fmt.Fprintf(&b, "   Perintah: %s\n", cmd)
		}
		fmt.Fprintf(&b, "   Status: %s · %s · CPU %s\n", s.Status, durID(s.Elapsed), pct1(s.CPU))
	}
	return b.String()
}

func replaceNoteVars(tpl string, vars map[string]string) string {
	return reNoteVar.ReplaceAllStringFunc(tpl, func(s string) string {
		if v, ok := vars[s[1:len(s)-1]]; ok {
			return v
		}
		return s
	})
}

// handleTerminalForward implements "!pesan" / "!#n pesan" / "!baru claude|shell".
func (n *notifyService) handleTerminalForward(ctx context.Context, raw, server string, bot BotConfig) string {
	body := raw
	if strings.HasPrefix(body, "!") {
		body = strings.TrimSpace(body[1:])
	} else if i := strings.IndexByte(body, ' '); i > 0 {
		body = strings.TrimSpace(body[i+1:])
	} else {
		body = ""
	}
	if body == "" {
		return "Format: *!pesan* untuk mengirim langsung ke terminal, *!#2 pesan* untuk sesi nomor 2, *!baru claude* / *!baru shell* untuk membuat sesi baru.\nKetik *terminal* untuk melihat daftar sesi."
	}
	lower := strings.ToLower(body)
	for _, prefix := range []string{"baru ", "new "} {
		if strings.HasPrefix(lower, prefix) {
			rest := strings.TrimSpace(body[len(prefix):])
			kind := "claude"
			title := ""
			fields := strings.Fields(rest)
			if len(fields) > 0 {
				if fields[0] == "shell" || fields[0] == "claude" {
					kind = fields[0]
					title = strings.TrimSpace(rest[len(fields[0]):])
				} else {
					title = rest
				}
			}
			label := kindLabelBot(kind)
			if title == "" {
				title = "WA: " + label
			}
			c, cancel := context.WithTimeout(ctx, 8*time.Second)
			sess, err := n.createTermSession(c, kind, title)
			cancel()
			if err != nil {
				return "Gagal membuat sesi terminal baru: " + err.Error()
			}
			return fmt.Sprintf("Sesi %s baru dibuat (id %s).\nKirim pesan dengan *!teks* atau *!#nomor teks* untuk mulai berinteraksi.", label, sess.ID[:min(8, len(sess.ID))])
		}
	}
	targetIdx := 0
	if strings.HasPrefix(body, "#") {
		rest := body[1:]
		i := 0
		for i < len(rest) && rest[i] >= '0' && rest[i] <= '9' {
			i++
		}
		if i > 0 {
			targetIdx, _ = parseSmallInt(rest[:i])
			body = strings.TrimSpace(rest[i:])
		}
	}
	if body == "" {
		return "Tulis pesan setelah penanda sesi. Contoh: !#1 lanjutkan."
	}
	views, err := n.termViews(ctx)
	if err != nil {
		return "Tidak bisa membaca sesi terminal: " + err.Error()
	}
	if len(views) == 0 {
		return "Tidak ada sesi terminal aktif. Buat sesi baru dengan *!baru claude* atau *!baru shell*."
	}
	var target *termView
	if targetIdx > 0 {
		if targetIdx > len(views) {
			return fmt.Sprintf("Sesi #%d tidak ada. Saat ini ada %d sesi aktif; ketik *terminal* untuk daftar.", targetIdx, len(views))
		}
		target = &views[targetIdx-1]
	} else {
		for i := len(views) - 1; i >= 0; i-- {
			if views[i].kind == "claude" {
				target = &views[i]
				break
			}
		}
		if target == nil {
			target = &views[len(views)-1]
		}
	}
	c2, cancel2 := context.WithTimeout(ctx, 10*time.Second)
	err = n.sendTermInput(c2, target.sess.ID, body)
	cancel2()
	if err != nil {
		return "Gagal mengirim pesan ke terminal: " + err.Error()
	}
	loc, _ := time.LoadLocation(n.store.settings().Timezone)
	if loc == nil {
		loc = time.Local
	}
	tpl := bot.Templates.Forward
	if strings.TrimSpace(tpl) == "" {
		tpl = defaultBotTemplates.Forward
	}
	return replaceNoteVars(tpl, map[string]string{
		"server": server, "jenis": kindLabelBot(target.kind), "judul": target.sess.Title,
		"pesan": clipRunes(body, 500), "waktu": time.Now().In(loc).Format("02 Jan 2006 15:04"),
		"sesi": target.sess.ID, "id": target.sess.ID,
	})
}

func parseSmallInt(s string) (int, error) {
	v := 0
	for _, r := range s {
		if r < '0' || r > '9' {
			return 0, fmt.Errorf("bukan angka")
		}
		v = v*10 + int(r-'0')
		if v > 1000 {
			return 0, fmt.Errorf("terlalu besar")
		}
	}
	return v, nil
}

func (n *notifyService) answerClaude(server string) string {
	entries, _ := n.store.logEntries("claude", "", 0, 30)
	for _, e := range entries {
		if e.Event == "summary" && e.Data != nil && strings.TrimSpace(e.Data["ringkasan"]) != "" {
			proj := e.Data["proyek"]
			if proj == "" {
				proj = "VPS"
			}
			var b strings.Builder
			fmt.Fprintf(&b, "*Ringkasan Claude Code terakhir* (%s)\n", server)
			fmt.Fprintf(&b, "Proyek: %s\n", proj)
			fmt.Fprintf(&b, "Waktu: %s\n\n", time.Unix(e.TS, 0).Format("02 Jan 2006 15:04"))
			b.WriteString(e.Data["ringkasan"])
			return b.String()
		}
	}
	// Fallback to the live transcript preview of an active Claude session.
	for _, s := range n.liveState().Terminals {
		if s.Kind == "claude" && s.LastSummary != "" {
			return fmt.Sprintf("*Cuplikan Claude Code terakhir* (%s)\nProyek: %s\n\n%s", server, s.CWD, s.LastSummary)
		}
	}
	return fmt.Sprintf("Belum ada ringkasan Claude Code yang tercatat di VPS %s.", server)
}

func (n *notifyService) answerNotify(server string) string {
	st := n.store.settings()
	cats := n.store.categories()
	activeCats := 0
	for _, c := range cats {
		if c.Enabled {
			activeCats++
		}
	}
	recs := n.store.recipients()
	activeRecs := 0
	for _, r := range recs {
		if r.Enabled {
			activeRecs++
		}
	}
	var logged, sent, failed, pending int
	today := time.Now().Truncate(24 * time.Hour).Unix()
	for _, e := range n.allLog(1000) {
		if e.TS >= today {
			logged++
			switch e.Status {
			case "terkirim", "sebagian":
				sent++
			case "gagal":
				failed++
			case "menunggu":
				pending++
			}
		}
	}
	live := n.liveState()
	var b strings.Builder
	fmt.Fprintf(&b, "Notifikasi di VPS %s:\n", server)
	if st.Enabled {
		b.WriteString("• Status: aktif\n")
	} else {
		b.WriteString("• Status: nonaktif\n")
	}
	fmt.Fprintf(&b, "• Kategori aktif: %d dari %d\n", activeCats, len(cats))
	fmt.Fprintf(&b, "• Penerima aktif: %d dari %d\n", activeRecs, len(recs))
	fmt.Fprintf(&b, "• Hari ini: %d tercatat · %d terkirim · %d gagal · %d menunggu\n", logged, sent, failed, pending)
	if st.QuietEnabled {
		fmt.Fprintf(&b, "• Jam tenang: %s–%s %s\n", st.QuietStart, st.QuietEnd, st.Timezone)
	} else {
		b.WriteString("• Jam tenang: nonaktif\n")
	}
	switch live.WA.State {
	case "connected":
		phone := live.WA.Phone
		if phone == "" {
			phone = "?"
		}
		fmt.Fprintf(&b, "• WhatsApp: tersambung (+%s)\n", phone)
	case "disabled":
		b.WriteString("• WhatsApp: gateway belum dikonfigurasi\n")
	default:
		fmt.Fprintf(&b, "• WhatsApp: %s\n", live.WA.State)
	}
	return b.String()
}

func (n *notifyService) allLog(limit int) []NotifyLogEntry {
	entries, _ := n.store.logEntries("", "", 0, limit)
	return entries
}
