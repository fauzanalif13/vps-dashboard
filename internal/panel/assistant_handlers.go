package panel

import (
	"context"
	"fmt"
	"html"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"
)

// ============================================================================
// Endpoint AI Assistant (admin). Semua route /api/assistant/* (kecuali
// callback OAuth dari Google) melewati s.admin + s.feature("assistant").
// ============================================================================

func (s *Server) assistantPublicSettings(set AssistantSettings) map[string]any {
	return map[string]any{
		"model":                    set.Model,
		"systemPrompt":             set.SystemPrompt,
		"publicUrl":                set.PublicURL,
		"googleClientId":           set.GoogleClientID,
		"hasGoogleClientSecret":    set.GoogleClientSecret != "",
		"hasMapsApiKey":            set.MapsAPIKey != "",
		"maxSteps":                 set.MaxSteps,
		"temperature":              set.Temperature,
		"historyTurns":             set.HistoryTurns,
	}
}

func (s *Server) assistantPublicAccounts() []map[string]any {
	accs := s.assistant.store.accounts()
	out := make([]map[string]any, 0, len(accs))
	for _, a := range accs {
		out = append(out, map[string]any{
			"id": a.ID, "email": a.Email, "name": a.Name, "picture": a.Picture,
			"scopes": a.Scopes, "connectedAt": a.ConnectedAt, "lastUsedAt": a.LastUsedAt,
			"hasRefresh": a.RefreshToken != "", "error": a.Error,
		})
	}
	return out
}

func (s *Server) assistantChatSummaries() []map[string]any {
	chats := s.assistant.store.chats()
	out := make([]map[string]any, 0, len(chats))
	for _, c := range chats {
		preview := ""
		for i := len(c.Messages) - 1; i >= 0; i-- {
			if strings.TrimSpace(c.Messages[i].Text) != "" {
				preview = clipRunes(strings.TrimSpace(c.Messages[i].Text), 120)
				break
			}
		}
		title := strings.TrimSpace(c.Title)
		if title == "" {
			title = "Percakapan baru"
		}
		out = append(out, map[string]any{
			"id": c.ID, "title": title, "created": c.Created, "updated": c.Updated,
			"source": c.Source, "count": len(c.Messages), "preview": preview,
		})
	}
	return out
}

func (s *Server) assistantWAView(ctx context.Context) any {
	if s.notify == nil {
		return map[string]any{"state": "disabled"}
	}
	c, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	st := s.notify.wa.statusView(c, false)
	st.QR = ""
	return st
}

func (s *Server) handleAssistantConfig(w http.ResponseWriter, r *http.Request) error {
	set := s.assistant.store.settings()
	routerModel := ""
	if cred, err := s.routerCredentials(r); err == nil && cred != nil {
		routerModel = cred.Model
	}
	writeJSON(w, 200, map[string]any{
		"settings":    s.assistantPublicSettings(set),
		"accounts":    s.assistantPublicAccounts(),
		"chats":       s.assistantChatSummaries(),
		"redirectUri": s.assistantRedirectURI(r, set),
		"routerModel": routerModel,
		"wa":          s.assistantWAView(r.Context()),
		"toolCount":   len(s.assistantTools()),
	})
	return nil
}

func (s *Server) handleAssistantSettings(w http.ResponseWriter, r *http.Request) error {
	var q struct {
		Model                   string  `json:"model"`
		SystemPrompt            string  `json:"systemPrompt"`
		PublicURL               string  `json:"publicUrl"`
		GoogleClientID          string  `json:"googleClientId"`
		GoogleClientSecret      string  `json:"googleClientSecret"`
		MapsAPIKey              string  `json:"mapsApiKey"`
		MaxSteps                int     `json:"maxSteps"`
		Temperature             float64 `json:"temperature"`
		HistoryTurns            int     `json:"historyTurns"`
		ClearGoogleClientSecret bool    `json:"clearGoogleClientSecret"`
		ClearMapsAPIKey         bool    `json:"clearMapsApiKey"`
	}
	if err := decode(r, &q); err != nil {
		return err
	}
	cur := s.assistant.store.settings()
	next := cur
	next.Model = strings.TrimSpace(q.Model)
	next.SystemPrompt = q.SystemPrompt
	next.PublicURL = q.PublicURL
	next.GoogleClientID = q.GoogleClientID
	next.MaxSteps = q.MaxSteps
	next.Temperature = q.Temperature
	next.HistoryTurns = q.HistoryTurns
	if strings.TrimSpace(q.GoogleClientSecret) != "" {
		next.GoogleClientSecret = strings.TrimSpace(q.GoogleClientSecret)
	}
	if q.ClearGoogleClientSecret {
		next.GoogleClientSecret = ""
	}
	if strings.TrimSpace(q.MapsAPIKey) != "" {
		next.MapsAPIKey = strings.TrimSpace(q.MapsAPIKey)
	}
	if q.ClearMapsApiKey {
		next.MapsAPIKey = ""
	}
	saved, err := s.assistant.store.saveSettings(next)
	if err != nil {
		return errf(400, err.Error())
	}
	s.note(r, userOf(r).Username, "assistant.settings", "", "ok", "")
	writeJSON(w, 200, map[string]any{
		"settings":    s.assistantPublicSettings(saved),
		"redirectUri": s.assistantRedirectURI(r, saved),
	})
	return nil
}

func (s *Server) handleAssistantChats(w http.ResponseWriter, r *http.Request) error {
	writeJSON(w, 200, map[string]any{"chats": s.assistantChatSummaries()})
	return nil
}

func (s *Server) handleAssistantChatNew(w http.ResponseWriter, r *http.Request) error {
	chat := s.assistant.store.createChat("web")
	writeJSON(w, 200, map[string]any{"chat": chat})
	return nil
}

func (s *Server) handleAssistantChatGet(w http.ResponseWriter, r *http.Request) error {
	id := strings.TrimSpace(r.URL.Query().Get("id"))
	if id == "" {
		chats := s.assistant.store.chats()
		if len(chats) == 0 {
			writeJSON(w, 200, map[string]any{"chat": nil})
			return nil
		}
		writeJSON(w, 200, map[string]any{"chat": chats[0]})
		return nil
	}
	chat, ok := s.assistant.store.chat(id)
	if !ok {
		return errf(404, "percakapan tidak ditemukan")
	}
	writeJSON(w, 200, map[string]any{"chat": chat})
	return nil
}

func (s *Server) handleAssistantChatDelete(w http.ResponseWriter, r *http.Request) error {
	var q struct {
		ID string `json:"id"`
	}
	if err := decode(r, &q); err != nil {
		return err
	}
	id := strings.TrimSpace(q.ID)
	if id == "" {
		return errf(400, "id percakapan wajib diisi")
	}
	removed := s.assistant.store.deleteChat(id)
	s.note(r, userOf(r).Username, "assistant.chat.delete", clipRunes(id, 40), "ok", "")
	writeJSON(w, 200, map[string]any{"ok": true, "removed": removed})
	return nil
}

func (s *Server) handleAssistantChatClear(w http.ResponseWriter, r *http.Request) error {
	var q struct {
		ID string `json:"id"`
	}
	if err := decode(r, &q); err != nil {
		return err
	}
	id := strings.TrimSpace(q.ID)
	if id == "" {
		return errf(400, "id percakapan wajib diisi")
	}
	ok := s.assistant.store.clearChat(id)
	writeJSON(w, 200, map[string]any{"ok": ok})
	return nil
}

func (s *Server) handleAssistantChatSend(w http.ResponseWriter, r *http.Request) error {
	var q struct {
		ChatID string `json:"chatId"`
		Text   string `json:"text"`
	}
	if err := decode(r, &q); err != nil {
		return err
	}
	text := strings.TrimSpace(q.Text)
	if text == "" {
		return errf(400, "pesan kosong")
	}
	if len([]rune(text)) > 12000 {
		return errf(400, "pesan terlalu panjang (maks. 12000 karakter)")
	}
	chatID := strings.TrimSpace(q.ChatID)
	if chatID == "" {
		chat := s.assistant.store.createChat("web")
		chatID = chat.ID
	} else if _, ok := s.assistant.store.chat(chatID); !ok {
		return errf(404, "percakapan tidak ditemukan")
	}
	ctx, cancel := context.WithTimeout(r.Context(), 170*time.Second)
	defer cancel()
	msg, err := s.assistant.runTurn(ctx, chatID, text, "web", userOf(r).Username)
	chat, _ := s.assistant.store.chat(chatID)
	resp := map[string]any{"chatId": chatID, "chat": chat, "message": msg}
	if err != nil {
		resp["error"] = err.Error()
	}
	writeJSON(w, 200, resp)
	return nil
}

func (s *Server) handleAssistantGoogleConnect(w http.ResponseWriter, r *http.Request) error {
	var q struct {
		LoginHint string `json:"loginHint"`
	}
	// Body boleh kosong ({}), jadi abaikan error decode.
	_ = decode(r, &q)
	set := s.assistant.store.settings()
	if set.GoogleClientID == "" || set.GoogleClientSecret == "" {
		return errf(400, "Isi Google Client ID dan Client Secret dulu di tab Pengaturan.")
	}
	redirect := s.assistantRedirectURI(r, set)
	state := s.assistant.putState(userOf(r).Username, redirect)
	authURL := googleAuthorizeURL(set.GoogleClientID, redirect, state)
	if hint := strings.TrimSpace(q.LoginHint); hint != "" {
		authURL += "&login_hint=" + url.QueryEscape(hint)
	}
	writeJSON(w, 200, map[string]any{"url": authURL, "redirectUri": redirect})
	return nil
}

func assistantCallbackHTML(title, message, target string) string {
	meta := ""
	link := ""
	if target != "" {
		meta = `<meta http-equiv="refresh" content="1;url=` + html.EscapeString(target) + `">`
		link = `<p><a href="` + html.EscapeString(target) + `">Kembali ke dashboard</a></p>`
	} else {
		link = `<p><a href="/#/assistant/google">Kembali ke AI Assistant</a></p>`
	}
	return `<!doctype html><html lang="id"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1">` +
		meta + `<title>` + html.EscapeString(title) + `</title>` +
		`<style>body{margin:0;min-height:100vh;display:grid;place-items:center;background:#0e0e10;color:#f4f2ec;font:15px/1.6 system-ui;padding:24px}` +
		`.box{max-width:460px;background:#18181b;border:1.5px solid #2c2c31;border-radius:20px;padding:24px}a{color:#cfff4a}h1{font-size:20px;margin:0 0 10px}p{margin:8px 0;color:#a8a8ae}</style></head>` +
		`<body><div class="box"><h1>` + html.EscapeString(title) + `</h1><p>` + html.EscapeString(message) + `</p>` + link + `</div></body></html>`
}

func (s *Server) handleAssistantGoogleCallback(w http.ResponseWriter, r *http.Request) {
	fail := func(status int, msg string) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(status)
		_, _ = w.Write([]byte(assistantCallbackHTML("Koneksi Google gagal", msg, "")))
	}
	q := r.URL.Query()
	if e := strings.TrimSpace(q.Get("error")); e != "" {
		desc := strings.TrimSpace(q.Get("error_description"))
		if desc != "" {
			e += ": " + desc
		}
		fail(http.StatusBadRequest, "Google menolak permintaan ("+e+").")
		return
	}
	st, ok := s.assistant.takeState(strings.TrimSpace(q.Get("state")))
	if !ok {
		fail(http.StatusBadRequest, "Sesi OAuth tidak valid atau sudah kedaluwarsa. Ulangi menautkan akun dari halaman AI Assistant.")
		return
	}
	code := strings.TrimSpace(q.Get("code"))
	if code == "" {
		fail(http.StatusBadRequest, "Kode otorisasi Google tidak ada.")
		return
	}
	set := s.assistant.store.settings()
	if set.GoogleClientID == "" || set.GoogleClientSecret == "" {
		fail(http.StatusBadRequest, "Google Client ID / Client Secret belum diisi.")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	tok, err := exchangeGoogleCode(ctx, set.GoogleClientID, set.GoogleClientSecret, st.RedirectURI, code)
	if err != nil {
		fail(http.StatusBadGateway, "Gagal menukar kode Google: "+err.Error())
		return
	}
	info, err := fetchGoogleUserInfo(ctx, tok.AccessToken)
	if err != nil {
		fail(http.StatusBadGateway, err.Error())
		return
	}
	if info.Email == "" && info.Sub == "" {
		fail(http.StatusBadGateway, "Google tidak mengembalikan identitas akun.")
		return
	}
	expiry := time.Now().Unix() + tok.ExpiresIn
	if tok.ExpiresIn <= 0 {
		expiry = time.Now().Unix() + 3000
	}
	scopes := strings.Fields(tok.Scope)
	if len(scopes) == 0 {
		scopes = append([]string(nil), googleOAuthScopes...)
	}
	acc, err := s.assistant.store.upsertAccount(GoogleAccount{
		Sub: info.Sub, Email: info.Email, Name: info.Name, Picture: info.Picture,
		Scopes: scopes, RefreshToken: tok.RefreshToken, AccessToken: tok.AccessToken, Expiry: expiry,
	})
	if err != nil {
		fail(http.StatusInternalServerError, "Akun Google tidak bisa disimpan: "+err.Error())
		return
	}
	s.note(r, st.UserID, "assistant.google.connect", acc.Email, "ok", "scopes: "+strings.Join(scopes, " "))
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = w.Write([]byte(assistantCallbackHTML("Akun Google tertaut",
		"Akun "+acc.Email+" berhasil ditautkan. Mengalihkan kembali ke dashboard…",
		"/#/assistant/google?connected=1")))
}

func (s *Server) handleAssistantGoogleDisconnect(w http.ResponseWriter, r *http.Request) error {
	var q struct {
		ID string `json:"id"`
	}
	if err := decode(r, &q); err != nil {
		return err
	}
	id := strings.TrimSpace(q.ID)
	if id == "" {
		return errf(400, "id akun wajib diisi")
	}
	acc, err := s.assistant.store.removeAccount(id)
	if err != nil {
		return errf(404, err.Error())
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	revokeGoogleToken(ctx, acc.RefreshToken)
	s.note(r, userOf(r).Username, "assistant.google.disconnect", acc.Email, "ok", "")
	writeJSON(w, 200, map[string]any{"ok": true, "accounts": s.assistantPublicAccounts()})
	return nil
}

// sortedAccounts keeps a deterministic order for callers that only need the
// count/list of linked accounts.
func sortedAccounts(accs []GoogleAccount) []GoogleAccount {
	out := append([]GoogleAccount(nil), accs...)
	sort.SliceStable(out, func(i, j int) bool { return out[i].ConnectedAt > out[j].ConnectedAt })
	return out
}
