package panel

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"
)

// ============================================================================
// Layanan AI Assistant: percakapan dengan model AI router + tool calling
// (Notifikasi/WA, Google Drive/Calendar/Maps). Halaman hanya untuk admin.
// ============================================================================

var (
	googleAuthURL      = "https://accounts.google.com/o/oauth2/v2/auth"
	googleTokenURL     = "https://oauth2.googleapis.com/token"
	googleRevokeURL    = "https://oauth2.googleapis.com/revoke"
	googleUserInfoURL  = "https://www.googleapis.com/oauth2/v3/userinfo"
	googleDriveAPI     = "https://www.googleapis.com/drive/v3"
	googleDriveUpload  = "https://www.googleapis.com/upload/drive/v3"
	googleCalendarAPI  = "https://www.googleapis.com/calendar/v3"
	googleMapsAPI      = "https://maps.googleapis.com/maps/api"
	googleOAuthScopes  = []string{"openid", "email", "profile", "https://www.googleapis.com/auth/drive", "https://www.googleapis.com/auth/calendar"}
	googleOAuthHTTP    = &http.Client{Timeout: 25 * time.Second}
	assistantAIHTTP    = &http.Client{Timeout: 120 * time.Second}
	assistantMapsHTTP  = &http.Client{Timeout: 20 * time.Second}
	errToolsNotFound   = errors.New("model tidak mendukung tool calling")
	assistantDefaultAI = "deepseek/deepseek-flash"
)

type assistantOAuthState struct {
	UserID      string
	RedirectURI string
	Exp         int64
}

type assistantService struct {
	s           *Server
	store       *assistantStore
	mu          sync.Mutex
	locks       map[string]*sync.Mutex
	states      map[string]assistantOAuthState
	mcpStates   map[string]assistantMCPOAuthState
	mcpSessions map[string]*assistantMCPSession
}

func newAssistantService(s *Server, store *assistantStore) *assistantService {
	return &assistantService{
		s: s, store: store, locks: map[string]*sync.Mutex{}, states: map[string]assistantOAuthState{},
		mcpStates: map[string]assistantMCPOAuthState{}, mcpSessions: map[string]*assistantMCPSession{},
	}
}

func (a *assistantService) chatLock(chatID string) *sync.Mutex {
	a.mu.Lock()
	defer a.mu.Unlock()
	m := a.locks[chatID]
	if m == nil {
		m = &sync.Mutex{}
		a.locks[chatID] = m
	}
	return m
}

func (a *assistantService) putState(userID, redirectURI string) string {
	id := randomID(24)
	a.mu.Lock()
	defer a.mu.Unlock()
	now := time.Now().Unix()
	for k, v := range a.states {
		if v.Exp < now {
			delete(a.states, k)
		}
	}
	a.states[id] = assistantOAuthState{UserID: userID, RedirectURI: redirectURI, Exp: now + 900}
	return id
}

func (a *assistantService) takeState(id string) (assistantOAuthState, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	st, ok := a.states[id]
	if !ok {
		return assistantOAuthState{}, false
	}
	delete(a.states, id)
	if st.Exp < time.Now().Unix() {
		return assistantOAuthState{}, false
	}
	return st, true
}

// assistantRedirectURI derives the OAuth callback URL: explicit setting first,
// then VD_ASSISTANT_PUBLIC_URL, then the request's own scheme and host.
func (s *Server) assistantRedirectURI(r *http.Request, set AssistantSettings) string {
	return s.assistantPublicBase(r, set) + "/api/assistant/google/callback"
}

// assistantPublicBase is the public dashboard base URL used to build OAuth
// callback URLs (Google and MCP).
func (s *Server) assistantPublicBase(r *http.Request, set AssistantSettings) string {
	base := strings.TrimRight(strings.TrimSpace(set.PublicURL), "/")
	if base == "" {
		base = strings.TrimRight(strings.TrimSpace(os.Getenv("VD_ASSISTANT_PUBLIC_URL")), "/")
	}
	if base == "" && r != nil {
		scheme := "http"
		hostname := r.Host
		if h, _, err := net.SplitHostPort(r.Host); err == nil {
			hostname = h
		}
		// Tailscale serve HTTPS URLs are *.ts.net even when the proxy does
		// not pass X-Forwarded-Proto; Google OAuth only accepts HTTPS redirects.
		if r.TLS != nil || viaHTTPS(r) || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https") ||
			strings.HasSuffix(strings.ToLower(hostname), ".ts.net") {
			scheme = "https"
		}
		base = scheme + "://" + r.Host
	}
	return base
}

type googleTokenResponse struct {
	AccessToken      string `json:"access_token"`
	RefreshToken     string `json:"refresh_token"`
	ExpiresIn        int64  `json:"expires_in"`
	Scope            string `json:"scope"`
	TokenType        string `json:"token_type"`
	Error            string `json:"error"`
	ErrorDescription string `json:"error_description"`
}

func googleTokenRequest(ctx context.Context, form url.Values) (*googleTokenResponse, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, googleTokenURL, strings.NewReader(form.Encode()))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := googleOAuthHTTP.Do(req)
	if err != nil {
		return nil, fmt.Errorf("tidak bisa menghubungi Google: %v", err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	var out googleTokenResponse
	if err := json.Unmarshal(b, &out); err != nil {
		return nil, fmt.Errorf("jawaban token Google tidak valid (HTTP %d)", resp.StatusCode)
	}
	if resp.StatusCode != http.StatusOK || out.Error != "" {
		msg := out.ErrorDescription
		if msg == "" {
			msg = out.Error
		}
		if msg == "" {
			msg = fmt.Sprintf("HTTP %d", resp.StatusCode)
		}
		return nil, fmt.Errorf("Google menolak token: %s", msg)
	}
	return &out, nil
}

func exchangeGoogleCode(ctx context.Context, clientID, clientSecret, redirectURI, code string) (*googleTokenResponse, error) {
	form := url.Values{}
	form.Set("grant_type", "authorization_code")
	form.Set("code", code)
	form.Set("client_id", clientID)
	form.Set("client_secret", clientSecret)
	form.Set("redirect_uri", redirectURI)
	return googleTokenRequest(ctx, form)
}

func refreshGoogleToken(ctx context.Context, clientID, clientSecret, refreshToken string) (*googleTokenResponse, error) {
	form := url.Values{}
	form.Set("grant_type", "refresh_token")
	form.Set("refresh_token", refreshToken)
	form.Set("client_id", clientID)
	form.Set("client_secret", clientSecret)
	return googleTokenRequest(ctx, form)
}

type googleUserInfo struct {
	Sub     string `json:"sub"`
	Email   string `json:"email"`
	Name    string `json:"name"`
	Picture string `json:"picture"`
}

func fetchGoogleUserInfo(ctx context.Context, accessToken string) (*googleUserInfo, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, googleUserInfoURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+accessToken)
	resp, err := googleOAuthHTTP.Do(req)
	if err != nil {
		return nil, fmt.Errorf("tidak bisa mengambil info akun Google: %v", err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("info akun Google HTTP %d", resp.StatusCode)
	}
	var out googleUserInfo
	if err := json.Unmarshal(b, &out); err != nil {
		return nil, errors.New("info akun Google tidak valid")
	}
	return &out, nil
}

func revokeGoogleToken(ctx context.Context, token string) {
	if strings.TrimSpace(token) == "" {
		return
	}
	form := url.Values{}
	form.Set("token", token)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, googleRevokeURL, strings.NewReader(form.Encode()))
	if err != nil {
		return
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := googleOAuthHTTP.Do(req)
	if err == nil {
		resp.Body.Close()
	}
}

// googleAuthorizeURL builds the consent URL. access_type=offline plus
// prompt=consent guarantees a refresh_token even when the account was linked
// before (the user may link several Google accounts).
func googleAuthorizeURL(clientID, redirectURI, state string) string {
	q := url.Values{}
	q.Set("client_id", clientID)
	q.Set("redirect_uri", redirectURI)
	q.Set("response_type", "code")
	q.Set("scope", googleScopesString(googleOAuthScopes))
	q.Set("access_type", "offline")
	q.Set("prompt", "consent")
	q.Set("include_granted_scopes", "true")
	q.Set("state", state)
	return googleAuthURL + "?" + q.Encode()
}
