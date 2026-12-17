package panel

import (
	"context"
	"fmt"
	"regexp"
	"strings"
	"time"
)

// ============================================================================
// Mesin perintah terminal bersama untuk bot Notifikasi WhatsApp dan AI
// Assistant (halaman web maupun WA). Semua pesan berawalan "!" diparse di
// sini sehingga aturan dan pilihan terminal aktif selalu sinkron:
//
//   !all          -> lihat semua sesi & nomornya
//   !s 2          -> pilih sesi nomor 2 sebagai terminal aktif
//   !s 2 "pesan"  -> pilih sesi nomor 2 lalu langsung kirim pesan
//   !"pesan"      -> kirim pesan ke terminal aktif
//   !c            -> buat terminal Claude baru (langsung dipilih)
//   !c "pesan"    -> buat terminal Claude baru lalu langsung jalankan pesan
//   !b            -> buat terminal bash baru (langsung dipilih)
//   !b "perintah" -> buat terminal bash baru lalu langsung jalankan perintah
//   !close 2      -> tutup/hentikan sesi terminal nomor 2
//
// Isi pesan wajib dibungkus tanda kutip ganda agar bisa dibedakan dari token
// perintah. Sintaks lama (!c -2, !#2 teks, !baru claude|shell) tetap diterima
// demi kompatibilitas. Jika tidak ada sesi terminal terbuka, balasannya:
// "Belum ada sesi terminal terbuka."
// ============================================================================

const (
	termNoSessionMsg = "Belum ada sesi terminal terbuka. Buat sesi baru dengan *!c \"pesan\"* (Claude Code) atau *!b \"perintah\"* (bash), lalu cek dengan *!all*."
	termCmdHelpMsg   = "Format perintah terminal (khusus WhatsApp):\n" +
		"• *!all* — lihat semua sesi & nomornya\n" +
		"• *!s 2* — pilih sesi nomor 2 sebagai terminal aktif (lanjutkan sesi lama)\n" +
		"• *!s 2 \"pesan\"* — pilih sesi nomor 2 lalu langsung kirim pesan\n" +
		"• *!\"pesan\"* — kirim pesan ke terminal aktif\n" +
		"• *!c \"pesan\"* — buat sesi Claude baru lalu langsung jalankan pesan\n" +
		"• *!b \"perintah\"* — buat sesi bash baru lalu langsung jalankan perintah\n" +
		"• *!c* / *!b* — buat sesi baru tanpa pesan\n" +
		"• *!close 2* — tutup/hentikan sesi terminal nomor 2\n" +
		"Isi pesan wajib dibungkus tanda kutip ganda."
)

// termTutorialText adalah tutorial ringkas yang dikirim asisten saat pengguna
// bertanya cara mengirim perintah ke terminal lewat WhatsApp. Dipakai oleh
// prompt AI Assistant dan bot WA agar isinya selalu sama.
const termTutorialText = "Cara kirim perintah ke terminal lewat WA (awalan ! hanya berlaku di WhatsApp):\n" +
	"• !all — daftar sesi, nomor, status & progres terakhir\n" +
	"• !s 2 — pilih sesi nomor 2 (lanjutkan sesi lama)\n" +
	"• !s 2 \"pesan\" — pilih sesi 2 lalu langsung kirim pesan\n" +
	"• !\"pesan\" — kirim pesan ke sesi aktif\n" +
	"• !c \"pesan\" — buat sesi Claude baru lalu langsung jalankan pesan\n" +
	"• !b \"perintah\" — buat sesi bash baru lalu langsung jalankan perintah\n" +
	"• !c / !b — buat sesi baru tanpa pesan\n" +
	"• !close 2 — tutup/hentikan sesi terminal nomor 2\n" +
	"Isi pesan wajib dibungkus tanda kutip ganda."

type termCommand struct {
	Action string // status | new | select | send | close
	Kind   string // shell | claude (untuk new)
	Title  string // judul opsional untuk new (legacy)
	// Message untuk send; Index = nomor terminal untuk select atau target
	// eksplisit (sintaks lama !#2 teks).
	Message string
	Index   int
}

var (
	reTermCmdSelectNew = regexp.MustCompile(`(?is)^(?:s|sesi|pilih|select)\s+(\d+)(?:\s+(.*))?$`)
	reTermCmdClose     = regexp.MustCompile(`(?i)^close\s+(\d+)$`)
	reTermCmdKindNum   = regexp.MustCompile(`(?i)^([bc])\s+(\d+)$`)
	reTermCmdNewMsg    = regexp.MustCompile(`(?is)^([bc])\s+(.+)$`)
	// Kompatibilitas sintaks lama.
	reTermCmdSelect   = regexp.MustCompile(`(?i)^([bc])\s*-\s*(\d+)$`)
	reTermCmdLegacyN  = regexp.MustCompile(`(?s)^#(\d+)(?:\s+(.*))?$`)
	reTermCmdLegacyNw = regexp.MustCompile(`(?is)^(?:baru|new)\s+(claude|shell|bash)(?:\s+(.*))?$`)
)

// parseQuotedMessage membaca isi pesan yang wajib dibungkus tanda kutip ganda.
func parseQuotedMessage(s string, example string) (string, error) {
	s = strings.TrimSpace(s)
	if !strings.HasPrefix(s, `"`) {
		return "", fmt.Errorf("Isi pesan harus dibungkus tanda kutip ganda, contoh: *%s*.", example)
	}
	body := s[1:]
	end := strings.LastIndexByte(body, '"')
	if end < 0 {
		return "", fmt.Errorf("Isi pesan harus dibungkus tanda kutip ganda, contoh: *%s*.", example)
	}
	if trailing := strings.TrimSpace(body[end+1:]); trailing != "" {
		return "", fmt.Errorf("Tulis satu pesan dalam tanda kutip ganda, contoh: *%s*.", example)
	}
	msg := strings.TrimSpace(body[:end])
	if msg == "" {
		return "", fmt.Errorf("Isi pesan kosong. Contoh: *%s*.", example)
	}
	return msg, nil
}

// parseTerminalCommand membaca pesan berawalan "!" menjadi perintah terminal.
func parseTerminalCommand(raw string) (termCommand, error) {
	t := strings.TrimSpace(raw)
	if !strings.HasPrefix(t, "!") {
		return termCommand{}, fmt.Errorf("%s", termCmdHelpMsg)
	}
	rest := strings.TrimSpace(t[1:])
	if rest == "" {
		return termCommand{}, fmt.Errorf("%s", termCmdHelpMsg)
	}
	switch strings.ToLower(rest) {
	case "all":
		return termCommand{Action: "status"}, nil
	case "b":
		return termCommand{Action: "new", Kind: "shell"}, nil
	case "c":
		return termCommand{Action: "new", Kind: "claude"}, nil
	}
	// Tutup/hentikan sesi: !close 2.
	if m := reTermCmdClose.FindStringSubmatch(rest); m != nil {
		idx, err := parseSmallInt(m[1])
		if err != nil || idx < 1 {
			return termCommand{}, fmt.Errorf("Nomor terminal tidak valid. Contoh: *!close 2* untuk menutup sesi nomor 2.")
		}
		return termCommand{Action: "close", Index: idx}, nil
	}
	// Pilih sesi lama: !s 2, atau sekalian kirim pesan: !s 2 "pesan".
	if m := reTermCmdSelectNew.FindStringSubmatch(rest); m != nil {
		idx, err := parseSmallInt(m[1])
		if err != nil || idx < 1 {
			return termCommand{}, fmt.Errorf("Nomor terminal tidak valid. Contoh: *!s 2* untuk memilih sesi nomor 2.")
		}
		cmd := termCommand{Action: "select", Index: idx}
		if strings.TrimSpace(m[2]) != "" {
			msg, merr := parseQuotedMessage(m[2], `!s 2 "lanjutkan"`)
			if merr != nil {
				return termCommand{}, merr
			}
			cmd.Message = msg
		}
		return cmd, nil
	}
	// Kompatibilitas sintaks lama: !c -2 / !b -3.
	if m := reTermCmdSelect.FindStringSubmatch(rest); m != nil {
		idx, err := parseSmallInt(m[2])
		if err != nil || idx < 1 {
			return termCommand{}, fmt.Errorf("Nomor terminal tidak valid. Contoh: *!s 2* untuk memilih sesi nomor 2.")
		}
		return termCommand{Action: "select", Index: idx}, nil
	}
	// Sering tertukar: !c 2 / !b 2 dimaksudkan untuk memilih sesi nomor 2.
	if m := reTermCmdKindNum.FindStringSubmatch(rest); m != nil {
		return termCommand{}, fmt.Errorf("Untuk memilih/menutup sesi nomor %s gunakan *!s %s* / *!close %s*.\nUntuk sesi baru + pesan: *!c \"pesan\"* (Claude) atau *!b \"perintah\"* (bash).", m[2], m[2], m[2])
	}
	// Sesi baru + langsung kirim pesan: !c "pesan" atau !b "perintah".
	if m := reTermCmdNewMsg.FindStringSubmatch(rest); m != nil {
		kind := "claude"
		example := `!c "kerjakan proyek ini"`
		if strings.EqualFold(m[1], "b") {
			kind = "shell"
			example = `!b "ls -la"`
		}
		msg, merr := parseQuotedMessage(m[2], example)
		if merr != nil {
			return termCommand{}, merr
		}
		return termCommand{Action: "new", Kind: kind, Message: msg}, nil
	}
	// Kirim ke terminal aktif: !"pesan".
	if strings.HasPrefix(rest, `"`) {
		msg, merr := parseQuotedMessage(rest, `!"ls -la"`)
		if merr != nil {
			return termCommand{}, merr
		}
		return termCommand{Action: "send", Message: msg}, nil
	}
	// Kompatibilitas sintaks lama: !baru claude|shell, !#2 teks.
	if m := reTermCmdLegacyNw.FindStringSubmatch(rest); m != nil {
		kind := strings.ToLower(m[1])
		if kind == "bash" {
			kind = "shell"
		}
		return termCommand{Action: "new", Kind: kind, Title: strings.TrimSpace(m[2])}, nil
	}
	if m := reTermCmdLegacyN.FindStringSubmatch(rest); m != nil {
		idx, err := parseSmallInt(m[1])
		if err != nil || idx < 1 {
			return termCommand{}, fmt.Errorf("Nomor terminal tidak valid. Contoh: *!s 2*.")
		}
		msg := strings.TrimSpace(m[2])
		if msg == "" {
			return termCommand{}, fmt.Errorf("Tulis pesan setelah penanda sesi. Contoh: *!\"lanjutkan\"*.")
		}
		return termCommand{Action: "send", Message: msg, Index: idx}, nil
	}
	return termCommand{}, fmt.Errorf("%s", termCmdHelpMsg)
}

type termCmdSession struct {
	Index    int     `json:"index"`
	ID       string  `json:"id"`
	Kind     string  `json:"kind"`
	Title    string  `json:"title"`
	Selected bool    `json:"selected"`
	CWD      string  `json:"cwd,omitempty"`
	Command  string  `json:"command,omitempty"`
	Status   string  `json:"status,omitempty"`
	CPU      float64 `json:"cpu,omitempty"`
}

type termCmdResult struct {
	Reply             string           `json:"reply"`
	Action            string           `json:"action,omitempty"`
	Kind              string           `json:"kind,omitempty"`
	Index             int              `json:"index,omitempty"`
	SessionID         string           `json:"sessionId,omitempty"`
	SelectedSessionID string           `json:"selectedSessionId,omitempty"`
	Sent              bool             `json:"sent,omitempty"`
	Sessions          []termCmdSession `json:"sessions,omitempty"`
}

func (n *notifyService) termSelectedID() string {
	n.botMu.Lock()
	defer n.botMu.Unlock()
	return n.termSelID
}

func (n *notifyService) setTermSelectedID(id string) {
	n.botMu.Lock()
	n.termSelID = id
	n.botMu.Unlock()
}

func (n *notifyService) termSessionsMeta(views []termView) []termCmdSession {
	sel := n.termSelectedID()
	out := make([]termCmdSession, 0, len(views))
	for i, v := range views {
		item := termCmdSession{
			Index: i + 1, ID: v.sess.ID, Kind: v.kind, Title: v.sess.Title,
			Selected: sel != "" && v.sess.ID == sel,
		}
		if v.hw != nil {
			item.CWD = v.hw.CWD
			item.Command = v.hw.Active
			if item.Command == "" {
				item.Command = v.hw.Command
			}
			item.Status = v.hw.Status
			item.CPU = v.hw.CPU
		}
		out = append(out, item)
	}
	return out
}

// execTerminalCommand menjalankan satu perintah berawalan "!" memakai mesin
// yang sama untuk bot WA dan AI Assistant. State terminal aktif disimpan di
// notifyService sehingga kedua jalur selalu sinkron.
func (n *notifyService) execTerminalCommand(ctx context.Context, raw, server string, bot BotConfig) termCmdResult {
	cmd, err := parseTerminalCommand(raw)
	if err != nil {
		return termCmdResult{Reply: err.Error()}
	}
	switch cmd.Action {
	case "status":
		return n.termCmdStatus(ctx, server)
	case "new":
		return n.termCmdNew(ctx, cmd, server, bot)
	case "select":
		return n.termCmdSelect(ctx, cmd, server, bot)
	case "send":
		return n.termCmdSend(ctx, cmd, server, bot)
	case "close":
		return n.termCmdClose(ctx, cmd)
	}
	return termCmdResult{Reply: termCmdHelpMsg}
}

// termSessionLabel menyusun label singkat sesi tanpa mengulang jenis
// ("Claude Code — Claude Code") untuk judul bawaan.
func termSessionLabel(kind, title string) string {
	label := kindLabelBot(kind)
	t := strings.TrimSpace(title)
	if t == "" || strings.EqualFold(t, label) || strings.EqualFold(t, kind) ||
		strings.EqualFold(t, "WA: "+label) {
		return label
	}
	return label + " — " + t
}

func termKeycap(n int) string {
	if n >= 1 && n <= 9 {
		return string(rune('0'+n)) + "\uFE0F\u20E3"
	}
	return fmt.Sprintf("%d.", n)
}

// shortHomePath memendekkan /home/<user>/... menjadi ~/...
func shortHomePath(p string) string {
	p = strings.TrimSpace(p)
	if !strings.HasPrefix(p, "/home/") {
		return p
	}
	rest := strings.TrimPrefix(p, "/home/")
	if i := strings.IndexByte(rest, '/'); i >= 0 {
		if i == 0 {
			return p
		}
		return "~" + rest[i:]
	}
	return "~"
}

func relAgoID(ts int64) string {
	if ts <= 0 {
		return ""
	}
	d := time.Now().Unix() - ts
	if d < 0 {
		d = 0
	}
	switch {
	case d < 60:
		return "baru saja"
	case d < 3600:
		return fmt.Sprintf("%d mnt lalu", d/60)
	case d < 86400:
		return fmt.Sprintf("%d jam lalu", d/3600)
	default:
		return fmt.Sprintf("%d hari lalu", d/86400)
	}
}

func oneLineClip(s string, max int) string {
	s = strings.Join(strings.Fields(s), " ")
	return clipRunes(s, max)
}

// renderTermSessions menyusun daftar sesi terminal yang ringkas dan mudah
// dibaca untuk balasan !all / perintah terminal di WhatsApp.
func (n *notifyService) renderTermSessions(server string, views []termView) string {
	sel := n.termSelectedID()
	selExists := false
	for _, v := range views {
		if sel != "" && v.sess.ID == sel {
			selExists = true
			break
		}
	}
	if !selExists {
		sel = ""
	}
	var b strings.Builder
	fmt.Fprintf(&b, "📋 *Sesi terminal — %s* (%d sesi)\n", server, len(views))
	seenSummary := map[string]int{}
	for i, v := range views {
		emoji := "⌨️"
		if v.kind == "claude" {
			emoji = "🤖"
		}
		head := fmt.Sprintf("%s %s %s", termKeycap(i+1), emoji, termSessionLabel(v.kind, v.sess.Title))
		if sel != "" && v.sess.ID == sel {
			head += "  🎯 dipilih"
		}
		b.WriteString("\n" + head + "\n")
		if v.hw == nil {
			b.WriteString("   ℹ️ Sesi hidup · status proses belum terpantau\n")
			continue
		}
		hw := v.hw
		if hw.CWD != "" {
			fmt.Fprintf(&b, "   📁 %s\n", shortHomePath(hw.CWD))
		}
		var summary string
		dupOf := 0
		if s := strings.TrimSpace(hw.LastSummary); s != "" {
			summary = oneLineClip(s, 180)
			key := hw.CWD + "|" + summary
			if prev, dup := seenSummary[key]; dup {
				dupOf = prev
				summary = ""
			} else {
				seenSummary[key] = i + 1
			}
		}
		printSummary := func(prefix string) {
			if summary != "" {
				fmt.Fprintf(&b, "   %s: %s\n", prefix, summary)
			} else if dupOf > 0 {
				fmt.Fprintf(&b, "   %s: lihat sesi %s (proyek yang sama)\n", prefix, termKeycap(dupOf))
			}
		}
		if hw.Status == "aktif" {
			fmt.Fprintf(&b, "   ⏳ *Sedang berjalan* · %s · CPU %s\n", durID(hw.Elapsed), pct1(hw.CPU))
			if summary != "" || dupOf > 0 {
				printSummary("📝 Progres terakhir")
			} else if act := oneLineClip(hw.Active, 140); act != "" {
				fmt.Fprintf(&b, "   ⚙️ Proses: %s\n", act)
			}
			if ago := relAgoID(hw.LastActivity); ago != "" {
				fmt.Fprintf(&b, "   🕒 Aktivitas terakhir: %s\n", ago)
			}
		} else if v.kind == "claude" {
			fmt.Fprintf(&b, "   ✅ *Selesai* (menunggu perintah) · total %s\n", durID(hw.Elapsed))
			printSummary("💬 Hasil terakhir")
			if ago := relAgoID(hw.LastActivity); ago != "" {
				fmt.Fprintf(&b, "   🕒 Terakhir aktif: %s\n", ago)
			}
		} else {
			fmt.Fprintf(&b, "   ✅ *Siap* (menunggu perintah) · %s\n", durID(hw.Elapsed))
			if act := oneLineClip(hw.Active, 140); act != "" {
				fmt.Fprintf(&b, "   ⚙️ Proses: %s\n", act)
			}
		}
	}
	b.WriteString("\n")
	if sel == "" {
		b.WriteString("_Belum ada sesi dipilih; *!\"pesan\"* dikirim ke sesi Claude terbaru._\n")
	}
	b.WriteString("Pilih sesi: *!s 2* · Kirim: *!\"pesan\"* · Sesi baru: *!c \"pesan\"* / *!b \"perintah\"* · Tutup: *!close 2*")
	return b.String()
}

func (n *notifyService) termCmdStatus(ctx context.Context, server string) termCmdResult {
	views, err := n.termViews(ctx)
	if err != nil {
		return termCmdResult{Action: "status", Reply: "Tidak bisa membaca sesi terminal: " + err.Error()}
	}
	res := termCmdResult{Action: "status", Sessions: n.termSessionsMeta(views)}
	if len(views) == 0 {
		res.Reply = termNoSessionMsg
		return res
	}
	sel := n.termSelectedID()
	for _, v := range views {
		if sel != "" && v.sess.ID == sel {
			res.SelectedSessionID = v.sess.ID
			break
		}
	}
	res.Reply = n.renderTermSessions(server, views)
	return res
}

func (n *notifyService) termCmdNew(ctx context.Context, cmd termCommand, server string, bot BotConfig) termCmdResult {
	kind := cmd.Kind
	if kind == "" {
		kind = "claude"
	}
	label := kindLabelBot(kind)
	title := strings.TrimSpace(cmd.Title)
	if title == "" {
		title = "WA: " + label
	}
	c, cancel := context.WithTimeout(ctx, 8*time.Second)
	sess, err := n.createTermSession(c, kind, title)
	cancel()
	if err != nil {
		return termCmdResult{Action: "new", Kind: kind, Reply: "Gagal membuat sesi terminal baru: " + err.Error()}
	}
	n.setTermSelectedID(sess.ID)
	short := sess.ID
	if len(short) > 8 {
		short = short[:8]
	}
	res := termCmdResult{
		Action: "new", Kind: kind, SessionID: sess.ID, SelectedSessionID: sess.ID,
	}
	msg := strings.TrimSpace(cmd.Message)
	if msg != "" {
		c2, cancel2 := context.WithTimeout(ctx, 15*time.Second)
		err = n.sendTermInput(c2, sess.ID, msg, kind, kind == "claude")
		cancel2()
		if err != nil {
			res.Reply = fmt.Sprintf("Sesi *%s* baru dibuat (id %s) dan dipilih, tetapi pesan gagal dikirim: %v\nKirim ulang dengan *!\"isi pesan\"* atau cek *!all*.",
				label, short, err)
			if views, verr := n.termViews(ctx); verr == nil {
				res.Sessions = n.termSessionsMeta(views)
			}
			return res
		}
		res.Sent = true
		res.Reply = fmt.Sprintf("Sesi *%s* baru dibuat (id %s) dan dipilih sebagai terminal aktif.\n%s",
			label, short, n.termForwardReply(bot, server, kind, title, sess.ID, msg))
	} else {
		res.Reply = fmt.Sprintf("Sesi *%s* baru dibuat (id %s) dan dipilih sebagai terminal aktif.\nKirim pesan dengan *!\"isi pesan\"*, atau cek semua sesi dengan *!all*.",
			label, short)
	}
	if views, verr := n.termViews(ctx); verr == nil {
		res.Sessions = n.termSessionsMeta(views)
	}
	return res
}

// termForwardReply menyusun balasan konfirmasi pengiriman pesan ke terminal
// memakai template bot "Forward" yang bisa diubah admin.
func (n *notifyService) termForwardReply(bot BotConfig, server, kind, title, sessionID, msg string) string {
	loc, _ := time.LoadLocation(n.store.settings().Timezone)
	if loc == nil {
		loc = time.Local
	}
	tpl := bot.Templates.Forward
	if strings.TrimSpace(tpl) == "" {
		tpl = defaultBotTemplates.Forward
	}
	return replaceNoteVars(tpl, map[string]string{
		"server": server, "jenis": kindLabelBot(kind), "judul": title,
		"pesan": clipRunes(msg, 500), "waktu": time.Now().In(loc).Format("02 Jan 2006 15:04"),
		"sesi": sessionID, "id": sessionID,
	})
}

func (n *notifyService) termCmdSelect(ctx context.Context, cmd termCommand, server string, bot BotConfig) termCmdResult {
	views, err := n.termViews(ctx)
	if err != nil {
		return termCmdResult{Action: "select", Reply: "Tidak bisa membaca sesi terminal: " + err.Error()}
	}
	if len(views) == 0 {
		return termCmdResult{Action: "select", Reply: termNoSessionMsg}
	}
	if cmd.Index < 1 || cmd.Index > len(views) {
		return termCmdResult{
			Action: "select", Index: cmd.Index, Sessions: n.termSessionsMeta(views),
			Reply: fmt.Sprintf("Terminal nomor %d tidak ada. Saat ini ada %d sesi aktif; ketik *!all* untuk melihat daftar.", cmd.Index, len(views)),
		}
	}
	target := views[cmd.Index-1]
	n.setTermSelectedID(target.sess.ID)
	if msg := strings.TrimSpace(cmd.Message); msg != "" {
		sent := n.termCmdSend(ctx, termCommand{Action: "send", Message: msg}, server, bot)
		sent.Action = "select"
		sent.Index = cmd.Index
		sent.SelectedSessionID = target.sess.ID
		if sent.Reply != "" {
			sent.Reply = fmt.Sprintf("Terminal nomor %d (*%s*) dipilih.\n%s",
				cmd.Index, termSessionLabel(target.kind, target.sess.Title), sent.Reply)
		}
		return sent
	}
	return termCmdResult{
		Action: "select", Index: cmd.Index, Kind: target.kind, SessionID: target.sess.ID, SelectedSessionID: target.sess.ID,
		Sessions: n.termSessionsMeta(views),
		Reply: fmt.Sprintf("Terminal nomor %d (*%s*) dipilih sebagai terminal aktif.\nKirim pesan dengan *!\"isi pesan\"*.",
			cmd.Index, termSessionLabel(target.kind, target.sess.Title)),
	}
}

func (n *notifyService) termCmdClose(ctx context.Context, cmd termCommand) termCmdResult {
	views, err := n.termViews(ctx)
	if err != nil {
		return termCmdResult{Action: "close", Reply: "Tidak bisa membaca sesi terminal: " + err.Error()}
	}
	if len(views) == 0 {
		return termCmdResult{Action: "close", Reply: termNoSessionMsg}
	}
	if cmd.Index < 1 || cmd.Index > len(views) {
		return termCmdResult{
			Action: "close", Index: cmd.Index, Sessions: n.termSessionsMeta(views),
			Reply: fmt.Sprintf("Terminal nomor %d tidak ada. Saat ini ada %d sesi aktif; ketik *!all* untuk melihat daftar.", cmd.Index, len(views)),
		}
	}
	target := views[cmd.Index-1]
	label := termSessionLabel(target.kind, target.sess.Title)
	c, cancel := context.WithTimeout(ctx, 8*time.Second)
	err = n.killTermSession(c, target.sess.ID)
	cancel()
	if err != nil {
		return termCmdResult{Action: "close", Index: cmd.Index, SessionID: target.sess.ID, Reply: "Gagal menutup sesi terminal: " + err.Error()}
	}
	if n.termSelectedID() == target.sess.ID {
		n.setTermSelectedID("")
	}
	res := termCmdResult{
		Action: "close", Index: cmd.Index, Kind: target.kind, SessionID: target.sess.ID,
		Reply: fmt.Sprintf("🗑️ Sesi nomor %d (*%s*) ditutup.\nCek sisa sesi dengan *!all*.", cmd.Index, label),
	}
	if rest, verr := n.termViews(ctx); verr == nil {
		res.Sessions = n.termSessionsMeta(rest)
	}
	return res
}

func (n *notifyService) termCmdSend(ctx context.Context, cmd termCommand, server string, bot BotConfig) termCmdResult {
	msg := strings.TrimSpace(cmd.Message)
	if msg == "" {
		return termCmdResult{Action: "send", Reply: "Isi pesan kosong. Contoh: *!\"ls -la\"*."}
	}
	views, err := n.termViews(ctx)
	if err != nil {
		return termCmdResult{Action: "send", Reply: "Tidak bisa membaca sesi terminal: " + err.Error()}
	}
	if len(views) == 0 {
		return termCmdResult{Action: "send", Reply: termNoSessionMsg}
	}
	var target *termView
	if cmd.Index > 0 {
		if cmd.Index > len(views) {
			return termCmdResult{
				Action: "send", Index: cmd.Index, Sessions: n.termSessionsMeta(views),
				Reply: fmt.Sprintf("Terminal nomor %d tidak ada. Saat ini ada %d sesi aktif; ketik *!all* untuk daftar.", cmd.Index, len(views)),
			}
		}
		target = &views[cmd.Index-1]
	}
	if target == nil {
		if sel := n.termSelectedID(); sel != "" {
			for i := range views {
				if views[i].sess.ID == sel {
					target = &views[i]
					break
				}
			}
			if target == nil {
				// Sesi yang dipilih sudah berakhir; pilihan lama dibersihkan.
				n.setTermSelectedID("")
			}
		}
	}
	if target == nil {
		// Bawaan: sesi Claude Code terbaru, lalu sesi terbaru lainnya.
		var latest *termView
		for i := range views {
			v := &views[i]
			if v.kind == "claude" && (latest == nil || v.sess.Started > latest.sess.Started) {
				latest = v
			}
		}
		if latest == nil {
			for i := range views {
				v := &views[i]
				if latest == nil || v.sess.Started > latest.sess.Started {
					latest = v
				}
			}
		}
		target = latest
	}
	if target == nil {
		return termCmdResult{Action: "send", Reply: termNoSessionMsg}
	}
	c2, cancel2 := context.WithTimeout(ctx, 10*time.Second)
	err = n.sendTermInput(c2, target.sess.ID, msg, target.kind, false)
	cancel2()
	if err != nil {
		return termCmdResult{Action: "send", SessionID: target.sess.ID, Reply: "Gagal mengirim pesan ke terminal: " + err.Error()}
	}
	reply := n.termForwardReply(bot, server, target.kind, target.sess.Title, target.sess.ID, msg)
	return termCmdResult{
		Action: "send", SessionID: target.sess.ID, SelectedSessionID: target.sess.ID, Sent: true,
		Kind: target.kind, Sessions: n.termSessionsMeta(views), Reply: reply,
	}
}
