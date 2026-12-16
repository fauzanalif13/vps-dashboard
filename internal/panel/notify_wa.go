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
	"os"
	"strings"
	"time"
)

// ============================================================================
// Klien gateway WhatsApp wa-go (API bergaya WAHA). Panel memegang API key dan
// tidak pernah mengirimkannya ke browser. Semua operasi WhatsApp lewat klien
// ini: status sesi, QR/login, kode pairing, kirim pesan, daftar grup.
// ============================================================================

type waGoClient struct {
	base    string
	key     string
	session string
	hc      *http.Client
}

type waSessionInfo struct {
	Name   string `json:"name"`
	Status string `json:"status"` // STOPPED | STARTING | SCAN_QR_CODE | WORKING | FAILED
	Error  string `json:"error"`
	Me     *struct {
		ID       string `json:"id"`
		PushName string `json:"pushName"`
		LID      string `json:"lid"`
	} `json:"me"`
	Config waSessionConfig `json:"config"`
}

type waSessionConfig struct {
	Webhooks []waWebhook       `json:"webhooks,omitempty"`
	Metadata map[string]string `json:"metadata,omitempty"`
	Debug    bool              `json:"debug,omitempty"`
	Proxy    json.RawMessage   `json:"proxy,omitempty"`
	Ignore   json.RawMessage   `json:"ignore,omitempty"`
}

type waWebhook struct {
	URL           string          `json:"url"`
	Events        []string        `json:"events"`
	HMAC          *waHMAC         `json:"hmac,omitempty"`
	Retries       json.RawMessage `json:"retries,omitempty"`
	CustomHeaders json.RawMessage `json:"customHeaders,omitempty"`
}

type waHMAC struct {
	Key string `json:"key"`
}

type waStatusView struct {
	Configured bool   `json:"configured"`
	Reachable  bool   `json:"reachable"`
	State      string `json:"state"` // connected | qr | starting | stopped | failed | unreachable | disabled
	RawStatus  string `json:"rawStatus,omitempty"`
	Phone      string `json:"phone,omitempty"`
	PushName   string `json:"pushName,omitempty"`
	Error      string `json:"error,omitempty"`
	QR         string `json:"qr,omitempty"`
}

func newWAClient() *waGoClient {
	base := strings.TrimRight(strings.TrimSpace(os.Getenv("VD_WA_URL")), "/")
	return &waGoClient{
		base:    base,
		key:     strings.TrimSpace(os.Getenv("VD_WA_KEY")),
		session: envOr("VD_WA_SESSION", "default"),
		hc:      &http.Client{Timeout: 20 * time.Second},
	}
}

func envOr(k, def string) string {
	if v := strings.TrimSpace(os.Getenv(k)); v != "" {
		return v
	}
	return def
}

func (w *waGoClient) configured() bool { return w.base != "" && w.key != "" }

func (w *waGoClient) hookURL() string {
	if v := strings.TrimSpace(os.Getenv("VD_WA_HOOK_URL")); v != "" {
		return v
	}
	return "http://panel:8080/api/wa/inbound"
}

func (w *waGoClient) hookSecret() string {
	if v := strings.TrimSpace(os.Getenv("VD_WA_WEBHOOK_SECRET")); v != "" {
		return v
	}
	return w.key
}

func (w *waGoClient) do(ctx context.Context, method, path string, body any, out any, timeout time.Duration) error {
	if !w.configured() {
		return errors.New("gateway WhatsApp belum dikonfigurasi (VD_WA_URL / VD_WA_KEY)")
	}
	var rd io.Reader = http.NoBody
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return err
		}
		rd = bytes.NewReader(b)
	}
	c := w.hc
	if timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, timeout)
		defer cancel()
	}
	req, err := http.NewRequestWithContext(ctx, method, w.base+path, rd)
	if err != nil {
		return err
	}
	req.Header.Set("X-Api-Key", w.key)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.Do(req)
	if err != nil {
		return fmt.Errorf("gateway WhatsApp tidak bisa dihubungi: %v", err)
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if err != nil {
		return err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		var e struct {
			Message string `json:"message"`
			Error   string `json:"error"`
		}
		_ = json.Unmarshal(b, &e)
		msg := e.Message
		if msg == "" {
			msg = e.Error
		}
		if msg == "" {
			msg = fmt.Sprintf("gateway WhatsApp HTTP %d", resp.StatusCode)
		}
		return &waHTTPError{Status: resp.StatusCode, Msg: msg}
	}
	if out != nil {
		if err := json.Unmarshal(b, out); err != nil {
			return fmt.Errorf("jawaban gateway tidak valid: %v", err)
		}
	}
	return nil
}

type waHTTPError struct {
	Status int
	Msg    string
}

func (e *waHTTPError) Error() string { return e.Msg }

func isNotFound(err error) bool {
	var he *waHTTPError
	return errors.As(err, &he) && he.Status == http.StatusNotFound
}

func (w *waGoClient) sessionInfo(ctx context.Context) (*waSessionInfo, error) {
	var info waSessionInfo
	if err := w.do(ctx, http.MethodGet, "/api/sessions/"+w.session, nil, &info, 8*time.Second); err != nil {
		return nil, err
	}
	return &info, nil
}

func (w *waGoClient) statusView(ctx context.Context, includeQR bool) waStatusView {
	v := waStatusView{}
	if !w.configured() {
		v.State = "disabled"
		v.Error = "Gateway WA belum dikonfigurasi (VD_WA_URL/VD_WA_KEY)."
		return v
	}
	v.Configured = true
	info, err := w.sessionInfo(ctx)
	if err != nil {
		if isNotFound(err) {
			v.Reachable = true
			v.State = "stopped"
			v.RawStatus = "NOT_CREATED"
			return v
		}
		v.State = "unreachable"
		v.Error = err.Error()
		return v
	}
	v.Reachable = true
	v.RawStatus = info.Status
	v.Error = info.Error
	if info.Me != nil {
		phone := info.Me.ID
		if i := strings.IndexByte(phone, '@'); i > 0 {
			phone = phone[:i]
		}
		v.Phone = phone
		v.PushName = info.Me.PushName
	}
	switch info.Status {
	case "WORKING":
		v.State = "connected"
	case "SCAN_QR_CODE":
		v.State = "qr"
		if includeQR {
			if q, err := w.qr(ctx); err == nil {
				v.QR = q
			}
		}
	case "STARTING":
		v.State = "starting"
	case "FAILED":
		v.State = "failed"
	default:
		v.State = "stopped"
	}
	return v
}

func (w *waGoClient) qr(ctx context.Context) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, w.base+"/api/"+w.session+"/auth/qr", nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("X-Api-Key", w.key)
	req.Header.Set("Accept", "application/json")
	resp, err := w.hc.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if resp.StatusCode != 200 {
		return "", fmt.Errorf("QR belum tersedia (HTTP %d)", resp.StatusCode)
	}
	var q struct {
		Mime string `json:"mimetype"`
		Data string `json:"data"`
	}
	if err := json.Unmarshal(b, &q); err != nil || q.Data == "" {
		return "", errors.New("QR tidak valid")
	}
	if q.Mime == "" {
		q.Mime = "image/png"
	}
	return "data:" + q.Mime + ";base64," + q.Data, nil
}

func (w *waGoClient) start(ctx context.Context) error {
	return w.do(ctx, http.MethodPost, "/api/sessions/"+w.session+"/start", map[string]any{}, nil, 20*time.Second)
}

func (w *waGoClient) restart(ctx context.Context) error {
	return w.do(ctx, http.MethodPost, "/api/sessions/"+w.session+"/restart", map[string]any{}, nil, 25*time.Second)
}

func (w *waGoClient) logout(ctx context.Context) error {
	return w.do(ctx, http.MethodPost, "/api/sessions/"+w.session+"/logout", map[string]any{}, nil, 20*time.Second)
}

func (w *waGoClient) pair(ctx context.Context, phone string) (string, error) {
	d := normalizePhoneDigits(phone)
	if d == "" {
		return "", errors.New("nomor WhatsApp tidak valid")
	}
	var out struct {
		Code string `json:"code"`
	}
	if err := w.do(ctx, http.MethodPost, "/api/"+w.session+"/auth/request-code", map[string]string{"phoneNumber": d}, &out, 30*time.Second); err != nil {
		return "", err
	}
	return out.Code, nil
}

// ensureSession makes sure the configured session exists, has our webhook,
// and is running. Called on startup and from the Connect button.
func (w *waGoClient) ensureSession(ctx context.Context) error {
	if !w.configured() {
		return errors.New("gateway WhatsApp belum dikonfigurasi (VD_WA_URL / VD_WA_KEY)")
	}
	hookURL := w.hookURL()
	secret := w.hookSecret()
	want := waWebhook{URL: hookURL, Events: []string{"message"}, HMAC: &waHMAC{Key: secret}}

	info, err := w.sessionInfo(ctx)
	if err != nil && !isNotFound(err) {
		return err
	}
	if info == nil {
		body := map[string]any{
			"name": w.session, "start": true,
			"config": waSessionConfig{Webhooks: []waWebhook{want}},
		}
		if err := w.do(ctx, http.MethodPost, "/api/sessions", body, nil, 25*time.Second); err != nil {
			return err
		}
		return nil
	}
	// Keep existing config, add/replace our webhook.
	cfg := info.Config
	has, curOK := false, false
	for i, h := range cfg.Webhooks {
		if h.URL == hookURL {
			has = true
			curOK = h.HMAC != nil && h.HMAC.Key == secret && len(h.Events) == 1 && h.Events[0] == "message"
			cfg.Webhooks[i] = want
			break
		}
	}
	if !has {
		cfg.Webhooks = append(cfg.Webhooks, want)
	}
	if !curOK {
		body := map[string]any{"config": cfg}
		if err := w.do(ctx, http.MethodPut, "/api/sessions/"+w.session, body, nil, 30*time.Second); err != nil {
			return err
		}
	}
	if info.Status == "STOPPED" || info.Status == "FAILED" {
		if err := w.start(ctx); err != nil {
			return err
		}
	}
	return nil
}

// resolveLID turns a WhatsApp LID (privacy sender id, "@lid") into the real
// phone number using the gateway's LID map. Empty when no mapping exists.
func (w *waGoClient) resolveLID(ctx context.Context, lidDigits string) string {
	if !w.configured() || lidDigits == "" {
		return ""
	}
	var out struct {
		PN *string `json:"pn"`
	}
	path := "/api/" + url.PathEscape(w.session) + "/lids/" + url.PathEscape(lidDigits)
	if err := w.do(ctx, http.MethodGet, path, nil, &out, 6*time.Second); err != nil || out.PN == nil {
		return ""
	}
	return normalizePhoneDigits(*out.PN)
}

// setPresence shows "typing…" (or clears it) in the recipient's chat. Best
// effort: errors are ignored by callers.
func (w *waGoClient) setPresence(ctx context.Context, chatID, presence string) error {
	if !w.configured() || chatID == "" {
		return errors.New("gateway WhatsApp belum dikonfigurasi")
	}
	body := map[string]string{"chatId": chatID, "presence": presence}
	return w.do(ctx, http.MethodPost, "/api/"+url.PathEscape(w.session)+"/presence", body, nil, 4*time.Second)
}

func (w *waGoClient) sendText(ctx context.Context, chatID, text string) error {
	body := map[string]any{
		"session": w.session, "chatId": chatID, "text": text, "linkPreview": false,
	}
	return w.do(ctx, http.MethodPost, "/api/sendText", body, nil, 60*time.Second)
}

type waGroup struct {
	ID      string `json:"id"`
	Subject string `json:"subject"`
}

func (w *waGoClient) groups(ctx context.Context) ([]waGroup, error) {
	var out []waGroup
	if err := w.do(ctx, http.MethodGet, "/api/"+w.session+"/groups?limit=200", nil, &out, 20*time.Second); err != nil {
		return nil, err
	}
	return out, nil
}
