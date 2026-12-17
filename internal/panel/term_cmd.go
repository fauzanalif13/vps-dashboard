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
//   !"isi pesan"  -> kirim isi pesan ke terminal aktif yang sudah ada
//   !b            -> buat terminal bash baru (langsung dipilih)
//   !c            -> buat terminal Claude baru (langsung dipilih)
//   !c -2         -> pilih terminal nomor 2 untuk pesan selanjutnya
//   !all          -> cek status semua terminal yang sedang running
//
// Isi pesan wajib dibungkus tanda kutip ganda agar bisa dibedakan dari token
// perintah. Jika tidak ada sesi terminal terbuka, balasannya:
// "Belum ada sesi terminal terbuka."
// ============================================================================

const (
	termNoSessionMsg = "Belum ada sesi terminal terbuka. Buat sesi baru dengan *!b* (bash) atau *!c* (Claude Code), lalu cek dengan *!all*."
	termCmdHelpMsg   = "Format perintah terminal:\n" +
		"• *!\"isi pesan\"* — kirim isi pesan ke terminal aktif\n" +
		"• *!b* — buat terminal bash baru\n" +
		"• *!c* — buat terminal Claude baru\n" +
		"• *!c -2* — pilih terminal nomor 2 untuk pesan selanjutnya\n" +
		"• *!all* — status semua terminal yang sedang running"
)

type termCommand struct {
	Action string // status | new | select | send
	Kind   string // shell | claude (untuk new)
	Title  string // judul opsional untuk new (legacy)
	// Message untuk send; Index = nomor terminal untuk select atau target
	// eksplisit (sintaks lama !#2 teks).
	Message string
	Index   int
}

var (
	reTermCmdSelect   = regexp.MustCompile(`(?i)^([bc])\s*-\s*(\d+)$`)
	reTermCmdLegacyN  = regexp.MustCompile(`^#(\d+)(?:\s+(.*))?$`)
	reTermCmdLegacyNw = regexp.MustCompile(`(?is)^(?:baru|new)\s+(claude|shell|bash)(?:\s+(.*))?$`)
)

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
	if m := reTermCmdSelect.FindStringSubmatch(rest); m != nil {
		idx, err := parseSmallInt(m[2])
		if err != nil || idx < 1 {
			return termCommand{}, fmt.Errorf("Nomor terminal tidak valid. Contoh: *!c -2* untuk memilih terminal nomor 2.")
		}
		return termCommand{Action: "select", Index: idx}, nil
	}
	// Isi pesan wajib dibungkus tanda kutip ganda.
	if strings.HasPrefix(rest, "\"") {
		body := rest[1:]
		end := strings.IndexByte(body, '"')
		if end < 0 {
			return termCommand{}, fmt.Errorf("Isi pesan harus dibungkus tanda kutip ganda, contoh: *!\"ls -la\"*.")
		}
		msg := strings.TrimSpace(body[:end])
		if trailing := strings.TrimSpace(body[end+1:]); trailing != "" {
			return termCommand{}, fmt.Errorf("Tulis satu pesan dalam tanda kutip ganda, contoh: *!\"ls -la\"*.")
		}
		if msg == "" {
			return termCommand{}, fmt.Errorf("Isi pesan kosong. Contoh: *!\"ls -la\"*.")
		}
		return termCommand{Action: "send", Message: msg}, nil
	}
	// Kompatibilitas sintaks lama: !baru claude|shell dan !#2 teks.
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
			return termCommand{}, fmt.Errorf("Nomor terminal tidak valid. Contoh: *!c -2*.")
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
		return n.termCmdNew(ctx, cmd)
	case "select":
		return n.termCmdSelect(ctx, cmd)
	case "send":
		return n.termCmdSend(ctx, cmd, server, bot)
	}
	return termCmdResult{Reply: termCmdHelpMsg}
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
	var b strings.Builder
	fmt.Fprintf(&b, "Sesi terminal aktif di VPS %s (%d):\n", server, len(views))
	for i, v := range views {
		mark := ""
		if sel != "" && v.sess.ID == sel {
			mark = " ✅ aktif"
			res.SelectedSessionID = v.sess.ID
		}
		fmt.Fprintf(&b, "%d) %s — %s%s\n", i+1, kindLabelBot(v.kind), v.sess.Title, mark)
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
	b.WriteString("\nKirim pesan: *!\"isi pesan\"*. Pilih terminal: *!c -2*. Sesi baru: *!b* (bash) / *!c* (Claude).")
	res.Reply = b.String()
	return res
}

func (n *notifyService) termCmdNew(ctx context.Context, cmd termCommand) termCmdResult {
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
		Reply: fmt.Sprintf("Sesi *%s* baru dibuat (id %s) dan dipilih sebagai terminal aktif.\nKirim pesan dengan *!\"isi pesan\"*, atau cek semua sesi dengan *!all*.",
			label, short),
	}
	if views, verr := n.termViews(ctx); verr == nil {
		res.Sessions = n.termSessionsMeta(views)
	}
	return res
}

func (n *notifyService) termCmdSelect(ctx context.Context, cmd termCommand) termCmdResult {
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
	return termCmdResult{
		Action: "select", Index: cmd.Index, Kind: target.kind, SessionID: target.sess.ID, SelectedSessionID: target.sess.ID,
		Sessions: n.termSessionsMeta(views),
		Reply: fmt.Sprintf("Terminal nomor %d (*%s* — %s) dipilih sebagai terminal aktif.\nKirim pesan dengan *!\"isi pesan\"*.",
			cmd.Index, kindLabelBot(target.kind), target.sess.Title),
	}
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
	err = n.sendTermInput(c2, target.sess.ID, msg, target.kind)
	cancel2()
	if err != nil {
		return termCmdResult{Action: "send", SessionID: target.sess.ID, Reply: "Gagal mengirim pesan ke terminal: " + err.Error()}
	}
	loc, _ := time.LoadLocation(n.store.settings().Timezone)
	if loc == nil {
		loc = time.Local
	}
	tpl := bot.Templates.Forward
	if strings.TrimSpace(tpl) == "" {
		tpl = defaultBotTemplates.Forward
	}
	reply := replaceNoteVars(tpl, map[string]string{
		"server": server, "jenis": kindLabelBot(target.kind), "judul": target.sess.Title,
		"pesan": clipRunes(msg, 500), "waktu": time.Now().In(loc).Format("02 Jan 2006 15:04"),
		"sesi": target.sess.ID, "id": target.sess.ID,
	})
	return termCmdResult{
		Action: "send", SessionID: target.sess.ID, SelectedSessionID: target.sess.ID, Sent: true,
		Kind: target.kind, Sessions: n.termSessionsMeta(views), Reply: reply,
	}
}
