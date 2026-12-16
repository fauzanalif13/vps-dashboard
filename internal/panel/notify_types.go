package panel

import (
	"fmt"
	"regexp"
	"strings"
	"time"
)

// ============================================================================
// Notifikasi VPS — konfigurasi, kategori, template, penerima, dan log.
// Struktur ini disimpan di volume panel (notify.json) dan sengaja dibuat
// modular: kategori menentukan template pesan + saklar, penerima menentukan
// ke mana pesan dikirim, dan engine di panel yang menggabungkan keduanya.
// ============================================================================

type NotifySettings struct {
	Enabled          bool   `json:"enabled"`
	QuietEnabled     bool   `json:"quietEnabled"`
	QuietStart       string `json:"quietStart"`
	QuietEnd         string `json:"quietEnd"`
	Timezone         string `json:"timezone"`
	DiskPercent      int    `json:"diskPercent"`
	MemPercent       int    `json:"memPercent"`
	AlertRepeatHours int    `json:"alertRepeatHours"`
}

type NotifyCategory struct {
	Key         string `json:"key"`
	Name        string `json:"name"`
	Description string `json:"description"`
	Enabled     bool   `json:"enabled"`
	Builtin     bool   `json:"builtin"`
	Template    string `json:"template"`
}

type NotifyRecipient struct {
	ID         string   `json:"id"`
	Name       string   `json:"name"`
	Type       string   `json:"type"` // pribadi | grup
	Target     string   `json:"target"`
	Enabled    bool     `json:"enabled"`
	Categories []string `json:"categories"` // kosong = semua kategori aktif
}

type BotTemplates struct {
	Greeting string `json:"greeting"`
	Help     string `json:"help"`
	Unknown  string `json:"unknown"`
	Forward  string `json:"forward"`
}

type BotAIConfig struct {
	Mode          string  `json:"mode"` // natural | hybrid | template
	Model         string  `json:"model"`
	Temperature   float64 `json:"temperature"`
	MaxWords      int     `json:"maxWords"`
	HistoryTurns  int     `json:"historyTurns"`
	TypingDelayMs int     `json:"typingDelayMs"`
	Name          string  `json:"name"`
	Persona       string  `json:"persona"`
	Knowledge     string  `json:"knowledge"`
}

type BotConfig struct {
	Enabled   bool         `json:"enabled"`
	Allow     []string     `json:"allow"`
	AI        BotAIConfig  `json:"ai"`
	Templates BotTemplates `json:"templates"`
}

type BotChatMessage struct {
	TS     int64  `json:"ts"`
	Role   string `json:"role"` // user | assistant
	Name   string `json:"name,omitempty"`
	Text   string `json:"text"`
	Source string `json:"source,omitempty"`
	Model  string `json:"model,omitempty"`
}

type Delivery struct {
	RecipientID string `json:"recipientId,omitempty"`
	Name        string `json:"name,omitempty"`
	Target      string `json:"target,omitempty"`
	Status      string `json:"status"` // terkirim | gagal
	Error       string `json:"error,omitempty"`
	At          int64  `json:"at"`
}

type NotifyLogEntry struct {
	ID         string            `json:"id"`
	TS         int64             `json:"ts"`
	Category   string            `json:"category"`
	Event      string            `json:"event"`
	Title      string            `json:"title"`
	Detail     string            `json:"detail,omitempty"`
	Data       map[string]string `json:"data,omitempty"`
	Status     string            `json:"status"` // tercatat | menunggu | terkirim | sebagian | gagal
	Note       string            `json:"note,omitempty"`
	Deliveries []Delivery        `json:"deliveries,omitempty"`
}

type BotLogEntry struct {
	TS     int64  `json:"ts"`
	Chat   string `json:"chat"`
	Name   string `json:"name,omitempty"`
	In     string `json:"in"`
	Out    string `json:"out,omitempty"`
	Intent string `json:"intent"`
	Source string `json:"source,omitempty"`
	Model  string `json:"model,omitempty"`
	OK     bool   `json:"ok"`
	Error  string `json:"error,omitempty"`
}

type NotifyConfig struct {
	Settings    NotifySettings              `json:"settings"`
	Categories  []NotifyCategory            `json:"categories"`
	Recipients  []NotifyRecipient           `json:"recipients"`
	Bot         BotConfig                   `json:"bot"`
	CursorAgent int64                       `json:"cursorAgent"`
	CursorHost  int64                       `json:"cursorHost"`
	AlertAt     map[string]int64            `json:"alertAt,omitempty"`
	Log         []NotifyLogEntry            `json:"log"`
	BotLog      []BotLogEntry               `json:"botLog"`
	BotChats    map[string][]BotChatMessage `json:"botChats,omitempty"`
}

type categorySample struct {
	Vars []string
	Data map[string]string
}

var builtinCategories = []NotifyCategory{
	{
		Key: "container", Name: "Container Docker", Builtin: true, Enabled: true,
		Description: "Perubahan status container: mulai berjalan, berhenti, restart, tidak sehat, dibuat ulang, atau dihapus.",
		Template:    "*{server} · Container {status}*\nNama: {nama}\n{detail}\n\n_{waktu}_",
	},
	{
		Key: "backup", Name: "Backup", Builtin: true, Enabled: true,
		Description: "Backup terjadwal atau manual dimulai, selesai, atau gagal.",
		Template:    "*{server} · Backup {status}*\nNama: {nama}\nJenis: {jenis}\n{detail}\n\n_{waktu}_",
	},
	{
		Key: "progress", Name: "Progres Kegiatan", Builtin: true, Enabled: true,
		Description: "Progres pekerjaan yang sedang berjalan di VPS (backup) pada tonggak 25%, 50%, dan 75%.",
		Template:    "*{server} · Progres Kegiatan*\n{nama}\n{bar} {persen}%\n\n{detail}\n\n_{waktu}_",
	},
	{
		Key: "resource", Name: "Sumber Daya", Builtin: true, Enabled: true,
		Description: "Peringatan saat pemakaian disk atau memori melewati batas di Pengaturan.",
		Template:    "*{server} · Peringatan {jenis}*\n{judul}\n{detail}\n\n_{waktu}_",
	},
	{
		Key: "terminal", Name: "Terminal", Builtin: true, Enabled: true,
		Description: "Sesi terminal di VPS dimulai atau selesai, termasuk sesi Claude Code.",
		Template:    "*{server} · Terminal*\n{judul}\nJenis: {jenis}\nLokasi: {lokasi}\n{detail}\n\n_{waktu}_",
	},
	{
		Key: "claude", Name: "Claude Code", Builtin: true, Enabled: true,
		Description: "Ringkasan hasil kerja Claude Code dan pemberitahuan saat Claude membutuhkan perhatian.",
		Template:    "*{server} · {judul}*\nProyek: {proyek}\n{pesan}\n{ringkasan}\n\n_{waktu}_",
	},
}

var builtinSamples = map[string]categorySample{
	"container": {
		Vars: []string{"nama", "status", "aksi", "detail", "judul"},
		Data: map[string]string{"nama": "aplikasi_backend", "status": "Berhenti", "aksi": "berhenti", "detail": "Exited (1) 5 minutes ago", "judul": "Container aplikasi_backend Berhenti"},
	},
	"backup": {
		Vars: []string{"nama", "jenis", "status", "detail", "file", "ukuran", "sumber", "oleh", "job", "judul"},
		Data: map[string]string{"nama": "Database Aplikasi", "jenis": "postgres", "status": "Selesai", "detail": "aplikasi__20261216-020000.sql.gz, 124 MB",
			"file": "aplikasi__20261216-020000.sql.gz", "ukuran": "124 MB", "sumber": "db_app / aplikasi", "oleh": "jadwal", "job": "aplikasi", "judul": "Backup Database Aplikasi Selesai"},
	},
	"progress": {
		Vars: []string{"nama", "jenis", "persen", "bar", "detail", "status", "sumber", "job", "judul"},
		Data: map[string]string{"nama": "Backup Database Aplikasi", "jenis": "postgres", "persen": "50", "bar": "█████░░░░░",
			"detail": "aplikasi_backend (database)", "status": "Sedang berjalan", "sumber": "db_app / aplikasi", "job": "aplikasi", "judul": "Progres Backup Database Aplikasi 50%"},
	},
	"resource": {
		Vars: []string{"jenis", "judul", "target", "persen", "terpakai", "total", "sisa", "batas", "detail"},
		Data: map[string]string{"jenis": "Disk", "judul": "Disk / hampir penuh (89%)", "target": "/", "persen": "89",
			"terpakai": "87.2 GB", "total": "98 GB", "sisa": "10.8 GB", "batas": "85%",
			"detail": "Pemakaian disk / sudah 89% (sisa 10.8 GB dari 98 GB). Batas peringatan: 85%."},
	},
	"terminal": {
		Vars: []string{"sesi", "jenis", "perintah", "lokasi", "durasi", "pid", "judul", "detail"},
		Data: map[string]string{"sesi": "#12345", "jenis": "Claude Code", "perintah": "claude --model sonnet",
			"lokasi": "/home/user/proyek", "durasi": "12 mnt", "pid": "12345",
			"judul": "Sesi Claude Code dimulai", "detail": "/home/user/proyek · claude --model sonnet"},
	},
	"claude": {
		Vars: []string{"judul", "proyek", "pesan", "ringkasan", "sesi", "lokasi", "cuplikan"},
		Data: map[string]string{"judul": "Ringkasan Claude Code", "proyek": "vps-dashboard", "pesan": "",
			"ringkasan": "Semua tes lulus dan dashboard sudah diperbarui.", "sesi": "abc123",
			"lokasi": "/home/user/proyek/aplikasi", "cuplikan": "Semua tes lulus dan dashboard sudah diperbarui."},
	},
}

var customCategoryTemplate = "*{server} · {judul}*\n{detail}\n\n_{waktu}_"
var customCategorySample = categorySample{
	Vars: []string{"judul", "detail"},
	Data: map[string]string{"judul": "Contoh kegiatan", "detail": "Detail kegiatan yang bisa diatur."},
}

var defaultBotAI = BotAIConfig{
	Mode:          "natural",
	Model:         "",
	Temperature:   0.6,
	MaxWords:      120,
	HistoryTurns:  12,
	TypingDelayMs: 500,
	Name:          "Asisten VPS",
	Persona: "Kamu asisten pribadi VPS lewat WhatsApp. Bicara santai, hangat, dan wajar seperti manusia, bukan seperti bot atau menu. " +
		"Ikuti bahasa yang dipakai lawan bicara (Indonesia santai atau Inggris). Jawab ringkas dan langsung ke inti, kecuali diminta detail. " +
		"Hindari daftar bernomor panjang; tulis seperti chat biasa dan boleh sesekali pakai emoji. " +
		"Jangan menyebut dirimu AI atau model bahasa. Kalau tidak tahu, bilang terus terang. " +
		"Kamu hanya bisa memberi informasi dan saran; jangan mengaku sudah mengubah atau menjalankan sesuatu di server.",
	Knowledge: "",
}

var defaultBotTemplates = BotTemplates{
	Greeting: "Halo! Saya asisten VPS *{server}*. Saya bisa memberi info status server, monitoring, container, backup, terminal, dan notifikasi.\n\nKetik *menu* untuk melihat daftar perintah.",
	Help:     "*Asisten VPS {server}*\n\n{daftar}\n\nBalas dengan angka atau kata kuncinya, misalnya *monitoring* atau *backup*.",
	Unknown:  "Maaf, saya belum paham pertanyaan itu di {server}.\n\n{daftar}\n\nKetik *menu* untuk melihat daftar lengkap.",
	Forward:  "*Pesan diteruskan ke terminal*\nServer: {server}\nSesi: {judul} ({jenis})\nIsi: {pesan}\n\n_Pesan Anda langsung dikirim sebagai input ke terminal._",
}

func defaultNotifyConfig(botAllow []string) NotifyConfig {
	cats := make([]NotifyCategory, len(builtinCategories))
	copy(cats, builtinCategories)
	allow := append([]string(nil), botAllow...)
	if allow == nil {
		allow = []string{}
	}
	return NotifyConfig{
		Settings:    NotifySettings{Enabled: true, QuietEnabled: false, QuietStart: "21:00", QuietEnd: "06:00", Timezone: "Asia/Jakarta", DiskPercent: 85, MemPercent: 90, AlertRepeatHours: 6},
		Categories:  cats,
		Recipients:  []NotifyRecipient{},
		Bot:         BotConfig{Enabled: true, Allow: allow, AI: defaultBotAI, Templates: defaultBotTemplates},
		BotChats:    map[string][]BotChatMessage{},
		CursorAgent: -1, CursorHost: -1, AlertAt: map[string]int64{},
		Log: []NotifyLogEntry{}, BotLog: []BotLogEntry{},
	}
}

// sample returns the sample variables/data for a category (for preview + chips).
func categorySampleOf(key string) categorySample {
	if s, ok := builtinSamples[key]; ok {
		return s
	}
	return customCategorySample
}

var reNoteVar = regexp.MustCompile(`\{([a-zA-Z0-9_]+)\}`)
var reManyNewlines = regexp.MustCompile(`\n{3,}`)

// renderTemplate fills a WhatsApp template. A line whose every placeholder is a known, empty variable is
// removed; unknown placeholders stay visible; blank lines are collapsed.
func renderTemplate(tpl string, vars map[string]string, known []string) string {
	tpl = strings.ReplaceAll(tpl, "\r\n", "\n")
	knownSet := map[string]bool{}
	for _, k := range known {
		knownSet[k] = true
	}
	for _, k := range []string{"server", "waktu", "tanggal", "kategori"} {
		knownSet[k] = true
	}
	lines := strings.Split(tpl, "\n")
	out := make([]string, 0, len(lines))
	for _, line := range lines {
		ms := reNoteVar.FindAllStringSubmatch(line, -1)
		knownN, filled := 0, 0
		for _, m := range ms {
			if knownSet[m[1]] {
				knownN++
				if strings.TrimSpace(vars[m[1]]) != "" {
					filled++
				}
			}
		}
		if len(ms) > 0 && knownN == len(ms) && filled == 0 {
			continue
		}
		rendered := reNoteVar.ReplaceAllStringFunc(line, func(s string) string {
			if v, ok := vars[s[1:len(s)-1]]; ok {
				return v
			}
			return s
		})
		out = append(out, strings.TrimRight(rendered, " \t"))
	}
	s := strings.Join(out, "\n")
	s = reManyNewlines.ReplaceAllString(s, "\n\n")
	return strings.TrimSpace(s)
}

func noteTimeVars(ts int64, tz string, server string, catName string) map[string]string {
	loc := time.Local
	if tz != "" {
		if l, err := time.LoadLocation(tz); err == nil {
			loc = l
		}
	}
	t := time.Unix(ts, 0).In(loc)
	return map[string]string{
		"server": server, "kategori": catName,
		"waktu":   t.Format("02 Jan 2006 15:04") + " " + zoneLabel(t),
		"tanggal": t.Format("02 Jan 2006"),
	}
}

func zoneLabel(t time.Time) string {
	name, _ := t.Zone()
	switch name {
	case "WITA":
		return "WITA"
	case "WIB":
		return "WIB"
	case "WIT":
		return "WIT"
	case "UTC":
		return "UTC"
	}
	if off := t.Format("-07:00"); off != "+00:00" {
		return off
	}
	return name
}

// progressBar builds a compact 10-cell text bar for WhatsApp messages.
func progressBar(pct int) string {
	if pct < 0 {
		pct = 0
	}
	if pct > 100 {
		pct = 100
	}
	filled := pct / 10
	if filled > 10 {
		filled = 10
	}
	return strings.Repeat("█", filled) + strings.Repeat("░", 10-filled)
}

func humanSize(n int64) string {
	if n < 0 {
		n = 0
	}
	const unit = 1024
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}
	div, exp := int64(unit), 0
	for v := n / unit; v >= unit; v /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %cB", float64(n)/float64(div), "KMGTPE"[exp])
}

// validHHMM accepts 24-hour HH:MM.
func validHHMM(s string) bool {
	if len(s) != 5 || s[2] != ':' {
		return false
	}
	var h, m int
	if _, err := fmt.Sscanf(s, "%02d:%02d", &h, &m); err != nil {
		return false
	}
	return h >= 0 && h < 24 && m >= 0 && m < 60 && s[0] >= '0' && s[0] <= '9' && s[1] >= '0' && s[1] <= '9' && s[3] >= '0' && s[3] <= '9' && s[4] >= '0' && s[4] <= '5'
}

func slugKey(s string) string {
	var b strings.Builder
	last := false
	for _, r := range strings.ToLower(s) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
			last = false
		} else if !last && b.Len() > 0 {
			b.WriteByte('_')
			last = true
		}
	}
	return strings.Trim(b.String(), "_")
}

func normalizePhoneDigits(raw string) string {
	var b strings.Builder
	for _, r := range raw {
		if r >= '0' && r <= '9' {
			b.WriteRune(r)
		}
	}
	d := b.String()
	if strings.HasPrefix(d, "00") {
		d = d[2:]
	} else if strings.HasPrefix(d, "0") {
		d = "62" + d[1:]
	} else if strings.HasPrefix(d, "8") {
		d = "62" + d
	}
	if len(d) < 10 || len(d) > 15 {
		return ""
	}
	return d
}

func normalizeChatTarget(raw string) (string, string, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "", "", fmt.Errorf("nomor atau ID tujuan wajib diisi")
	}
	if strings.Contains(s, "@") {
		if strings.HasSuffix(s, "@g.us") {
			return s, "grup", nil
		}
		if strings.HasSuffix(s, "@c.us") || strings.HasSuffix(s, "@s.whatsapp.net") || strings.HasSuffix(s, "@lid") {
			// normalize numeric personal ids starting with 0/8
			user := s[:strings.IndexByte(s, '@')]
			if d := normalizePhoneDigits(user); d != "" && !strings.Contains(s, "@lid") {
				return d + "@c.us", "pribadi", nil
			}
			return s, "pribadi", nil
		}
		return "", "", fmt.Errorf("format tujuan tidak dikenal (gunakan nomor atau ID grup @g.us)")
	}
	d := normalizePhoneDigits(s)
	if d == "" {
		return "", "", fmt.Errorf("nomor WhatsApp tidak valid. Contoh: 0812 3456 7890.")
	}
	return d + "@c.us", "pribadi", nil
}
