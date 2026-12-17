package panel

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// ============================================================================
// Tool calling untuk AI Assistant. Setiap tool dijalankan di panel dengan
// identitas admin yang sedang chat; hasilnya dikembalikan sebagai JSON ke
// model. Tool mencakup CRUD Notifikasi/WhatsApp, Google Drive, Google
// Calendar, Google Maps, dan status akun.
// ============================================================================

type assistantTool struct {
	Name        string
	Description string
	Parameters  map[string]any
	Run         func(ctx context.Context, s *Server, args map[string]any) (any, error)
}

// ---------- argument helpers ----------

func argRawStrOpt(args map[string]any, key string) (string, bool) {
	v, ok := args[key]
	if !ok || v == nil {
		return "", false
	}
	switch x := v.(type) {
	case string:
		return x, true
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64), true
	case bool:
		return strconv.FormatBool(x), true
	default:
		b, _ := json.Marshal(x)
		return string(b), true
	}
}

func argStrOpt(args map[string]any, key string) (string, bool) {
	v, ok := argRawStrOpt(args, key)
	return strings.TrimSpace(v), ok
}

func argStr(args map[string]any, key string) string {
	v, _ := argStrOpt(args, key)
	return v
}

func argRawStr(args map[string]any, key string) string {
	v, _ := argRawStrOpt(args, key)
	return v
}

func argBoolOpt(args map[string]any, key string) (bool, bool) {
	v, ok := args[key]
	if !ok || v == nil {
		return false, false
	}
	switch x := v.(type) {
	case bool:
		return x, true
	case string:
		l := strings.ToLower(strings.TrimSpace(x))
		if l == "true" || l == "1" || l == "ya" || l == "yes" {
			return true, true
		}
		if l == "false" || l == "0" || l == "tidak" || l == "no" {
			return false, true
		}
	}
	return false, false
}

func argNumOpt(args map[string]any, key string) (float64, bool) {
	v, ok := args[key]
	if !ok || v == nil {
		return 0, false
	}
	switch x := v.(type) {
	case float64:
		return x, true
	case string:
		if f, err := strconv.ParseFloat(strings.TrimSpace(x), 64); err == nil {
			return f, true
		}
	}
	return 0, false
}

func argInt(args map[string]any, key string, def int) int {
	if f, ok := argNumOpt(args, key); ok {
		return int(f)
	}
	return def
}

func argStringsOpt(args map[string]any, key string) ([]string, bool) {
	v, ok := args[key]
	if !ok || v == nil {
		return nil, false
	}
	switch x := v.(type) {
	case []any:
		out := make([]string, 0, len(x))
		for _, it := range x {
			if it == nil {
				continue
			}
			s := strings.TrimSpace(fmt.Sprint(it))
			if s != "" {
				out = append(out, s)
			}
		}
		return out, true
	case []string:
		out := make([]string, 0, len(x))
		for _, s := range x {
			if s = strings.TrimSpace(s); s != "" {
				out = append(out, s)
			}
		}
		return out, true
	case string:
		out := []string{}
		for _, p := range strings.Split(x, ",") {
			if p = strings.TrimSpace(p); p != "" {
				out = append(out, p)
			}
		}
		return out, true
	}
	return nil, false
}

// ---------- schema helpers ----------

func toolSchema(props map[string]any, required ...string) map[string]any {
	m := map[string]any{"type": "object", "properties": props}
	if len(required) > 0 {
		m["required"] = required
	}
	return m
}

func pStr(desc string) map[string]any {
	return map[string]any{"type": "string", "description": desc}
}

func pBool(desc string) map[string]any {
	return map[string]any{"type": "boolean", "description": desc}
}

func pInt(desc string) map[string]any {
	return map[string]any{"type": "integer", "description": desc}
}

func pNum(desc string) map[string]any {
	return map[string]any{"type": "number", "description": desc}
}

func pStrArr(desc string) map[string]any {
	return map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": desc}
}

// ---------- definitions ----------

func (s *Server) assistantTools() []assistantTool {
	tools := []assistantTool{
		{
			Name:        "assistant_status",
			Description: "Lihat status asisten: akun Google yang tertaut (id, email, nama), status koneksi WhatsApp gateway milik Notifikasi, apakah Google OAuth/Maps sudah dikonfigurasi, dan jumlah kategori/penerima notifikasi.",
			Parameters:  toolSchema(map[string]any{}),
			Run: func(ctx context.Context, s *Server, args map[string]any) (any, error) {
				return s.assistantStatusTool(ctx), nil
			},
		},

		// ---------- Notifikasi / WhatsApp CRUD ----------
		{
			Name:        "notify_get_summary",
			Description: "Baca konfigurasi Notifikasi VPS: pengaturan pengiriman, kategori & template, penerima, konfigurasi bot WhatsApp, statistik log, dan status WhatsApp.",
			Parameters:  toolSchema(map[string]any{}),
			Run: func(ctx context.Context, s *Server, args map[string]any) (any, error) {
				if s.notify == nil {
					return nil, errors.New("layanan notifikasi belum siap")
				}
				st := s.notify.store.settings()
				cats := s.notify.store.categories()
				recs := s.notify.store.recipients()
				bot := s.notify.store.botConfig()
				wa := s.notify.liveState().WA
				return map[string]any{
					"settings":   st,
					"categories": cats,
					"recipients": recs,
					"bot":        bot,
					"stats":      s.notifyStats(),
					"whatsapp":   map[string]any{"state": wa.State, "phone": wa.Phone, "pushName": wa.PushName, "error": wa.Error},
				}, nil
			},
		},
		{
			Name:        "notify_update_settings",
			Description: "Ubah pengaturan Notifikasi (saklar utama, jam tenang, zona waktu, batas peringatan disk/memori, interval ulang peringatan). Hanya field yang dikirim yang berubah.",
			Parameters: toolSchema(map[string]any{
				"enabled":          pBool("Saklar utama notifikasi"),
				"quietEnabled":     pBool("Aktifkan jam tenang"),
				"quietStart":       pStr("Awal jam tenang HH:MM"),
				"quietEnd":         pStr("Akhir jam tenang HH:MM"),
				"timezone":         pStr("Zona waktu IANA, mis. Asia/Makassar"),
				"diskPercent":      pInt("Ambang peringatan disk (%)"),
				"memPercent":       pInt("Ambang peringatan memori (%)"),
				"alertRepeatHours": pInt("Ulang peringatan tiap berapa jam"),
			}),
			Run: func(ctx context.Context, s *Server, args map[string]any) (any, error) {
				if s.notify == nil {
					return nil, errors.New("layanan notifikasi belum siap")
				}
				cur := s.notify.store.settings()
				if v, ok := argBoolOpt(args, "enabled"); ok {
					cur.Enabled = v
				}
				if v, ok := argBoolOpt(args, "quietEnabled"); ok {
					cur.QuietEnabled = v
				}
				if v, ok := argStrOpt(args, "quietStart"); ok {
					cur.QuietStart = v
				}
				if v, ok := argStrOpt(args, "quietEnd"); ok {
					cur.QuietEnd = v
				}
				if v, ok := argStrOpt(args, "timezone"); ok {
					cur.Timezone = v
				}
				if v, ok := argNumOpt(args, "diskPercent"); ok {
					cur.DiskPercent = int(v)
				}
				if v, ok := argNumOpt(args, "memPercent"); ok {
					cur.MemPercent = int(v)
				}
				if v, ok := argNumOpt(args, "alertRepeatHours"); ok {
					cur.AlertRepeatHours = int(v)
				}
				out, err := s.notify.store.saveSettings(cur)
				if err != nil {
					return nil, err
				}
				return out, nil
			},
		},
		{
			Name:        "notify_upsert_category",
			Description: "Tambah kategori notifikasi baru (tanpa key) atau ubah kategori yang ada (dengan key). Template memakai variabel seperti {server}, {judul}, {detail}, {waktu}; lihat template kategori lain untuk contoh.",
			Parameters: toolSchema(map[string]any{
				"key":         pStr("Key kategori yang sudah ada; kosongkan untuk membuat baru"),
				"name":        pStr("Nama kategori"),
				"description": pStr("Deskripsi singkat"),
				"enabled":     pBool("Aktif/nonaktif"),
				"template":    pStr("Template pesan WhatsApp"),
			}),
			Run: func(ctx context.Context, s *Server, args map[string]any) (any, error) {
				if s.notify == nil {
					return nil, errors.New("layanan notifikasi belum siap")
				}
				key := argStr(args, "key")
				var cat NotifyCategory
				if key != "" {
					cur, ok := s.notify.store.category(key)
					if !ok {
						return nil, fmt.Errorf("kategori %q tidak ditemukan", key)
					}
					cat = cur
				} else {
					cat = NotifyCategory{Enabled: true}
					if v, ok := argRawStrOpt(args, "template"); ok {
						cat.Template = v
					}
				}
				if v, ok := argStrOpt(args, "name"); ok {
					cat.Name = v
				}
				if v, ok := argStrOpt(args, "description"); ok {
					cat.Description = v
				}
				if v, ok := argBoolOpt(args, "enabled"); ok {
					cat.Enabled = v
				}
				if v, ok := argRawStrOpt(args, "template"); ok {
					cat.Template = v
				}
				out, err := s.notify.store.upsertCategory(cat, key == "")
				if err != nil {
					return nil, err
				}
				return out, nil
			},
		},
		{
			Name:        "notify_delete_category",
			Description: "Hapus kategori notifikasi kustom. Kategori bawaan tidak bisa dihapus (nonaktifkan saja dengan notify_upsert_category).",
			Parameters:  toolSchema(map[string]any{"key": pStr("Key kategori")}, "key"),
			Run: func(ctx context.Context, s *Server, args map[string]any) (any, error) {
				if s.notify == nil {
					return nil, errors.New("layanan notifikasi belum siap")
				}
				key := argStr(args, "key")
				if key == "" {
					return nil, errors.New("key wajib diisi")
				}
				if err := s.notify.store.deleteCategory(key); err != nil {
					return nil, err
				}
				return map[string]any{"ok": true, "deleted": key}, nil
			},
		},
		{
			Name:        "notify_upsert_recipient",
			Description: "Tambah penerima notifikasi baru (tanpa id) atau ubah yang ada (dengan id). Target bisa nomor WA (0812.../62812...) atau ID grup (@g.us). categories kosong = semua kategori.",
			Parameters: toolSchema(map[string]any{
				"id":         pStr("ID penerima yang sudah ada; kosongkan untuk membuat baru"),
				"name":       pStr("Nama penerima"),
				"target":     pStr("Nomor WhatsApp atau ID grup @g.us"),
				"type":       pStr("pribadi atau grup (opsional, terdeteksi otomatis)"),
				"enabled":    pBool("Aktif/nonaktif"),
				"categories": pStrArr("Daftar key kategori yang dikirimi; kosong = semua"),
			}),
			Run: func(ctx context.Context, s *Server, args map[string]any) (any, error) {
				if s.notify == nil {
					return nil, errors.New("layanan notifikasi belum siap")
				}
				id := argStr(args, "id")
				var rec NotifyRecipient
				if id != "" {
					found := false
					for _, r := range s.notify.store.recipients() {
						if r.ID == id {
							rec, found = r, true
							break
						}
					}
					if !found {
						return nil, fmt.Errorf("penerima %q tidak ditemukan", id)
					}
				} else {
					rec = NotifyRecipient{Enabled: true, Categories: []string{}}
				}
				if v, ok := argStrOpt(args, "name"); ok {
					rec.Name = v
				}
				if v, ok := argStrOpt(args, "target"); ok {
					rec.Target = v
				}
				if v, ok := argStrOpt(args, "type"); ok {
					rec.Type = v
				}
				if v, ok := argBoolOpt(args, "enabled"); ok {
					rec.Enabled = v
				}
				if v, ok := argStringsOpt(args, "categories"); ok {
					rec.Categories = v
				}
				return s.notify.store.upsertRecipient(rec)
			},
		},
		{
			Name:        "notify_delete_recipient",
			Description: "Hapus penerima notifikasi berdasarkan ID.",
			Parameters:  toolSchema(map[string]any{"id": pStr("ID penerima")}, "id"),
			Run: func(ctx context.Context, s *Server, args map[string]any) (any, error) {
				if s.notify == nil {
					return nil, errors.New("layanan notifikasi belum siap")
				}
				id := argStr(args, "id")
				if id == "" {
					return nil, errors.New("id wajib diisi")
				}
				if err := s.notify.store.deleteRecipient(id); err != nil {
					return nil, err
				}
				return map[string]any{"ok": true, "deleted": id}, nil
			},
		},
		{
			Name:        "notify_update_bot",
			Description: "Ubah konfigurasi bot WhatsApp di Notifikasi (aktif/nonaktif, daftar nomor izin, mode AI, model, nama/persona/pengetahuan, template balasan). Hanya field yang dikirim yang berubah.",
			Parameters: toolSchema(map[string]any{
				"enabled":       pBool("Aktifkan bot WhatsApp"),
				"allow":         pStrArr("Nomor yang diizinkan, mis. 62812..."),
				"mode":          pStr("natural | hybrid | template"),
				"model":         pStr("ID model AI; kosong = ikuti router"),
				"temperature":   pNum("0.1–1.5"),
				"maxWords":      pInt("20–600"),
				"historyTurns":  pInt("0–40"),
				"typingDelayMs": pInt("0–5000"),
				"name":          pStr("Nama asisten bot"),
				"persona":       pStr("Instruksi kepribadian"),
				"knowledge":     pStr("Pengetahuan tambahan"),
				"greeting":      pStr("Template sapaan"),
				"help":          pStr("Template menu bantuan"),
				"unknown":       pStr("Template jawaban tidak dikenal"),
				"forward":       pStr("Template konfirmasi teruskan ke terminal"),
			}),
			Run: func(ctx context.Context, s *Server, args map[string]any) (any, error) {
				if s.notify == nil {
					return nil, errors.New("layanan notifikasi belum siap")
				}
				bot := s.notify.store.botConfig()
				if v, ok := argBoolOpt(args, "enabled"); ok {
					bot.Enabled = v
				}
				if v, ok := argStringsOpt(args, "allow"); ok {
					bot.Allow = v
				}
				if v, ok := argStrOpt(args, "mode"); ok {
					bot.AI.Mode = v
				}
				if v, ok := argStrOpt(args, "model"); ok {
					bot.AI.Model = v
				}
				if v, ok := argNumOpt(args, "temperature"); ok {
					bot.AI.Temperature = v
				}
				if v, ok := argNumOpt(args, "maxWords"); ok {
					bot.AI.MaxWords = int(v)
				}
				if v, ok := argNumOpt(args, "historyTurns"); ok {
					bot.AI.HistoryTurns = int(v)
				}
				if v, ok := argNumOpt(args, "typingDelayMs"); ok {
					bot.AI.TypingDelayMs = int(v)
				}
				if v, ok := argRawStrOpt(args, "name"); ok {
					bot.AI.Name = v
				}
				if v, ok := argRawStrOpt(args, "persona"); ok {
					bot.AI.Persona = v
				}
				if v, ok := argRawStrOpt(args, "knowledge"); ok {
					bot.AI.Knowledge = v
				}
				if v, ok := argRawStrOpt(args, "greeting"); ok {
					bot.Templates.Greeting = v
				}
				if v, ok := argRawStrOpt(args, "help"); ok {
					bot.Templates.Help = v
				}
				if v, ok := argRawStrOpt(args, "unknown"); ok {
					bot.Templates.Unknown = v
				}
				if v, ok := argRawStrOpt(args, "forward"); ok {
					bot.Templates.Forward = v
				}
				return s.notify.store.saveBot(bot)
			},
		},
		{
			Name:        "notify_log",
			Description: "Baca catatan kegiatan Notifikasi terbaru (filter kategori/status opsional).",
			Parameters: toolSchema(map[string]any{
				"limit":    pInt("Jumlah entri (1–50, bawaan 15)"),
				"category": pStr("Filter key kategori"),
				"status":   pStr("Filter status: terkirim, sebagian, menunggu, gagal, tercatat"),
			}),
			Run: func(ctx context.Context, s *Server, args map[string]any) (any, error) {
				if s.notify == nil {
					return nil, errors.New("layanan notifikasi belum siap")
				}
				limit := argInt(args, "limit", 15)
				if limit < 1 {
					limit = 15
				}
				if limit > 50 {
					limit = 50
				}
				entries, total := s.notify.store.logEntries(argStr(args, "category"), argStr(args, "status"), 0, limit)
				return map[string]any{"entries": entries, "total": total}, nil
			},
		},
		{
			Name: "terminal_command",
			Description: "Jalankan perintah terminal dengan aturan yang sama persis seperti bot WhatsApp/Notifikasi: " +
				`!all (lihat semua sesi & nomornya), !s 2 (pilih sesi nomor 2 untuk melanjutkan sesi lama), !s 2 "pesan" (pilih sesi 2 lalu kirim pesan), ` +
				`!"pesan" (kirim ke terminal aktif; wajib tanda kutip ganda), !c "pesan" (buat sesi Claude baru lalu langsung jalankan pesan), ` +
				`!b "perintah" (buat sesi bash baru lalu langsung jalankan perintah), !c / !b (buat sesi baru tanpa pesan), !close N (tutup sesi terminal nomor N). ` +
				"Pilihan terminal aktif dipakai bersama bot WhatsApp. " +
				"Sampaikan balasan tool apa adanya; bila tidak ada terminal terbuka, balasannya \"Belum ada sesi terminal terbuka.\".",
			Parameters: toolSchema(map[string]any{
				"command": pStr(`Perintah lengkap berawalan !, contoh: !all, !s 2, !"ls -la", !c "kerjakan proyek ini", !close 2`),
			}, "command"),
			Run: assistantTerminalCommand,
		},
		{
			Name:        "whatsapp_status",
			Description: "Cek status sesi WhatsApp gateway (sesi yang sama dengan Notifikasi): tersambung, nomor, nama.",
			Parameters:  toolSchema(map[string]any{}),
			Run: func(ctx context.Context, s *Server, args map[string]any) (any, error) {
				if s.notify == nil {
					return nil, errors.New("layanan notifikasi belum siap")
				}
				c, cancel := context.WithTimeout(ctx, 6*time.Second)
				defer cancel()
				st := s.notify.wa.statusView(c, false)
				st.QR = ""
				return st, nil
			},
		},
		{
			Name:        "whatsapp_send",
			Description: "Kirim pesan WhatsApp lewat sesi gateway yang sama dengan Notifikasi. Target bisa nomor (0812.../62812...) atau ID grup @g.us.",
			Parameters: toolSchema(map[string]any{
				"target": pStr("Nomor tujuan atau ID grup"),
				"text":   pStr("Isi pesan"),
			}, "target", "text"),
			Run: func(ctx context.Context, s *Server, args map[string]any) (any, error) {
				if s.notify == nil {
					return nil, errors.New("layanan notifikasi belum siap")
				}
				target, _, err := normalizeChatTarget(argStr(args, "target"))
				if err != nil {
					return nil, err
				}
				text := argRawStr(args, "text")
				if strings.TrimSpace(text) == "" {
					return nil, errors.New("text wajib diisi")
				}
				c, cancel := context.WithTimeout(ctx, 45*time.Second)
				defer cancel()
				if err := s.notify.wa.sendText(c, target, text); err != nil {
					return nil, fmt.Errorf("gagal mengirim WhatsApp: %w", err)
				}
				return map[string]any{"ok": true, "target": target}, nil
			},
		},

		// ---------- Google Drive ----------
		{
			Name:        "drive_list",
			Description: "Cari/daftar berkas di Google Drive. query bebas (mis. nama berkas) atau query Drive lengkap; folderId untuk melihat isi folder. account opsional (email/id) bila ada beberapa akun Google tertaut.",
			Parameters: toolSchema(map[string]any{
				"query":     pStr("Kata kunci nama berkas atau query Drive lengkap"),
				"folderId":  pStr("ID folder untuk membatasi hasil"),
				"pageSize":  pInt("Jumlah maksimal (1–50)"),
				"pageToken": pStr("Token halaman berikutnya"),
				"account":   pStr("Email atau ID akun Google (opsional)"),
			}),
			Run: assistantDriveList,
		},
		{
			Name:        "drive_read",
			Description: "Baca metadata dan isi teks sebuah berkas Google Drive. Google Docs diekspor ke teks, Spreadsheet ke CSV. Berkas biner hanya dilaporkan metadatanya.",
			Parameters: toolSchema(map[string]any{
				"fileId":  pStr("ID berkas Drive"),
				"account": pStr("Email atau ID akun Google (opsional)"),
			}, "fileId"),
			Run: assistantDriveRead,
		},
		{
			Name:        "drive_create",
			Description: "Buat berkas baru di Google Drive. Isi content teks (UTF-8); mimeType bawaan text/plain (bisa text/markdown, application/json, dsb). folderId opsional untuk menaruh di folder tertentu.",
			Parameters: toolSchema(map[string]any{
				"name":     pStr("Nama berkas"),
				"content":  pStr("Isi berkas (teks)"),
				"mimeType": pStr("MIME type berkas"),
				"folderId": pStr("ID folder induk (opsional)"),
				"account":  pStr("Email atau ID akun Google (opsional)"),
			}, "name"),
			Run: assistantDriveCreate,
		},
		{
			Name:        "drive_update",
			Description: "Ubah nama dan/atau isi berkas Google Drive yang sudah ada (berkas non-Google-Docs untuk mengganti isi).",
			Parameters: toolSchema(map[string]any{
				"fileId":   pStr("ID berkas Drive"),
				"name":     pStr("Nama baru (opsional)"),
				"content":  pStr("Isi baru (opsional)"),
				"mimeType": pStr("MIME type isi baru (opsional)"),
				"account":  pStr("Email atau ID akun Google (opsional)"),
			}, "fileId"),
			Run: assistantDriveUpdate,
		},
		{
			Name:        "drive_trash",
			Description: "Pindahkan berkas Google Drive ke sampah (bisa dipulihkan). permanent=true menghapus permanen (hati-hati).",
			Parameters: toolSchema(map[string]any{
				"fileId":    pStr("ID berkas Drive"),
				"permanent": pBool("Hapus permanen (bawaan: pindah ke sampah)"),
				"account":   pStr("Email atau ID akun Google (opsional)"),
			}, "fileId"),
			Run: assistantDriveTrash,
		},
		{
			Name:        "drive_create_folder",
			Description: "Buat folder baru di Google Drive.",
			Parameters: toolSchema(map[string]any{
				"name":     pStr("Nama folder"),
				"folderId": pStr("ID folder induk (opsional)"),
				"account":  pStr("Email atau ID akun Google (opsional)"),
			}, "name"),
			Run: assistantDriveCreateFolder,
		},

		// ---------- Google Calendar ----------
		{
			Name:        "calendar_list_calendars",
			Description: "Daftar kalender Google yang bisa diakses akun tertaut (id, nama, primary).",
			Parameters: toolSchema(map[string]any{
				"account": pStr("Email atau ID akun Google (opsional)"),
			}),
			Run: assistantCalendarListCalendars,
		},
		{
			Name:        "calendar_list",
			Description: "Daftar acara di Google Calendar dalam rentang waktu. timeMin/timeMax format RFC3339; bawaan sekarang s.d. 30 hari ke depan. query untuk mencari judul/deskripsi.",
			Parameters: toolSchema(map[string]any{
				"calendarId": pStr("ID kalender (bawaan primary)"),
				"timeMin":    pStr("Awal rentang RFC3339"),
				"timeMax":    pStr("Akhir rentang RFC3339"),
				"query":      pStr("Kata kunci pencarian"),
				"maxResults": pInt("Jumlah maksimal (1–100, bawaan 20)"),
				"pageToken":  pStr("Token halaman berikutnya"),
				"account":    pStr("Email atau ID akun Google (opsional)"),
			}),
			Run: assistantCalendarList,
		},
		{
			Name:        "calendar_create",
			Description: "Buat acara baru di Google Calendar. start/end: RFC3339 (mis. 2026-12-17T09:00:00+08:00), waktu lokal tanpa zona (2026-12-17T09:00), atau tanggal YYYY-MM-DD untuk acara sepanjang hari.",
			Parameters: toolSchema(map[string]any{
				"calendarId":  pStr("ID kalender (bawaan primary)"),
				"summary":     pStr("Judul acara"),
				"description": pStr("Deskripsi"),
				"location":    pStr("Lokasi"),
				"start":       pStr("Waktu mulai"),
				"end":         pStr("Waktu selesai"),
				"timeZone":    pStr("Zona waktu IANA (bawaan dari Notifikasi/Asia/Makassar)"),
				"attendees":   pStrArr("Daftar email tamu"),
				"sendUpdates": pStr("none | all (bawaan none)"),
				"account":     pStr("Email atau ID akun Google (opsional)"),
			}, "summary", "start", "end"),
			Run: assistantCalendarCreate,
		},
		{
			Name:        "calendar_update",
			Description: "Ubah acara Google Calendar berdasarkan eventId. Hanya field yang dikirim yang berubah.",
			Parameters: toolSchema(map[string]any{
				"calendarId":  pStr("ID kalender (bawaan primary)"),
				"eventId":     pStr("ID acara"),
				"summary":     pStr("Judul baru"),
				"description": pStr("Deskripsi baru"),
				"location":    pStr("Lokasi baru"),
				"start":       pStr("Waktu mulai baru"),
				"end":         pStr("Waktu selesai baru"),
				"timeZone":    pStr("Zona waktu IANA"),
				"attendees":   pStrArr("Daftar email tamu pengganti"),
				"sendUpdates": pStr("none | all"),
				"account":     pStr("Email atau ID akun Google (opsional)"),
			}, "eventId"),
			Run: assistantCalendarUpdate,
		},
		{
			Name:        "calendar_delete",
			Description: "Hapus acara Google Calendar berdasarkan eventId.",
			Parameters: toolSchema(map[string]any{
				"calendarId":  pStr("ID kalender (bawaan primary)"),
				"eventId":     pStr("ID acara"),
				"sendUpdates": pStr("none | all"),
				"account":     pStr("Email atau ID akun Google (opsional)"),
			}, "eventId"),
			Run: assistantCalendarDelete,
		},

		// ---------- Google Maps ----------
		{
			Name:        "maps_geocode",
			Description: "Ubah alamat/nama tempat menjadi koordinat dan alamat terformat memakai Google Maps Geocoding API.",
			Parameters: toolSchema(map[string]any{
				"address":  pStr("Alamat atau nama tempat"),
				"language": pStr("Kode bahasa (bawaan id)"),
			}, "address"),
			Run: assistantMapsGeocode,
		},
		{
			Name:        "maps_search",
			Description: "Cari tempat (POI) dengan Google Maps Places Text Search: nama, alamat, rating, koordinat.",
			Parameters: toolSchema(map[string]any{
				"query":    pStr("Kueri pencarian, mis. 'kopi enak di Makassar'"),
				"location": pStr("Bias lokasi lat,lng (opsional)"),
				"radius":   pInt("Radius meter di sekitar location (opsional)"),
				"language": pStr("Kode bahasa (bawaan id)"),
			}, "query"),
			Run: assistantMapsSearch,
		},
		{
			Name:        "maps_directions",
			Description: "Hitung rute perjalanan (driving/walking/transit/bicycling) dengan Google Maps Directions API: ringkasan rute, jarak, durasi, dan langkah.",
			Parameters: toolSchema(map[string]any{
				"origin":      pStr("Titik awal (alamat atau lat,lng)"),
				"destination": pStr("Tujuan (alamat atau lat,lng)"),
				"mode":        pStr("driving | walking | transit | bicycling (bawaan driving)"),
			}, "origin", "destination"),
			Run: assistantMapsDirections,
		},
	}
	return append(tools, s.assistantMCPAssistantTools()...)
}

func assistantTerminalCommand(ctx context.Context, s *Server, args map[string]any) (any, error) {
	if s.notify == nil {
		return nil, errors.New("layanan notifikasi belum siap")
	}
	raw := argStr(args, "command")
	if raw == "" {
		return nil, errors.New("command wajib diisi, contoh: !all")
	}
	if !strings.HasPrefix(strings.TrimSpace(raw), "!") {
		raw = "!" + raw
	}
	return s.notify.execTerminalCommand(ctx, raw, s.notify.currentServerName(), s.notify.store.botConfig()), nil
}

func (s *Server) assistantStatusTool(ctx context.Context) map[string]any {
	out := map[string]any{}
	accs := []map[string]any{}
	for _, a := range s.assistant.store.accounts() {
		accs = append(accs, map[string]any{"id": a.ID, "email": a.Email, "name": a.Name})
	}
	out["googleAccounts"] = accs
	set := s.assistant.store.settings()
	out["googleOAuthConfigured"] = set.GoogleClientID != "" && set.GoogleClientSecret != ""
	out["mapsConfigured"] = set.MapsAPIKey != ""
	out["mcpServers"] = s.assistantMCPSummary()
	if s.notify != nil {
		wa := s.notify.liveState().WA
		out["whatsapp"] = map[string]any{"state": wa.State, "phone": wa.Phone, "pushName": wa.PushName, "error": wa.Error}
		out["notifyCategories"] = len(s.notify.store.categories())
		out["notifyRecipients"] = len(s.notify.store.recipients())
	}
	return out
}

func (s *Server) assistantOpenAITools() []map[string]any {
	tools := s.assistantTools()
	out := make([]map[string]any, 0, len(tools))
	for _, t := range tools {
		out = append(out, map[string]any{
			"type": "function",
			"function": map[string]any{
				"name":        t.Name,
				"description": t.Description,
				"parameters":  t.Parameters,
			},
		})
	}
	return out
}

func clipToolResult(b []byte) string {
	const maxRunes = 14000
	s := string(b)
	if len([]rune(s)) <= maxRunes {
		return s
	}
	wrapped, _ := json.Marshal(map[string]any{"truncated": true, "preview": clipRunes(s, maxRunes-500)})
	return string(wrapped)
}

func (s *Server) runAssistantTool(ctx context.Context, name string, args map[string]any) (result string, err error) {
	if args == nil {
		args = map[string]any{}
	}
	defer func() {
		if v := recover(); v != nil {
			err = fmt.Errorf("tool %s panic: %v", name, v)
			b, _ := json.Marshal(map[string]any{"error": err.Error()})
			result = string(b)
		}
	}()
	for _, t := range s.assistantTools() {
		if t.Name != name {
			continue
		}
		res, runErr := t.Run(ctx, s, args)
		if runErr != nil {
			b, _ := json.Marshal(map[string]any{"error": runErr.Error()})
			return string(b), runErr
		}
		b, mErr := json.Marshal(res)
		if mErr != nil {
			b, _ = json.Marshal(map[string]any{"error": "hasil tool tidak bisa diubah ke JSON"})
			return string(b), mErr
		}
		return clipToolResult(b), nil
	}
	b, _ := json.Marshal(map[string]any{"error": "tool tidak dikenal: " + name})
	return string(b), fmt.Errorf("tool tidak dikenal: %s", name)
}

func assistantToolSummary(name string, args map[string]any) string {
	for _, k := range []string{"name", "title", "summary", "query", "address", "fileId", "eventId", "target", "key", "id", "origin", "command", "text", "page_id", "database_id", "issueId", "designId", "team"} {
		if v := argStr(args, k); v != "" {
			return clipRunes(name+" · "+v, 110)
		}
	}
	return name
}
