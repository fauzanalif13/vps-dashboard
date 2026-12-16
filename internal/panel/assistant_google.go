package panel

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// ============================================================================
// Google OAuth token management + API calls (Drive, Calendar, Maps).
// Semua panggilan keluar dari container panel; token tidak pernah ke browser.
// ============================================================================

func (s *Server) assistantPickAccount(ref string) (GoogleAccount, error) {
	ref = strings.ToLower(strings.TrimSpace(ref))
	accs := s.assistant.store.accounts()
	if len(accs) == 0 {
		return GoogleAccount{}, errors.New("belum ada akun Google yang tertaut; buka menu AI Assistant › Akun Google untuk menautkan akun")
	}
	if ref == "" {
		return accs[0], nil
	}
	for _, a := range accs {
		if strings.ToLower(a.ID) == ref || strings.ToLower(a.Email) == ref || strings.ToLower(a.Sub) == ref {
			return a, nil
		}
	}
	return GoogleAccount{}, fmt.Errorf("akun Google %q tidak ditemukan", ref)
}

func (s *Server) assistantAccessToken(ctx context.Context, ref string) (string, GoogleAccount, error) {
	acc, err := s.assistantPickAccount(ref)
	if err != nil {
		return "", GoogleAccount{}, err
	}
	now := time.Now().Unix()
	if acc.AccessToken != "" && acc.Expiry > now+60 {
		return acc.AccessToken, acc, nil
	}
	if strings.TrimSpace(acc.RefreshToken) == "" {
		return "", acc, errors.New("token akun Google kedaluwarsa dan tidak ada refresh token; tautkan ulang akun")
	}
	set := s.assistant.store.settings()
	if set.GoogleClientID == "" || set.GoogleClientSecret == "" {
		return "", acc, errors.New("Google Client ID / Client Secret belum diisi di Pengaturan AI Assistant")
	}
	tok, err := refreshGoogleToken(ctx, set.GoogleClientID, set.GoogleClientSecret, acc.RefreshToken)
	if err != nil {
		return "", acc, fmt.Errorf("gagal memperbarui token Google: %w", err)
	}
	expiry := now + tok.ExpiresIn
	if tok.ExpiresIn <= 0 {
		expiry = now + 3000
	}
	refresh := acc.RefreshToken
	if tok.RefreshToken != "" {
		refresh = tok.RefreshToken
	}
	_ = s.assistant.store.updateAccount(acc.ID, func(a *GoogleAccount) {
		a.AccessToken = tok.AccessToken
		a.Expiry = expiry
		a.RefreshToken = refresh
		a.Error = ""
	})
	acc.AccessToken, acc.Expiry, acc.RefreshToken = tok.AccessToken, expiry, refresh
	return tok.AccessToken, acc, nil
}

func googleErrorMessage(status int, body []byte) error {
	var e struct {
		Error struct {
			Message string `json:"message"`
			Status  string `json:"status"`
		} `json:"error"`
	}
	if json.Unmarshal(body, &e) == nil && e.Error.Message != "" {
		return fmt.Errorf("Google API HTTP %d: %s", status, clipRunes(e.Error.Message, 280))
	}
	var m struct {
		ErrorMessage string `json:"error_message"`
		Status       string `json:"status"`
	}
	if json.Unmarshal(body, &m) == nil && (m.ErrorMessage != "" || m.Status != "") {
		msg := strings.TrimSpace(m.Status + " " + m.ErrorMessage)
		return fmt.Errorf("Google API: %s", clipRunes(msg, 280))
	}
	return fmt.Errorf("Google API HTTP %d: %s", status, clipRunes(strings.TrimSpace(string(body)), 240))
}

// googleAPIRequest calls a Google API with the linked account's token. A 401
// triggers one forced token refresh before giving up.
func (s *Server) googleAPIRequest(ctx context.Context, ref, method, rawURL string, body []byte, contentType string) ([]byte, error) {
	var lastErr error
	for attempt := 0; attempt < 2; attempt++ {
		token, acc, err := s.assistantAccessToken(ctx, ref)
		if err != nil {
			return nil, err
		}
		var rd io.Reader = http.NoBody
		if body != nil {
			rd = bytes.NewReader(body)
		}
		req, err := http.NewRequestWithContext(ctx, method, rawURL, rd)
		if err != nil {
			return nil, err
		}
		req.Header.Set("Authorization", "Bearer "+token)
		if contentType != "" {
			req.Header.Set("Content-Type", contentType)
		}
		resp, err := assistantAIHTTP.Do(req)
		if err != nil {
			return nil, fmt.Errorf("tidak bisa menghubungi Google: %v", err)
		}
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
		resp.Body.Close()
		if resp.StatusCode == http.StatusUnauthorized && attempt == 0 {
			_ = s.assistant.store.updateAccount(acc.ID, func(a *GoogleAccount) {
				a.AccessToken = ""
				a.Expiry = 0
			})
			lastErr = googleErrorMessage(resp.StatusCode, b)
			continue
		}
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			return nil, googleErrorMessage(resp.StatusCode, b)
		}
		return b, nil
	}
	if lastErr == nil {
		lastErr = errors.New("Google API menolak permintaan")
	}
	return nil, lastErr
}

func googleJSON(ctx context.Context, s *Server, ref, method, rawURL string, in any, out any) error {
	var body []byte
	var ctype string
	if in != nil {
		b, err := json.Marshal(in)
		if err != nil {
			return err
		}
		body = b
		ctype = "application/json; charset=utf-8"
	}
	raw, err := s.googleAPIRequest(ctx, ref, method, rawURL, body, ctype)
	if err != nil {
		return err
	}
	if out != nil {
		if err := json.Unmarshal(raw, out); err != nil {
			return errors.New("jawaban Google API tidak valid")
		}
	}
	return nil
}

// ---------- Drive ----------

type driveFile struct {
	ID           string   `json:"id"`
	Name         string   `json:"name"`
	MimeType     string   `json:"mimeType"`
	Size         string   `json:"size"`
	ModifiedTime string   `json:"modifiedTime"`
	WebViewLink  string   `json:"webViewLink"`
	Parents      []string `json:"parents"`
	Trashed      bool     `json:"trashed"`
}

func escapeDriveQuery(s string) string {
	return strings.NewReplacer(`\`, `\\`, `'`, `\'`).Replace(s)
}

func looksDriveQuery(q string) bool {
	l := strings.ToLower(q)
	return strings.Contains(q, "=") || strings.Contains(l, " contains ") ||
		strings.Contains(l, " in parents") || strings.Contains(l, "trashed") ||
		strings.Contains(l, "mimetype") || strings.Contains(l, " and ") ||
		strings.Contains(l, " or ") || strings.Contains(l, "fulltext")
}

func assistantDriveList(ctx context.Context, s *Server, args map[string]any) (any, error) {
	account := argStr(args, "account")
	query := argStr(args, "query")
	folder := argStr(args, "folderId")
	pageSize := argInt(args, "pageSize", 20)
	if pageSize < 1 {
		pageSize = 20
	}
	if pageSize > 50 {
		pageSize = 50
	}
	parts := []string{"trashed = false"}
	if folder != "" {
		parts = append(parts, fmt.Sprintf("'%s' in parents", escapeDriveQuery(folder)))
	}
	if query != "" {
		if looksDriveQuery(query) {
			parts = append(parts, "("+query+")")
		} else {
			parts = append(parts, fmt.Sprintf("name contains '%s'", escapeDriveQuery(query)))
		}
	}
	params := url.Values{}
	params.Set("q", strings.Join(parts, " and "))
	params.Set("pageSize", strconv.Itoa(pageSize))
	params.Set("fields", "files(id,name,mimeType,size,modifiedTime,webViewLink,parents),nextPageToken")
	params.Set("orderBy", "modifiedTime desc")
	if pt := argStr(args, "pageToken"); pt != "" {
		params.Set("pageToken", pt)
	}
	var out struct {
		Files         []driveFile `json:"files"`
		NextPageToken string      `json:"nextPageToken"`
	}
	if err := googleJSON(ctx, s, account, http.MethodGet, googleDriveAPI+"/files?"+params.Encode(), nil, &out); err != nil {
		return nil, err
	}
	if out.Files == nil {
		out.Files = []driveFile{}
	}
	return map[string]any{"files": out.Files, "nextPageToken": out.NextPageToken}, nil
}

func driveExportMime(mime string) string {
	switch mime {
	case "application/vnd.google-apps.document":
		return "text/plain"
	case "application/vnd.google-apps.spreadsheet":
		return "text/csv"
	case "application/vnd.google-apps.presentation":
		return "text/plain"
	}
	return ""
}

func isProbablyBinary(b []byte) bool {
	n := len(b)
	if n > 2048 {
		n = 2048
	}
	if bytes.IndexByte(b[:n], 0) >= 0 {
		return true
	}
	return !utf8.Valid(b)
}

func assistantDriveRead(ctx context.Context, s *Server, args map[string]any) (any, error) {
	account := argStr(args, "account")
	id := argStr(args, "fileId")
	if id == "" {
		id = argStr(args, "id")
	}
	if id == "" {
		return nil, errors.New("fileId wajib diisi")
	}
	esc := url.PathEscape(id)
	var meta driveFile
	metaURL := googleDriveAPI + "/files/" + esc + "?fields=" + url.QueryEscape("id,name,mimeType,size,modifiedTime,webViewLink,parents")
	if err := googleJSON(ctx, s, account, http.MethodGet, metaURL, nil, &meta); err != nil {
		return nil, err
	}
	var raw []byte
	var err error
	if strings.HasPrefix(meta.MimeType, "application/vnd.google-apps.") {
		exp := driveExportMime(meta.MimeType)
		if meta.MimeType == "application/vnd.google-apps.folder" {
			return nil, errors.New("berkas adalah folder; gunakan drive_list dengan folderId")
		}
		if exp == "" {
			return nil, fmt.Errorf("tipe Google %s tidak bisa dibaca sebagai teks", meta.MimeType)
		}
		raw, err = s.googleAPIRequest(ctx, account, http.MethodGet, googleDriveAPI+"/files/"+esc+"/export?mimeType="+url.QueryEscape(exp), nil, "")
	} else {
		raw, err = s.googleAPIRequest(ctx, account, http.MethodGet, googleDriveAPI+"/files/"+esc+"?alt=media", nil, "")
	}
	if err != nil {
		return nil, err
	}
	res := map[string]any{"id": meta.ID, "name": meta.Name, "mimeType": meta.MimeType, "size": meta.Size, "webViewLink": meta.WebViewLink}
	if isProbablyBinary(raw) {
		res["binary"] = true
		res["note"] = "berkas biner; isinya tidak ditampilkan sebagai teks"
		return res, nil
	}
	content := string(raw)
	const maxRead = 20000
	if len([]rune(content)) > maxRead {
		content = string([]rune(content)[:maxRead])
		res["truncated"] = true
	}
	res["content"] = content
	return res, nil
}

func assistantDriveCreate(ctx context.Context, s *Server, args map[string]any) (any, error) {
	account := argStr(args, "account")
	name := argStr(args, "name")
	if name == "" {
		return nil, errors.New("name wajib diisi")
	}
	mime := argStr(args, "mimeType")
	folder := argStr(args, "folderId")
	content, hasContent := argRawStrOpt(args, "content")
	meta := map[string]any{"name": name}
	if hasContent && mime == "" {
		mime = "text/plain"
	}
	if mime != "" {
		meta["mimeType"] = mime
	}
	if folder != "" {
		meta["parents"] = []string{folder}
	}
	fields := url.QueryEscape("id,name,mimeType,webViewLink,parents")
	var out driveFile
	if !hasContent {
		if err := googleJSON(ctx, s, account, http.MethodPost, googleDriveAPI+"/files?fields="+fields, meta, &out); err != nil {
			return nil, err
		}
		return out, nil
	}
	mb, _ := json.Marshal(meta)
	boundary := "vpsdash" + randomID(12)
	var buf bytes.Buffer
	fmt.Fprintf(&buf, "--%s\r\nContent-Type: application/json; charset=UTF-8\r\n\r\n", boundary)
	buf.Write(mb)
	fmt.Fprintf(&buf, "\r\n--%s\r\nContent-Type: %s\r\n\r\n", boundary, mime)
	buf.WriteString(content)
	fmt.Fprintf(&buf, "\r\n--%s--\r\n", boundary)
	raw, err := s.googleAPIRequest(ctx, account, http.MethodPost, googleDriveUpload+"/files?uploadType=multipart&fields="+fields, buf.Bytes(), "multipart/related; boundary="+boundary)
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, errors.New("jawaban Drive tidak valid")
	}
	return out, nil
}

func assistantDriveUpdate(ctx context.Context, s *Server, args map[string]any) (any, error) {
	account := argStr(args, "account")
	id := argStr(args, "fileId")
	if id == "" {
		return nil, errors.New("fileId wajib diisi")
	}
	name, hasName := argStrOpt(args, "name")
	content, hasContent := argRawStrOpt(args, "content")
	if !hasName && !hasContent {
		return nil, errors.New("isi minimal salah satu: name atau content")
	}
	esc := url.PathEscape(id)
	fields := url.QueryEscape("id,name,mimeType,webViewLink,parents,modifiedTime")
	var out driveFile
	if hasName {
		if err := googleJSON(ctx, s, account, http.MethodPatch, googleDriveAPI+"/files/"+esc+"?fields="+fields, map[string]any{"name": name}, &out); err != nil {
			return nil, err
		}
	}
	if hasContent {
		mime := argStr(args, "mimeType")
		if mime == "" {
			mime = "text/plain"
		}
		raw, err := s.googleAPIRequest(ctx, account, http.MethodPatch, googleDriveUpload+"/files/"+esc+"?uploadType=media&fields="+fields, []byte(content), mime)
		if err != nil {
			return nil, err
		}
		out = driveFile{}
		if err := json.Unmarshal(raw, &out); err != nil {
			return nil, errors.New("jawaban Drive tidak valid")
		}
	}
	return out, nil
}

func assistantDriveTrash(ctx context.Context, s *Server, args map[string]any) (any, error) {
	account := argStr(args, "account")
	id := argStr(args, "fileId")
	if id == "" {
		return nil, errors.New("fileId wajib diisi")
	}
	esc := url.PathEscape(id)
	permanent, _ := argBoolOpt(args, "permanent")
	if permanent {
		if _, err := s.googleAPIRequest(ctx, account, http.MethodDelete, googleDriveAPI+"/files/"+esc, nil, ""); err != nil {
			return nil, err
		}
		return map[string]any{"ok": true, "id": id, "deleted": "permanent"}, nil
	}
	var out driveFile
	if err := googleJSON(ctx, s, account, http.MethodPatch, googleDriveAPI+"/files/"+esc+"?fields="+url.QueryEscape("id,name,trashed,webViewLink"), map[string]any{"trashed": true}, &out); err != nil {
		return nil, err
	}
	return map[string]any{"ok": true, "id": id, "trashed": out.Trashed}, nil
}

func assistantDriveCreateFolder(ctx context.Context, s *Server, args map[string]any) (any, error) {
	account := argStr(args, "account")
	name := argStr(args, "name")
	if name == "" {
		return nil, errors.New("name wajib diisi")
	}
	meta := map[string]any{"name": name, "mimeType": "application/vnd.google-apps.folder"}
	if parent := argStr(args, "folderId"); parent != "" {
		meta["parents"] = []string{parent}
	}
	var out driveFile
	fields := url.QueryEscape("id,name,mimeType,webViewLink,parents")
	if err := googleJSON(ctx, s, account, http.MethodPost, googleDriveAPI+"/files?fields="+fields, meta, &out); err != nil {
		return nil, err
	}
	return out, nil
}

// ---------- Calendar ----------

func assistantDefaultTZ(s *Server) string {
	if s != nil && s.notify != nil {
		if tz := strings.TrimSpace(s.notify.store.settings().Timezone); tz != "" {
			if _, err := time.LoadLocation(tz); err == nil {
				return tz
			}
		}
	}
	return "Asia/Makassar"
}

var tzOffsetRe = regexp.MustCompile(`[+-]\d{2}:\d{2}$`)

func calendarTimeArg(raw, tz, defaultTZ string) (map[string]any, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, errors.New("waktu wajib diisi (RFC3339 atau YYYY-MM-DD)")
	}
	if len(raw) == 10 && raw[4] == '-' && raw[7] == '-' {
		return map[string]any{"date": raw}, nil
	}
	if tz == "" {
		tz = defaultTZ
	}
	loc := time.Local
	if tz != "" {
		if l, err := time.LoadLocation(tz); err == nil {
			loc = l
		}
	}
	hasZone := strings.HasSuffix(raw, "Z") || tzOffsetRe.MatchString(raw)
	if hasZone {
		if t, err := time.Parse(time.RFC3339, raw); err == nil {
			m := map[string]any{"dateTime": t.Format(time.RFC3339)}
			if tz != "" {
				m["timeZone"] = tz
			}
			return m, nil
		}
	}
	for _, layout := range []string{"2006-01-02T15:04:05", "2006-01-02 15:04:05", "2006-01-02T15:04", "2006-01-02 15:04"} {
		if t, err := time.ParseInLocation(layout, raw, loc); err == nil {
			m := map[string]any{"dateTime": t.Format(time.RFC3339)}
			if tz != "" {
				m["timeZone"] = tz
			}
			return m, nil
		}
	}
	return nil, fmt.Errorf("format waktu %q tidak dikenal (gunakan RFC3339, YYYY-MM-DDTHH:MM, atau YYYY-MM-DD)", raw)
}

func calendarAttendees(emails []string) []map[string]any {
	out := make([]map[string]any, 0, len(emails))
	for _, e := range emails {
		e = strings.TrimSpace(e)
		if e != "" {
			out = append(out, map[string]any{"email": e})
		}
	}
	return out
}

func assistantCalendarListCalendars(ctx context.Context, s *Server, args map[string]any) (any, error) {
	account := argStr(args, "account")
	u := googleCalendarAPI + "/users/me/calendarList?fields=" + url.QueryEscape("items(id,summary,description,primary,timeZone,accessRole)")
	var out map[string]any
	if err := googleJSON(ctx, s, account, http.MethodGet, u, nil, &out); err != nil {
		return nil, err
	}
	return out, nil
}

func assistantCalendarList(ctx context.Context, s *Server, args map[string]any) (any, error) {
	account := argStr(args, "account")
	cal := argStr(args, "calendarId")
	if cal == "" {
		cal = "primary"
	}
	tz := assistantDefaultTZ(s)
	now := time.Now()
	timeMin := argStr(args, "timeMin")
	if timeMin == "" {
		timeMin = now.Format(time.RFC3339)
	}
	timeMax := argStr(args, "timeMax")
	if timeMax == "" {
		timeMax = now.AddDate(0, 0, 30).Format(time.RFC3339)
	}
	maxResults := argInt(args, "maxResults", 20)
	if maxResults < 1 {
		maxResults = 20
	}
	if maxResults > 100 {
		maxResults = 100
	}
	params := url.Values{}
	params.Set("timeMin", timeMin)
	params.Set("timeMax", timeMax)
	params.Set("maxResults", strconv.Itoa(maxResults))
	params.Set("singleEvents", "true")
	params.Set("orderBy", "startTime")
	params.Set("timeZone", tz)
	params.Set("fields", "items(id,summary,description,location,start,end,attendees(email,responseStatus),htmlLink,status),nextPageToken")
	if q := argStr(args, "query"); q != "" {
		params.Set("q", q)
	}
	if pt := argStr(args, "pageToken"); pt != "" {
		params.Set("pageToken", pt)
	}
	u := googleCalendarAPI + "/calendars/" + url.PathEscape(cal) + "/events?" + params.Encode()
	var out map[string]any
	if err := googleJSON(ctx, s, account, http.MethodGet, u, nil, &out); err != nil {
		return nil, err
	}
	return out, nil
}

func assistantCalendarCreate(ctx context.Context, s *Server, args map[string]any) (any, error) {
	account := argStr(args, "account")
	cal := argStr(args, "calendarId")
	if cal == "" {
		cal = "primary"
	}
	summary := argStr(args, "summary")
	if summary == "" {
		return nil, errors.New("summary (judul acara) wajib diisi")
	}
	tz := argStr(args, "timeZone")
	defTZ := assistantDefaultTZ(s)
	start, err := calendarTimeArg(argStr(args, "start"), tz, defTZ)
	if err != nil {
		return nil, fmt.Errorf("start: %w", err)
	}
	end, err := calendarTimeArg(argStr(args, "end"), tz, defTZ)
	if err != nil {
		return nil, fmt.Errorf("end: %w", err)
	}
	body := map[string]any{"summary": summary, "start": start, "end": end}
	if v := argStr(args, "description"); v != "" {
		body["description"] = v
	}
	if v := argStr(args, "location"); v != "" {
		body["location"] = v
	}
	if att, ok := argStringsOpt(args, "attendees"); ok && len(att) > 0 {
		body["attendees"] = calendarAttendees(att)
	}
	sendUpdates := argStr(args, "sendUpdates")
	if sendUpdates == "" {
		sendUpdates = "none"
	}
	u := googleCalendarAPI + "/calendars/" + url.PathEscape(cal) + "/events?sendUpdates=" + url.QueryEscape(sendUpdates) + "&fields=" + url.QueryEscape("id,summary,description,location,start,end,attendees,htmlLink,status,created,updated")
	var out map[string]any
	if err := googleJSON(ctx, s, account, http.MethodPost, u, body, &out); err != nil {
		return nil, err
	}
	return out, nil
}

func assistantCalendarUpdate(ctx context.Context, s *Server, args map[string]any) (any, error) {
	account := argStr(args, "account")
	cal := argStr(args, "calendarId")
	if cal == "" {
		cal = "primary"
	}
	eventID := argStr(args, "eventId")
	if eventID == "" {
		return nil, errors.New("eventId wajib diisi")
	}
	tz := argStr(args, "timeZone")
	defTZ := assistantDefaultTZ(s)
	body := map[string]any{}
	if v, ok := argRawStrOpt(args, "summary"); ok {
		body["summary"] = v
	}
	if v, ok := argRawStrOpt(args, "description"); ok {
		body["description"] = v
	}
	if v, ok := argRawStrOpt(args, "location"); ok {
		body["location"] = v
	}
	if v := argStr(args, "start"); v != "" {
		st, err := calendarTimeArg(v, tz, defTZ)
		if err != nil {
			return nil, fmt.Errorf("start: %w", err)
		}
		body["start"] = st
	}
	if v := argStr(args, "end"); v != "" {
		en, err := calendarTimeArg(v, tz, defTZ)
		if err != nil {
			return nil, fmt.Errorf("end: %w", err)
		}
		body["end"] = en
	}
	if att, ok := argStringsOpt(args, "attendees"); ok {
		body["attendees"] = calendarAttendees(att)
	}
	if len(body) == 0 {
		return nil, errors.New("tidak ada field yang diubah")
	}
	sendUpdates := argStr(args, "sendUpdates")
	if sendUpdates == "" {
		sendUpdates = "none"
	}
	u := googleCalendarAPI + "/calendars/" + url.PathEscape(cal) + "/events/" + url.PathEscape(eventID) + "?sendUpdates=" + url.QueryEscape(sendUpdates) + "&fields=" + url.QueryEscape("id,summary,description,location,start,end,attendees,htmlLink,status,updated")
	var out map[string]any
	if err := googleJSON(ctx, s, account, http.MethodPatch, u, body, &out); err != nil {
		return nil, err
	}
	return out, nil
}

func assistantCalendarDelete(ctx context.Context, s *Server, args map[string]any) (any, error) {
	account := argStr(args, "account")
	cal := argStr(args, "calendarId")
	if cal == "" {
		cal = "primary"
	}
	eventID := argStr(args, "eventId")
	if eventID == "" {
		return nil, errors.New("eventId wajib diisi")
	}
	sendUpdates := argStr(args, "sendUpdates")
	if sendUpdates == "" {
		sendUpdates = "none"
	}
	u := googleCalendarAPI + "/calendars/" + url.PathEscape(cal) + "/events/" + url.PathEscape(eventID) + "?sendUpdates=" + url.QueryEscape(sendUpdates)
	if _, err := s.googleAPIRequest(ctx, account, http.MethodDelete, u, nil, ""); err != nil {
		return nil, err
	}
	return map[string]any{"ok": true, "eventId": eventID, "deleted": true}, nil
}

// ---------- Maps ----------

func assistantMapsGet(ctx context.Context, s *Server, endpoint string, params url.Values) (map[string]any, error) {
	key := strings.TrimSpace(s.assistant.store.settings().MapsAPIKey)
	if key == "" {
		return nil, errors.New("Google Maps API key belum diisi; buka menu AI Assistant › Akun Google › Google Maps")
	}
	params.Set("key", key)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, googleMapsAPI+"/"+endpoint+"?"+params.Encode(), nil)
	if err != nil {
		return nil, err
	}
	resp, err := assistantMapsHTTP.Do(req)
	if err != nil {
		return nil, fmt.Errorf("tidak bisa menghubungi Google Maps: %v", err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("Google Maps HTTP %d: %s", resp.StatusCode, clipRunes(strings.TrimSpace(string(b)), 200))
	}
	var out map[string]any
	if err := json.Unmarshal(b, &out); err != nil {
		return nil, errors.New("jawaban Google Maps tidak valid")
	}
	status, _ := out["status"].(string)
	if status != "OK" && status != "ZERO_RESULTS" {
		msg, _ := out["error_message"].(string)
		if msg == "" {
			msg = status
		}
		return nil, fmt.Errorf("Google Maps: %s", msg)
	}
	return out, nil
}

func mapsResults(m map[string]any, limit int) []any {
	raw, _ := m["results"].([]any)
	if len(raw) > limit {
		raw = raw[:limit]
	}
	return raw
}

func assistantMapsGeocode(ctx context.Context, s *Server, args map[string]any) (any, error) {
	address := argStr(args, "address")
	if address == "" {
		return nil, errors.New("address wajib diisi")
	}
	params := url.Values{}
	params.Set("address", address)
	if lang := argStr(args, "language"); lang != "" {
		params.Set("language", lang)
	} else {
		params.Set("language", "id")
	}
	out, err := assistantMapsGet(ctx, s, "geocode/json", params)
	if err != nil {
		return nil, err
	}
	results := mapsResults(out, 5)
	trimmed := make([]map[string]any, 0, len(results))
	for _, r := range results {
		rm, _ := r.(map[string]any)
		if rm == nil {
			continue
		}
		trimmed = append(trimmed, map[string]any{
			"formatted_address": rm["formatted_address"],
			"location":          rm["geometry"],
			"place_id":          rm["place_id"],
			"types":             rm["types"],
		})
	}
	status, _ := out["status"].(string)
	return map[string]any{"status": status, "results": trimmed}, nil
}

func assistantMapsSearch(ctx context.Context, s *Server, args map[string]any) (any, error) {
	query := argStr(args, "query")
	if query == "" {
		return nil, errors.New("query wajib diisi")
	}
	params := url.Values{}
	params.Set("query", query)
	if loc := argStr(args, "location"); loc != "" {
		params.Set("location", loc)
	}
	if radius := argInt(args, "radius", 0); radius > 0 {
		if radius > 50000 {
			radius = 50000
		}
		params.Set("radius", strconv.Itoa(radius))
	}
	if lang := argStr(args, "language"); lang != "" {
		params.Set("language", lang)
	} else {
		params.Set("language", "id")
	}
	out, err := assistantMapsGet(ctx, s, "place/textsearch/json", params)
	if err != nil {
		return nil, err
	}
	results := mapsResults(out, 8)
	trimmed := make([]map[string]any, 0, len(results))
	for _, r := range results {
		rm, _ := r.(map[string]any)
		if rm == nil {
			continue
		}
		trimmed = append(trimmed, map[string]any{
			"name":                rm["name"],
			"formatted_address":   rm["formatted_address"],
			"rating":              rm["rating"],
			"user_ratings_total":  rm["user_ratings_total"],
			"place_id":            rm["place_id"],
			"geometry":            rm["geometry"],
			"types":               rm["types"],
			"opening_hours":       rm["opening_hours"],
			"price_level":         rm["price_level"],
		})
	}
	status, _ := out["status"].(string)
	return map[string]any{"status": status, "results": trimmed}, nil
}

func assistantMapsDirections(ctx context.Context, s *Server, args map[string]any) (any, error) {
	origin := argStr(args, "origin")
	dest := argStr(args, "destination")
	if origin == "" || dest == "" {
		return nil, errors.New("origin dan destination wajib diisi")
	}
	mode := argStr(args, "mode")
	if mode == "" {
		mode = "driving"
	}
	params := url.Values{}
	params.Set("origin", origin)
	params.Set("destination", dest)
	params.Set("mode", mode)
	params.Set("language", "id")
	out, err := assistantMapsGet(ctx, s, "directions/json", params)
	if err != nil {
		return nil, err
	}
	routes, _ := out["routes"].([]any)
	if len(routes) > 3 {
		routes = routes[:3]
	}
	trimmed := make([]map[string]any, 0, len(routes))
	for _, r := range routes {
		rm, _ := r.(map[string]any)
		if rm == nil {
			continue
		}
		legs, _ := rm["legs"].([]any)
		tlegs := make([]map[string]any, 0, len(legs))
		for _, l := range legs {
			lm, _ := l.(map[string]any)
			if lm == nil {
				continue
			}
			steps, _ := lm["steps"].([]any)
			if len(steps) > 25 {
				steps = steps[:25]
			}
			tsteps := make([]map[string]any, 0, len(steps))
			for _, st := range steps {
				sm, _ := st.(map[string]any)
				if sm == nil {
					continue
				}
				tsteps = append(tsteps, map[string]any{
					"instruction":      sm["html_instructions"],
					"distance":         sm["distance"],
					"duration":         sm["duration"],
					"travel_mode":      sm["travel_mode"],
					"maneuver":         sm["maneuver"],
				})
			}
			tlegs = append(tlegs, map[string]any{
				"start_address": lm["start_address"],
				"end_address":   lm["end_address"],
				"distance":      lm["distance"],
				"duration":      lm["duration"],
				"steps":         tsteps,
			})
		}
		trimmed = append(trimmed, map[string]any{
			"summary": rm["summary"],
			"distance": rm["distance"],
			"duration": rm["duration"],
			"legs":     tlegs,
		})
	}
	status, _ := out["status"].(string)
	return map[string]any{"status": status, "routes": trimmed}, nil
}
