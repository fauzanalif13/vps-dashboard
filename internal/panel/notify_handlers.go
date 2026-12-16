package panel

import (
	"context"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// ---------- helpers ----------

func (s *Server) needNotify() error {
	if s.notify == nil {
		return errf(503, "layanan notifikasi belum siap")
	}
	return nil
}

type categoryView struct {
	NotifyCategory
	Vars            []string          `json:"vars"`
	Sample          map[string]string `json:"sample"`
	DefaultTemplate string            `json:"defaultTemplate,omitempty"`
}

func categoryViewOf(c NotifyCategory) categoryView {
	sample := categorySampleOf(c.Key)
	vars := append([]string(nil), sample.Vars...)
	data := make(map[string]string, len(sample.Data))
	for k, v := range sample.Data {
		data[k] = v
	}
	v := categoryView{NotifyCategory: c, Vars: vars, Sample: data}
	if c.Builtin {
		for _, d := range builtinCategories {
			if d.Key == c.Key {
				v.DefaultTemplate = d.Template
				break
			}
		}
	}
	return v
}

func (s *Server) notifyStats() map[string]any {
	now := time.Now()
	start := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location()).Unix()
	entries, total := s.notify.store.logEntries("", "", 0, 1000)
	var todayLogged, todaySent, todayFailed, pending int
	var lastSent int64
	for _, e := range entries {
		if e.Status == "menunggu" {
			pending++
		}
		if e.TS >= start {
			todayLogged++
			switch e.Status {
			case "terkirim", "sebagian":
				todaySent++
			case "gagal":
				todayFailed++
			}
		}
		if (e.Status == "terkirim" || e.Status == "sebagian") && e.TS > lastSent {
			lastSent = e.TS
		}
	}
	return map[string]any{
		"todayLogged": todayLogged, "todaySent": todaySent, "todayFailed": todayFailed,
		"pending": pending, "totalLogged": total, "lastSentAt": lastSent,
	}
}

// ---------- GET /api/notify/status ----------

func (s *Server) handleNotifyStatus(w http.ResponseWriter, r *http.Request) error {
	if err := s.needNotify(); err != nil {
		return err
	}
	st := s.notify.store.settings()
	cats := s.notify.store.categories()
	recs := s.notify.store.recipients()
	activeCats := 0
	catList := make([]map[string]any, 0, len(cats))
	for _, c := range cats {
		if c.Enabled {
			activeCats++
		}
		catList = append(catList, map[string]any{
			"key": c.Key, "name": c.Name, "description": c.Description, "enabled": c.Enabled, "builtin": c.Builtin,
		})
	}
	activeRecs := 0
	for _, x := range recs {
		if x.Enabled {
			activeRecs++
		}
	}
	live := s.notify.liveState()
	wa := live.WA
	wa.QR = ""
	writeJSON(w, 200, map[string]any{
		"enabled":    st.Enabled,
		"settings":   st,
		"categories": catList,
		"activeCats": activeCats,
		"recipients": len(recs),
		"activeRecs": activeRecs,
		"wa":         wa,
		"stats":      s.notifyStats(),
		"live":       live,
		"botEnabled": s.notify.store.botConfig().Enabled,
		"serverName": s.notify.currentServerName(),
		"time":       time.Now().Unix(),
	})
	return nil
}

// ---------- GET /api/notify/log ----------

func (s *Server) handleNotifyLog(w http.ResponseWriter, r *http.Request) error {
	if err := s.needNotify(); err != nil {
		return err
	}
	q := r.URL.Query()
	offset, _ := strconv.Atoi(q.Get("offset"))
	limit, _ := strconv.Atoi(q.Get("limit"))
	entries, total := s.notify.store.logEntries(q.Get("category"), q.Get("status"), offset, limit)
	writeJSON(w, 200, map[string]any{"entries": entries, "total": total})
	return nil
}

// ---------- GET /api/notify/config ----------

func (s *Server) handleNotifyConfig(w http.ResponseWriter, r *http.Request) error {
	if err := s.needNotify(); err != nil {
		return err
	}
	cats := s.notify.store.categories()
	views := make([]categoryView, len(cats))
	for i, c := range cats {
		views[i] = categoryViewOf(c)
	}
	writeJSON(w, 200, map[string]any{
		"settings":       s.notify.store.settings(),
		"categories":     views,
		"recipients":     s.notify.store.recipients(),
		"bot":            s.notify.store.botConfig(),
		"botDefaults":    defaultBotTemplates,
		"customTemplate": customCategoryTemplate,
		"customVars":     customCategorySample.Vars,
		"customSample":   customCategorySample.Data,
		"timezones":      []string{"Asia/Makassar", "Asia/Jakarta", "Asia/Jayapura", "UTC"},
		"botLog":         s.notify.store.botLogs(),
	})
	return nil
}

// ---------- POST /api/notify/settings ----------

func (s *Server) handleNotifySettings(w http.ResponseWriter, r *http.Request) error {
	if err := s.needNotify(); err != nil {
		return err
	}
	var v NotifySettings
	if err := decode(r, &v); err != nil {
		return err
	}
	sv, err := s.notify.store.saveSettings(v)
	if err != nil {
		return errf(400, err.Error())
	}
	s.note(r, userOf(r).Username, "notify.settings", "", "ok", "")
	writeJSON(w, 200, sv)
	return nil
}

// ---------- categories ----------

type categoryReq struct {
	Key         string `json:"key"`
	Name        string `json:"name"`
	Description string `json:"description"`
	Enabled     bool   `json:"enabled"`
	Template    string `json:"template"`
}

func (s *Server) handleNotifyCategoryUpsert(w http.ResponseWriter, r *http.Request) error {
	if err := s.needNotify(); err != nil {
		return err
	}
	var q categoryReq
	if err := decode(r, &q); err != nil {
		return err
	}
	cat, err := s.notify.store.upsertCategory(NotifyCategory{
		Key: q.Key, Name: q.Name, Description: q.Description, Enabled: q.Enabled, Template: q.Template,
	}, q.Key == "")
	if err != nil {
		return errf(400, err.Error())
	}
	s.note(r, userOf(r).Username, "notify.category", cat.Key, "ok", "")
	writeJSON(w, 200, categoryViewOf(cat))
	return nil
}

func (s *Server) handleNotifyCategoryDelete(w http.ResponseWriter, r *http.Request) error {
	if err := s.needNotify(); err != nil {
		return err
	}
	var q struct {
		Key string `json:"key"`
	}
	if err := decode(r, &q); err != nil {
		return err
	}
	if err := s.notify.store.deleteCategory(q.Key); err != nil {
		return errf(400, err.Error())
	}
	s.note(r, userOf(r).Username, "notify.category.delete", q.Key, "ok", "")
	writeJSON(w, 200, map[string]any{"ok": true})
	return nil
}

func (s *Server) handleNotifyCategoryReset(w http.ResponseWriter, r *http.Request) error {
	if err := s.needNotify(); err != nil {
		return err
	}
	var q struct {
		Key string `json:"key"`
	}
	if err := decode(r, &q); err != nil {
		return err
	}
	cat, err := s.notify.store.resetCategoryTemplate(q.Key)
	if err != nil {
		return errf(400, err.Error())
	}
	writeJSON(w, 200, categoryViewOf(cat))
	return nil
}

// ---------- recipients ----------

func (s *Server) handleNotifyRecipientUpsert(w http.ResponseWriter, r *http.Request) error {
	if err := s.needNotify(); err != nil {
		return err
	}
	var q NotifyRecipient
	if err := decode(r, &q); err != nil {
		return err
	}
	rec, err := s.notify.store.upsertRecipient(q)
	if err != nil {
		return errf(400, err.Error())
	}
	s.note(r, userOf(r).Username, "notify.recipient", rec.Name, "ok", "")
	writeJSON(w, 200, rec)
	return nil
}

func (s *Server) handleNotifyRecipientDelete(w http.ResponseWriter, r *http.Request) error {
	if err := s.needNotify(); err != nil {
		return err
	}
	var q struct {
		ID string `json:"id"`
	}
	if err := decode(r, &q); err != nil {
		return err
	}
	if err := s.notify.store.deleteRecipient(q.ID); err != nil {
		return errf(400, err.Error())
	}
	s.note(r, userOf(r).Username, "notify.recipient.delete", q.ID, "ok", "")
	writeJSON(w, 200, map[string]any{"ok": true})
	return nil
}

// ---------- test message ----------

func (s *Server) handleNotifyTest(w http.ResponseWriter, r *http.Request) error {
	if err := s.needNotify(); err != nil {
		return err
	}
	var q struct {
		RecipientID string `json:"recipientId"`
		Target      string `json:"target"`
	}
	if err := decode(r, &q); err != nil {
		return err
	}
	target := ""
	if q.RecipientID != "" {
		for _, rec := range s.notify.store.recipients() {
			if rec.ID == q.RecipientID {
				target = rec.Target
				break
			}
		}
		if target == "" {
			return errf(404, "penerima tidak ditemukan")
		}
	} else if q.Target != "" {
		t, _, err := normalizeChatTarget(q.Target)
		if err != nil {
			return errf(400, err.Error())
		}
		target = t
	} else {
		return errf(400, "pilih penerima atau isi nomor tujuan")
	}
	st := s.notify.store.settings()
	server := s.notify.currentServerName()
	text := renderTemplate("*{server} · Pesan uji*\nNotifikasi WhatsApp dari dashboard sudah tersambung.\nWaktu: {waktu}\n\nPesan ini dikirim sebagai uji, bukan kegiatan VPS.", map[string]string{
		"server": server, "waktu": noteTimeVars(time.Now().Unix(), st.Timezone, server, "")["waktu"],
	}, []string{"server", "waktu"})
	c, cancel := context.WithTimeout(r.Context(), 45*time.Second)
	defer cancel()
	if err := s.notify.wa.sendText(c, target, text); err != nil {
		return errf(502, "gagal mengirim pesan uji: "+err.Error())
	}
	s.note(r, userOf(r).Username, "notify.test", target, "ok", "")
	writeJSON(w, 200, map[string]any{"ok": true, "target": target})
	return nil
}

// ---------- preview ----------

func (s *Server) handleNotifyPreview(w http.ResponseWriter, r *http.Request) error {
	if err := s.needNotify(); err != nil {
		return err
	}
	var q struct {
		CategoryKey string `json:"categoryKey"`
		Template    string `json:"template"`
	}
	if err := decode(r, &q); err != nil {
		return err
	}
	st := s.notify.store.settings()
	catName := "Kategori"
	if c, ok := s.notify.store.category(q.CategoryKey); ok {
		catName = c.Name
	}
	sample := categorySampleOf(q.CategoryKey)
	vars := noteTimeVars(time.Now().Unix(), st.Timezone, s.notify.currentServerName(), catName)
	for k, v := range sample.Data {
		if _, exists := vars[k]; !exists {
			vars[k] = v
		}
	}
	known := append(append([]string(nil), sample.Vars...), "server", "waktu", "tanggal", "kategori")
	text := renderTemplate(q.Template, vars, known)
	writeJSON(w, 200, map[string]any{"text": text, "vars": vars, "varsList": sample.Vars})
	return nil
}

// ---------- bot config ----------

func (s *Server) handleNotifyBotSave(w http.ResponseWriter, r *http.Request) error {
	if err := s.needNotify(); err != nil {
		return err
	}
	var q BotConfig
	if err := decode(r, &q); err != nil {
		return err
	}
	saved, err := s.notify.store.saveBot(q)
	if err != nil {
		return errf(400, err.Error())
	}
	s.note(r, userOf(r).Username, "notify.bot", "", "ok", "")
	writeJSON(w, 200, saved)
	return nil
}

// ---------- refresh now ----------

func (s *Server) handleNotifyRefresh(w http.ResponseWriter, r *http.Request) error {
	if err := s.needNotify(); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	s.notify.tick(ctx)
	writeJSON(w, 200, map[string]any{"ok": true})
	return nil
}

// ---------- WhatsApp gateway ----------

func (s *Server) handleNotifyWAStatus(w http.ResponseWriter, r *http.Request) error {
	if err := s.needNotify(); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	st := s.notify.wa.statusView(ctx, true)
	writeJSON(w, 200, st)
	return nil
}

func (s *Server) handleNotifyWAConnect(w http.ResponseWriter, r *http.Request) error {
	if err := s.needNotify(); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(r.Context(), 35*time.Second)
	defer cancel()
	if err := s.notify.wa.ensureSession(ctx); err != nil {
		return errf(502, err.Error())
	}
	// Give wa-go a moment to enter STARTING/SCAN_QR_CODE.
	time.Sleep(700 * time.Millisecond)
	writeJSON(w, 200, s.notify.wa.statusView(ctx, true))
	return nil
}

func (s *Server) handleNotifyWAPair(w http.ResponseWriter, r *http.Request) error {
	if err := s.needNotify(); err != nil {
		return err
	}
	var q struct {
		Phone string `json:"phone"`
	}
	if err := decode(r, &q); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(r.Context(), 35*time.Second)
	defer cancel()
	code, err := s.notify.wa.pair(ctx, q.Phone)
	if err != nil {
		return errf(502, err.Error())
	}
	writeJSON(w, 200, map[string]any{"code": code})
	return nil
}

func (s *Server) handleNotifyWALogout(w http.ResponseWriter, r *http.Request) error {
	if err := s.needNotify(); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(r.Context(), 25*time.Second)
	defer cancel()
	if err := s.notify.wa.logout(ctx); err != nil {
		return errf(502, err.Error())
	}
	s.note(r, userOf(r).Username, "notify.wa.logout", s.notify.wa.session, "ok", "")
	writeJSON(w, 200, s.notify.wa.statusView(ctx, false))
	return nil
}

func (s *Server) handleNotifyWARestart(w http.ResponseWriter, r *http.Request) error {
	if err := s.needNotify(); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	info, err := s.notify.wa.sessionInfo(ctx)
	if err != nil || info == nil {
		if err := s.notify.wa.ensureSession(ctx); err != nil {
			return errf(502, err.Error())
		}
	} else if info.Status == "STOPPED" || info.Status == "FAILED" {
		if err := s.notify.wa.start(ctx); err != nil {
			return errf(502, err.Error())
		}
	} else {
		if err := s.notify.wa.restart(ctx); err != nil {
			return errf(502, err.Error())
		}
	}
	time.Sleep(500 * time.Millisecond)
	writeJSON(w, 200, s.notify.wa.statusView(ctx, true))
	return nil
}

func (s *Server) handleNotifyWAGroups(w http.ResponseWriter, r *http.Request) error {
	if err := s.needNotify(); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(r.Context(), 25*time.Second)
	defer cancel()
	groups, err := s.notify.wa.groups(ctx)
	if err != nil {
		return errf(502, err.Error())
	}
	if groups == nil {
		groups = []waGroup{}
	}
	writeJSON(w, 200, map[string]any{"groups": groups})
	return nil
}

// splitTrim splits a comma-separated env value.
func splitTrim(v string) []string {
	out := []string{}
	for _, p := range strings.Split(v, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}
