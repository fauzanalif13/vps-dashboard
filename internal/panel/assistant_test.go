package panel

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

type rtFunc func(*http.Request) (*http.Response, error)

func (f rtFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func newAssistantTestServer(t *testing.T) (*Server, string) {
	t.Helper()
	dir := t.TempDir()
	nst, err := openNotifyStore(dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	ast, err := openAssistantStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	s := &Server{hosts: map[string]bool{}, feats: parseFeatures("")}
	s.notify = newNotifyService(s, nst)
	s.assistant = newAssistantService(s, ast)
	return s, dir
}

func TestAssistantStoreAndChats(t *testing.T) {
	_, dir := newAssistantTestServer(t)
	st, err := openAssistantStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	if got := st.settings(); got.MaxSteps != 8 || got.Temperature == 0 || got.HistoryTurns != 16 {
		t.Fatalf("default settings = %+v", got)
	}
	bad := st.settings()
	bad.Model = "bad model name"
	if _, err := st.saveSettings(bad); err == nil {
		t.Fatal("invalid model accepted")
	}
	bad = st.settings()
	bad.PublicURL = "ftp://x"
	if _, err := st.saveSettings(bad); err == nil {
		t.Fatal("invalid public url accepted")
	}
	want := st.settings()
	want.Model = "deepseek/deepseek-flash"
	want.PublicURL = "https://host.ts.net:8443/"
	want.GoogleClientID = "cid"
	want.GoogleClientSecret = "secret"
	if _, err := st.saveSettings(want); err != nil {
		t.Fatal(err)
	}
	got := st.settings()
	if got.PublicURL != "https://host.ts.net:8443" || got.GoogleClientSecret != "secret" {
		t.Fatalf("saved settings = %+v", got)
	}

	acc, err := st.upsertAccount(GoogleAccount{Sub: "s1", Email: "a@example.com", RefreshToken: "r1", AccessToken: "at", Expiry: 123})
	if err != nil || acc.ID == "" {
		t.Fatalf("upsert account: %+v %v", acc, err)
	}
	acc2, err := st.upsertAccount(GoogleAccount{Sub: "s1", Email: "a@example.com", AccessToken: "at2", Expiry: 456})
	if err != nil {
		t.Fatal(err)
	}
	if acc2.ID != acc.ID || acc2.RefreshToken != "r1" || acc2.AccessToken != "at2" {
		t.Fatalf("upsert should merge & keep refresh token: %+v", acc2)
	}
	if _, err := st.upsertAccount(GoogleAccount{Sub: "s2", Email: "b@example.com"}); err != nil {
		t.Fatal(err)
	}
	if len(st.accounts()) != 2 {
		t.Fatalf("accounts = %d", len(st.accounts()))
	}
	if a, ok := st.account("B@EXAMPLE.COM"); !ok || a.Sub != "s2" {
		t.Fatalf("account by email: %+v %v", a, ok)
	}

	chat := st.createChat("web")
	for i := 0; i < assistantChatMessagesMax+5; i++ {
		if _, err := st.appendMessage(chat.ID, AssistantMessage{Role: "user", Text: "halo " + string(rune('a'+i%26))}); err != nil {
			t.Fatal(err)
		}
	}
	c, ok := st.chat(chat.ID)
	if !ok || len(c.Messages) != assistantChatMessagesMax {
		t.Fatalf("chat kept = %d, want %d", len(c.Messages), assistantChatMessagesMax)
	}
	if c.Title == "" {
		t.Fatal("chat title not set")
	}
	if !st.clearChat(chat.ID) {
		t.Fatal("clearChat failed")
	}
	if c, _ := st.chat(chat.ID); len(c.Messages) != 0 {
		t.Fatal("clearChat left messages")
	}
	if !st.deleteChat(chat.ID) {
		t.Fatal("deleteChat failed")
	}
	if _, ok := st.chat(chat.ID); ok {
		t.Fatal("deleted chat still present")
	}
}

func TestAssistantArgHelpers(t *testing.T) {
	args := map[string]any{
		"name": " Laporan ",
		"flag": true,
		"num":  float64(12),
		"list": []any{"a", " b ", 3},
		"csv":  "x, y ,, z",
		"raw":  "  isi  ",
	}
	if v, ok := argStrOpt(args, "name"); !ok || v != "Laporan" {
		t.Fatalf("argStrOpt = %q %v", v, ok)
	}
	if v, _ := argRawStrOpt(args, "raw"); v != "  isi  " {
		t.Fatalf("argRawStrOpt = %q", v)
	}
	if v, ok := argBoolOpt(args, "flag"); !ok || !v {
		t.Fatal("argBoolOpt failed")
	}
	if argInt(args, "num", 0) != 12 {
		t.Fatal("argInt failed")
	}
	if v, ok := argStringsOpt(args, "list"); !ok || len(v) != 3 || v[1] != "b" {
		t.Fatalf("argStringsOpt list = %v %v", v, ok)
	}
	if v, ok := argStringsOpt(args, "csv"); !ok || strings.Join(v, "|") != "x|y|z" {
		t.Fatalf("argStringsOpt csv = %v", v)
	}
	if _, ok := argStringsOpt(args, "missing"); ok {
		t.Fatal("missing key reported present")
	}
}

func TestCalendarTimeArg(t *testing.T) {
	m, err := calendarTimeArg("2026-12-17", "", "Asia/Makassar")
	if err != nil || m["date"] != "2026-12-17" {
		t.Fatalf("date-only = %v %v", m, err)
	}
	m, err = calendarTimeArg("2026-12-17T09:00:00+08:00", "Asia/Makassar", "UTC")
	if err != nil || !strings.HasPrefix(m["dateTime"].(string), "2026-12-17T09:00:00") || m["timeZone"] != "Asia/Makassar" {
		t.Fatalf("rfc3339 = %v %v", m, err)
	}
	m, err = calendarTimeArg("2026-12-17T09:00", "Asia/Makassar", "UTC")
	if err != nil || m["dateTime"] != "2026-12-17T09:00:00+08:00" || m["timeZone"] != "Asia/Makassar" {
		t.Fatalf("naive local = %v %v", m, err)
	}
	if _, err := calendarTimeArg("besok pagi", "", "UTC"); err == nil {
		t.Fatal("garbage time accepted")
	}
}

func TestAssistantNotifyToolsCRUD(t *testing.T) {
	s, _ := newAssistantTestServer(t)
	ctx := context.Background()

	res, err := s.runAssistantTool(ctx, "notify_update_settings", map[string]any{"enabled": true, "timezone": "Asia/Makassar", "diskPercent": float64(85)})
	if err != nil || !strings.Contains(res, "Asia/Makassar") {
		t.Fatalf("update settings: %s %v", res, err)
	}
	if st := s.notify.store.settings(); !st.Enabled || st.DiskPercent != 85 {
		t.Fatalf("settings not saved: %+v", st)
	}

	res, err = s.runAssistantTool(ctx, "notify_upsert_category", map[string]any{"name": "Kegiatan Khusus", "enabled": true, "template": "Halo {server}"})
	if err != nil {
		t.Fatalf("upsert category: %s %v", res, err)
	}
	var cat NotifyCategory
	if err := json.Unmarshal([]byte(res), &cat); err != nil || cat.Key == "" || cat.Builtin {
		t.Fatalf("category result = %s %v", res, err)
	}
	res, err = s.runAssistantTool(ctx, "notify_upsert_recipient", map[string]any{"name": "Saya", "target": "0812-3456-7890", "enabled": true, "categories": []any{cat.Key}})
	if err != nil {
		t.Fatalf("upsert recipient: %s %v", res, err)
	}
	var rec NotifyRecipient
	if err := json.Unmarshal([]byte(res), &rec); err != nil || rec.ID == "" || rec.Target != "6281234567890@c.us" {
		t.Fatalf("recipient result = %s %v", res, err)
	}
	res, err = s.runAssistantTool(ctx, "notify_get_summary", map[string]any{})
	if err != nil || !strings.Contains(res, cat.Key) || !strings.Contains(res, rec.ID) {
		t.Fatalf("summary: %s %v", res, err)
	}
	if _, err := s.runAssistantTool(ctx, "notify_delete_recipient", map[string]any{"id": rec.ID}); err != nil {
		t.Fatalf("delete recipient: %v", err)
	}
	if _, err := s.runAssistantTool(ctx, "notify_delete_category", map[string]any{"key": cat.Key}); err != nil {
		t.Fatalf("delete category: %v", err)
	}
	if _, err := s.runAssistantTool(ctx, "notify_delete_category", map[string]any{"key": "container"}); err == nil {
		t.Fatal("builtin category deleted")
	}
	if _, err := s.runAssistantTool(ctx, "tidak_ada", nil); err == nil {
		t.Fatal("unknown tool succeeded")
	}
}

func TestAssistantGoogleOAuthDriveCalendarMaps(t *testing.T) {
	var seenAuth []string
	fake := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.URL.Path == "/token":
			_ = r.ParseForm()
			if r.Form.Get("grant_type") == "refresh_token" && r.Form.Get("refresh_token") != "r1" {
				t.Errorf("refresh token = %q", r.Form.Get("refresh_token"))
			}
			if r.Form.Get("grant_type") == "authorization_code" && r.Form.Get("code") != "thecode" {
				t.Errorf("code = %q", r.Form.Get("code"))
			}
			_, _ = w.Write([]byte(`{"access_token":"at-new","refresh_token":"r1","expires_in":3600,"scope":"openid email https://www.googleapis.com/auth/drive https://www.googleapis.com/auth/calendar"}`))
		case r.URL.Path == "/userinfo":
			if r.Header.Get("Authorization") != "Bearer at-new" {
				t.Errorf("userinfo auth = %q", r.Header.Get("Authorization"))
			}
			_, _ = w.Write([]byte(`{"sub":"s1","email":"a@example.com","name":"Akun A"}`))
		case r.URL.Path == "/drive/v3/files":
			seenAuth = append(seenAuth, r.Header.Get("Authorization"))
			if !strings.Contains(r.URL.Query().Get("q"), "name contains 'Laporan'") {
				t.Errorf("drive q = %q", r.URL.Query().Get("q"))
			}
			_, _ = w.Write([]byte(`{"files":[{"id":"f1","name":"Laporan","mimeType":"text/plain"}]}`))
		case strings.HasPrefix(r.URL.Path, "/cal/calendars/primary/events"):
			if r.Method == http.MethodPost {
				var body map[string]any
				_ = json.NewDecoder(r.Body).Decode(&body)
				start, _ := body["start"].(map[string]any)
				if !strings.Contains(start["dateTime"].(string), "+08:00") {
					t.Errorf("start = %v", body["start"])
				}
			}
			_, _ = w.Write([]byte(`{"id":"ev1","summary":"Rapat","htmlLink":"https://calendar.example/ev1"}`))
		case r.URL.Path == "/maps/geocode/json":
			if r.URL.Query().Get("key") != "mapskey" || r.URL.Query().Get("address") != "Makassar" {
				t.Errorf("maps query = %v", r.URL.Query())
			}
			_, _ = w.Write([]byte(`{"status":"OK","results":[{"formatted_address":"Makassar","geometry":{"location":{"lat":-5.1,"lng":119.4}},"place_id":"p1"}]}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer fake.Close()

	origToken, origInfo, origDrive, origUpload := googleTokenURL, googleUserInfoURL, googleDriveAPI, googleDriveUpload
	origCal, origMaps := googleCalendarAPI, googleMapsAPI
	googleTokenURL = fake.URL + "/token"
	googleUserInfoURL = fake.URL + "/userinfo"
	googleDriveAPI = fake.URL + "/drive/v3"
	googleDriveUpload = fake.URL + "/drive/upload"
	googleCalendarAPI = fake.URL + "/cal"
	googleMapsAPI = fake.URL + "/maps"
	defer func() {
		googleTokenURL, googleUserInfoURL, googleDriveAPI, googleDriveUpload = origToken, origInfo, origDrive, origUpload
		googleCalendarAPI, googleMapsAPI = origCal, origMaps
	}()

	s, _ := newAssistantTestServer(t)
	ctx := context.Background()
	set := s.assistant.store.settings()
	set.GoogleClientID, set.GoogleClientSecret, set.MapsAPIKey = "cid", "secret", "mapskey"
	if _, err := s.assistant.store.saveSettings(set); err != nil {
		t.Fatal(err)
	}

	// Full OAuth callback flow: state -> code exchange -> userinfo -> account.
	state := s.assistant.putState("admin", "https://dash.example/api/assistant/google/callback")
	req := httptest.NewRequest(http.MethodGet, "/api/assistant/google/callback?state="+state+"&code=thecode", nil)
	rec := httptest.NewRecorder()
	s.handleAssistantGoogleCallback(rec, req)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), "a@example.com") {
		t.Fatalf("callback status=%d body=%s", rec.Code, rec.Body.String())
	}
	if _, ok := s.assistant.store.account("a@example.com"); !ok {
		t.Fatal("account not stored after callback")
	}
	// Replaying the same state must fail.
	rec2 := httptest.NewRecorder()
	s.handleAssistantGoogleCallback(rec2, req)
	if rec2.Code == 200 {
		t.Fatal("replayed OAuth state accepted")
	}
	// Expire the access token so the Drive call must refresh it.
	acc, _ := s.assistant.store.account("a@example.com")
	_ = s.assistant.store.updateAccount(acc.ID, func(a *GoogleAccount) { a.AccessToken = "old"; a.Expiry = 0 })

	res, err := s.runAssistantTool(ctx, "drive_list", map[string]any{"query": "Laporan"})
	if err != nil || !strings.Contains(res, `"f1"`) || len(seenAuth) == 0 || seenAuth[0] != "Bearer at-new" {
		t.Fatalf("drive_list = %s %v auth=%v", res, err, seenAuth)
	}

	res, err = s.runAssistantTool(ctx, "calendar_create", map[string]any{
		"summary": "Rapat", "start": "2026-12-17T09:00", "end": "2026-12-17T10:00", "timeZone": "Asia/Makassar",
	})
	if err != nil || !strings.Contains(res, `"ev1"`) {
		t.Fatalf("calendar_create = %s %v", res, err)
	}

	res, err = s.runAssistantTool(ctx, "maps_geocode", map[string]any{"address": "Makassar"})
	if err != nil || !strings.Contains(res, "Makassar") || !strings.Contains(res, "p1") {
		t.Fatalf("maps_geocode = %s %v", res, err)
	}

	if got := s.assistantRedirectURI(nil, AssistantSettings{PublicURL: "https://dash.example/"}); got != "https://dash.example/api/assistant/google/callback" {
		t.Fatalf("redirect URI = %q", got)
	}
	r := httptest.NewRequest(http.MethodGet, "http://panel:8080/x", nil)
	r.Host = "dash.example:8443"
	r.Header.Set("X-Forwarded-Proto", "https")
	if got := s.assistantRedirectURI(r, AssistantSettings{}); got != "https://dash.example:8443/api/assistant/google/callback" {
		t.Fatalf("derived redirect URI = %q", got)
	}
}

func TestAssistantRunTurnToolLoop(t *testing.T) {
	calls := 0
	var sawTools bool
	router := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/chat/completions" {
			http.NotFound(w, r)
			return
		}
		if r.Header.Get("Authorization") != "Bearer routerkey" {
			t.Errorf("router auth = %q", r.Header.Get("Authorization"))
		}
		var body struct {
			Model    string           `json:"model"`
			Messages []map[string]any `json:"messages"`
			Tools    []any            `json:"tools"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		calls++
		w.Header().Set("Content-Type", "application/json")
		if calls == 1 {
			if len(body.Tools) == 0 || body.Model != "deepseek/deepseek-flash" {
				t.Errorf("first call: model=%s tools=%d", body.Model, len(body.Tools))
			}
			sawTools = true
			_, _ = w.Write([]byte(`{"choices":[{"message":{"role":"assistant","content":"","tool_calls":[{"id":"c1","type":"function","function":{"name":"notify_upsert_category","arguments":"{\"name\":\"Uji AI\",\"enabled\":true}"}}]}}]}`))
			return
		}
		if len(body.Messages) < 3 {
			t.Errorf("second call messages = %d", len(body.Messages))
		}
		found := false
		for _, m := range body.Messages {
			if m["role"] == "tool" && m["tool_call_id"] == "c1" {
				content, _ := m["content"].(string)
				if strings.Contains(content, `"key"`) {
					found = true
				}
			}
		}
		if !found {
			t.Errorf("tool result not sent back to model: %v", body.Messages)
		}
		_, _ = w.Write([]byte(`{"choices":[{"message":{"role":"assistant","content":"Kategori Uji AI sudah dibuat."}}]}`))
	}))
	defer router.Close()
	t.Setenv("VD_ROUTER_URLS", router.URL)

	s, _ := newAssistantTestServer(t)
	s.agent = &http.Client{Transport: rtFunc(func(r *http.Request) (*http.Response, error) {
		return &http.Response{
			StatusCode: 200,
			Header:     http.Header{},
			Body:       io.NopCloser(strings.NewReader(`{"data":{"key":"routerkey","model":"deepseek/deepseek-flash"}}`)),
		}, nil
	})}
	chat := s.assistant.store.createChat("web")
	msg, err := s.assistant.runTurn(context.Background(), chat.ID, "Buat kategori Uji AI", "web", "admin")
	if err != nil {
		t.Fatal(err)
	}
	if !sawTools || calls != 2 {
		t.Fatalf("sawTools=%v calls=%d", sawTools, calls)
	}
	if msg.Text != "Kategori Uji AI sudah dibuat." || len(msg.Tools) != 1 || !msg.Tools[0].OK {
		t.Fatalf("message = %+v", msg)
	}
	if _, ok := s.notify.store.category("uji_ai"); !ok {
		t.Fatalf("category not created; categories=%v", s.notify.store.categories())
	}
	if c, _ := s.assistant.store.chat(chat.ID); len(c.Messages) != 2 || c.Messages[0].Role != "user" || c.Messages[1].Role != "assistant" {
		t.Fatalf("stored chat messages = %+v", c.Messages)
	}
}
