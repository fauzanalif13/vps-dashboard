package panel

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"time"
)

// ============================================================================
// MCP (Model Context Protocol) untuk AI Assistant: klien Streamable HTTP
// (JSON-RPC 2.0) + OAuth 2.1 (PKCE, discovery RFC 9728/8414, registrasi klien
// dinamis RFC 7591). Tool dari server MCP yang terhubung diekspos ke model
// sebagai function calling dengan nama "mcp_<server>_<tool>".
// ============================================================================

const (
	mcpProtocolVersion = "2025-06-18"
	mcpMaxBody         = 8 << 20
)

var (
	assistantMCPHTTP      = &http.Client{Timeout: 60 * time.Second}
	assistantMCPOAuthHTTP = &http.Client{Timeout: 25 * time.Second}
)

type MCPPreset struct {
	ID          string
	Name        string
	URL         string
	Description string
	Scopes      []string
}

var assistantMCPPresets = []MCPPreset{
	{
		ID: "linear", Name: "Linear", URL: "https://mcp.linear.app/mcp",
		Description: "Kelola issue, proyek, siklus, dan dokumen Linear.",
		Scopes:      []string{"read", "write"},
	},
	{
		ID: "notion", Name: "Notion", URL: "https://mcp.notion.com/mcp",
		Description: "Cari, baca, buat, dan perbarui halaman serta database Notion.",
	},
	{
		ID: "canva", Name: "Canva", URL: "https://mcp.canva.com/mcp",
		Description: "Cari desain, folder, brand kit/template, dan buat konten Canva.",
	},
}

func assistantMCPPreset(id string) (MCPPreset, bool) {
	id = strings.ToLower(strings.TrimSpace(id))
	for _, p := range assistantMCPPresets {
		if p.ID == id {
			return p, true
		}
	}
	return MCPPreset{}, false
}

func defaultMCPServers() []MCPServer {
	out := make([]MCPServer, 0, len(assistantMCPPresets))
	for _, p := range assistantMCPPresets {
		out = append(out, MCPServer{ID: p.ID, Name: p.Name, URL: p.URL, Enabled: true, AuthMode: "oauth"})
	}
	return out
}

func mcpServerConnected(m MCPServer) bool {
	return strings.TrimSpace(m.Token) != "" || strings.TrimSpace(m.AccessToken) != ""
}

type assistantMCPSession struct {
	mu          sync.Mutex
	id          string
	protocol    string
	initialized bool
	nextID      int
}

type assistantMCPOAuthState struct {
	UserID             string
	ServerID           string
	RedirectURI        string
	Verifier           string
	TokenEndpoint      string
	ClientID           string
	ClientSecret       string
	Resource           string
	Scope              string
	RevocationEndpoint string
	Exp                int64
}

func randomPKCEVerifier() string {
	b := make([]byte, 32)
	_, _ = rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

func pkceChallenge(verifier string) string {
	h := sha256.Sum256([]byte(verifier))
	return base64.RawURLEncoding.EncodeToString(h[:])
}

func (a *assistantService) putMCPState(st assistantMCPOAuthState) string {
	id := randomID(24)
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.mcpStates == nil {
		a.mcpStates = map[string]assistantMCPOAuthState{}
	}
	now := time.Now().Unix()
	for k, v := range a.mcpStates {
		if v.Exp < now {
			delete(a.mcpStates, k)
		}
	}
	st.Exp = now + 900
	a.mcpStates[id] = st
	return id
}

func (a *assistantService) takeMCPState(id string) (assistantMCPOAuthState, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	st, ok := a.mcpStates[id]
	if !ok {
		return assistantMCPOAuthState{}, false
	}
	delete(a.mcpStates, id)
	if st.Exp < time.Now().Unix() {
		return assistantMCPOAuthState{}, false
	}
	return st, true
}

func (s *Server) assistantMCPSession(id string) *assistantMCPSession {
	a := s.assistant
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.mcpSessions == nil {
		a.mcpSessions = map[string]*assistantMCPSession{}
	}
	ses := a.mcpSessions[id]
	if ses == nil {
		ses = &assistantMCPSession{}
		a.mcpSessions[id] = ses
	}
	return ses
}

func (s *Server) assistantMCPSessionReset(id string) {
	a := s.assistant
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.mcpSessions != nil {
		delete(a.mcpSessions, id)
	}
}

func (s *Server) assistantMCPSetError(serverID string, err error) {
	if s.assistant == nil {
		return
	}
	msg := ""
	if err != nil {
		msg = clipRunes(err.Error(), 300)
	}
	_, _ = s.assistant.store.updateMCPServer(serverID, func(m *MCPServer) { m.LastError = msg })
}

// ---------- JSON-RPC over Streamable HTTP ----------

type mcpRPCRequest struct {
	JSONRPC string `json:"jsonrpc"`
	ID      any    `json:"id,omitempty"`
	Method  string `json:"method"`
	Params  any    `json:"params,omitempty"`
}

type mcpRPCError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
	Data    any    `json:"data,omitempty"`
}

type mcpRPCResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  json.RawMessage `json:"result"`
	Error   *mcpRPCError    `json:"error"`
}

func (s *Server) mcpPost(ctx context.Context, endpoint, token, sessionID, protocol string, body []byte) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	if sessionID != "" {
		req.Header.Set("Mcp-Session-Id", sessionID)
	}
	if protocol != "" {
		req.Header.Set("MCP-Protocol-Version", protocol)
	}
	return assistantMCPHTTP.Do(req)
}

func mcpIDMatches(raw json.RawMessage, want int) bool {
	t := strings.TrimSpace(string(raw))
	if t == "" || t == "null" {
		return true
	}
	return t == fmt.Sprint(want)
}

func splitMCPEvents(body string) []string {
	body = strings.ReplaceAll(body, "\r\n", "\n")
	var out []string
	var data []string
	flush := func() {
		if len(data) > 0 {
			out = append(out, strings.Join(data, "\n"))
			data = data[:0]
		}
	}
	for _, line := range strings.Split(body, "\n") {
		if line == "" {
			flush()
			continue
		}
		if strings.HasPrefix(line, "data:") {
			v := strings.TrimPrefix(line, "data:")
			v = strings.TrimPrefix(v, " ")
			data = append(data, v)
		}
	}
	flush()
	return out
}

func parseMCPResponseBody(raw []byte, contentType string, id int) (json.RawMessage, error) {
	if strings.Contains(strings.ToLower(contentType), "text/event-stream") {
		var fallback json.RawMessage
		var fallbackErr error
		for _, ev := range splitMCPEvents(string(raw)) {
			var resp mcpRPCResponse
			if json.Unmarshal([]byte(ev), &resp) != nil {
				continue
			}
			if resp.Error != nil {
				if mcpIDMatches(resp.ID, id) {
					return nil, errors.New(resp.Error.Message)
				}
				fallbackErr = errors.New(resp.Error.Message)
				continue
			}
			if len(resp.Result) > 0 {
				if mcpIDMatches(resp.ID, id) {
					return resp.Result, nil
				}
				fallback = resp.Result
			}
		}
		if len(fallback) > 0 {
			return fallback, nil
		}
		if fallbackErr != nil {
			return nil, fallbackErr
		}
		return nil, errors.New("jawaban stream MCP kosong")
	}
	var out mcpRPCResponse
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, errors.New("jawaban MCP tidak valid")
	}
	if out.Error != nil {
		return nil, errors.New(out.Error.Message)
	}
	return out.Result, nil
}

func (s *Server) mcpInitializeLocked(ctx context.Context, ses *assistantMCPSession, serverID string) error {
	srv, ok := s.assistant.store.mcpServer(serverID)
	if !ok {
		return fmt.Errorf("server MCP %q tidak dikenal", serverID)
	}
	params := map[string]any{
		"protocolVersion": mcpProtocolVersion,
		"capabilities":    map[string]any{},
		"clientInfo":      map[string]any{"name": "vpsdash-assistant", "version": "1.0"},
	}
	body, _ := json.Marshal(mcpRPCRequest{JSONRPC: "2.0", ID: 1, Method: "initialize", Params: params})
	for attempt := 0; attempt < 2; attempt++ {
		token, err := s.assistantMCPToken(ctx, srv)
		if err != nil {
			return err
		}
		resp, err := s.mcpPost(ctx, srv.URL, token, "", "", body)
		if err != nil {
			return fmt.Errorf("tidak bisa menghubungi %s: %v", srv.Name, err)
		}
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, mcpMaxBody))
		resp.Body.Close()
		if resp.StatusCode == http.StatusUnauthorized && attempt == 0 && srv.AuthMode == "oauth" && srv.RefreshToken != "" {
			_ = s.assistantMCPForceRefresh(ctx, serverID)
			srv, _ = s.assistant.store.mcpServer(serverID)
			continue
		}
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			return fmt.Errorf("%s menolak initialize (HTTP %d): %s", srv.Name, resp.StatusCode, clipRunes(strings.TrimSpace(string(raw)), 220))
		}
		result, err := parseMCPResponseBody(raw, resp.Header.Get("Content-Type"), 1)
		if err != nil {
			return fmt.Errorf("%s: %v", srv.Name, err)
		}
		var initRes struct {
			ProtocolVersion string `json:"protocolVersion"`
		}
		_ = json.Unmarshal(result, &initRes)
		ses.id = resp.Header.Get("Mcp-Session-Id")
		ses.protocol = strings.TrimSpace(initRes.ProtocolVersion)
		if ses.protocol == "" {
			ses.protocol = mcpProtocolVersion
		}
		ses.initialized = true
		ses.nextID = 1
		// notifications/initialized (no id, server replies 202/204)
		nb, _ := json.Marshal(mcpRPCRequest{JSONRPC: "2.0", Method: "notifications/initialized"})
		if nresp, nerr := s.mcpPost(ctx, srv.URL, token, ses.id, ses.protocol, nb); nerr == nil {
			_, _ = io.Copy(io.Discard, io.LimitReader(nresp.Body, 64<<10))
			nresp.Body.Close()
		}
		return nil
	}
	return fmt.Errorf("%s menolak initialize", srv.Name)
}

func (s *Server) assistantMCPRPC(ctx context.Context, serverID, method string, params any, notification bool) (json.RawMessage, error) {
	ses := s.assistantMCPSession(serverID)
	ses.mu.Lock()
	defer ses.mu.Unlock()
	for attempt := 0; attempt < 3; attempt++ {
		srv, ok := s.assistant.store.mcpServer(serverID)
		if !ok {
			return nil, fmt.Errorf("server MCP %q tidak dikenal", serverID)
		}
		if !ses.initialized {
			if err := s.mcpInitializeLocked(ctx, ses, serverID); err != nil {
				return nil, err
			}
			srv, _ = s.assistant.store.mcpServer(serverID)
		}
		token, err := s.assistantMCPToken(ctx, srv)
		if err != nil {
			return nil, err
		}
		reqBody := mcpRPCRequest{JSONRPC: "2.0", Method: method, Params: params}
		if !notification {
			ses.nextID++
			reqBody.ID = ses.nextID
		}
		b, _ := json.Marshal(reqBody)
		resp, err := s.mcpPost(ctx, srv.URL, token, ses.id, ses.protocol, b)
		if err != nil {
			return nil, fmt.Errorf("tidak bisa menghubungi %s: %v", srv.Name, err)
		}
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, mcpMaxBody))
		resp.Body.Close()
		if notification {
			if resp.StatusCode == http.StatusUnauthorized && attempt == 0 && srv.AuthMode == "oauth" && srv.RefreshToken != "" {
				_ = s.assistantMCPForceRefresh(ctx, serverID)
				continue
			}
			if resp.StatusCode < 200 || resp.StatusCode >= 300 {
				return nil, fmt.Errorf("%s HTTP %d: %s", srv.Name, resp.StatusCode, clipRunes(strings.TrimSpace(string(raw)), 220))
			}
			return nil, nil
		}
		if resp.StatusCode == http.StatusUnauthorized {
			if attempt == 0 && srv.AuthMode == "oauth" && srv.RefreshToken != "" {
				_ = s.assistantMCPForceRefresh(ctx, serverID)
				continue
			}
			return nil, fmt.Errorf("%s menolak token (HTTP 401); hubungkan ulang di menu AI Assistant › MCP", srv.Name)
		}
		if resp.StatusCode == http.StatusNotFound || (resp.StatusCode == http.StatusBadRequest && strings.Contains(strings.ToLower(string(raw)), "session")) {
			if attempt == 0 {
				ses.initialized = false
				ses.id = ""
				ses.protocol = ""
				continue
			}
		}
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			return nil, fmt.Errorf("%s HTTP %d: %s", srv.Name, resp.StatusCode, clipRunes(strings.TrimSpace(string(raw)), 220))
		}
		if sid := resp.Header.Get("Mcp-Session-Id"); sid != "" {
			ses.id = sid
		}
		result, perr := parseMCPResponseBody(raw, resp.Header.Get("Content-Type"), ses.nextID)
		if perr != nil {
			return nil, fmt.Errorf("%s: %v", srv.Name, perr)
		}
		return result, nil
	}
	return nil, fmt.Errorf("permintaan ke %s gagal setelah beberapa percobaan", serverID)
}

// ---------- token & OAuth ----------

type mcpTokenResponse struct {
	AccessToken      string `json:"access_token"`
	RefreshToken     string `json:"refresh_token"`
	ExpiresIn        int64  `json:"expires_in"`
	Scope            string `json:"scope"`
	TokenType        string `json:"token_type"`
	Error            string `json:"error"`
	ErrorDescription string `json:"error_description"`
}

func (t *mcpTokenResponse) errMessage(status int) string {
	msg := strings.TrimSpace(t.ErrorDescription)
	if msg == "" {
		msg = strings.TrimSpace(t.Error)
	}
	if msg == "" {
		msg = fmt.Sprintf("HTTP %d", status)
	}
	return msg
}

func (s *Server) assistantMCPToken(ctx context.Context, srv MCPServer) (string, error) {
	if srv.AuthMode == "token" {
		if strings.TrimSpace(srv.Token) == "" {
			return "", fmt.Errorf("%s belum dihubungkan (token kosong)", srv.Name)
		}
		return strings.TrimSpace(srv.Token), nil
	}
	now := time.Now().Unix()
	if srv.AccessToken != "" && srv.TokenExpiry > now+60 {
		return srv.AccessToken, nil
	}
	if srv.AccessToken != "" && srv.TokenExpiry == 0 {
		return srv.AccessToken, nil
	}
	if strings.TrimSpace(srv.RefreshToken) != "" && srv.TokenEndpoint != "" {
		return s.assistantMCPRefreshToken(ctx, srv.ID)
	}
	if srv.AccessToken != "" && srv.TokenExpiry > now {
		return srv.AccessToken, nil
	}
	return "", fmt.Errorf("%s belum terhubung atau token kedaluwarsa; hubungkan ulang di menu AI Assistant › MCP", srv.Name)
}

func (s *Server) assistantMCPRefreshToken(ctx context.Context, serverID string) (string, error) {
	srv, ok := s.assistant.store.mcpServer(serverID)
	if !ok {
		return "", errors.New("server MCP tidak ditemukan")
	}
	if strings.TrimSpace(srv.TokenEndpoint) == "" || strings.TrimSpace(srv.RefreshToken) == "" {
		return "", fmt.Errorf("%s tidak punya refresh token", srv.Name)
	}
	form := url.Values{}
	form.Set("grant_type", "refresh_token")
	form.Set("refresh_token", srv.RefreshToken)
	form.Set("client_id", srv.ClientID)
	if srv.ClientSecret != "" {
		form.Set("client_secret", srv.ClientSecret)
	}
	if srv.Resource != "" {
		form.Set("resource", srv.Resource)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, srv.TokenEndpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	resp, err := assistantMCPOAuthHTTP.Do(req)
	if err != nil {
		return "", fmt.Errorf("tidak bisa menghubungi server token %s: %v", srv.Name, err)
	}
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	resp.Body.Close()
	var tok mcpTokenResponse
	_ = json.Unmarshal(b, &tok)
	if resp.StatusCode != http.StatusOK || tok.Error != "" || tok.AccessToken == "" {
		msg := tok.errMessage(resp.StatusCode)
		err := fmt.Errorf("gagal memperbarui token %s: %s", srv.Name, msg)
		s.assistantMCPSetError(serverID, err)
		return "", err
	}
	expiry := time.Now().Unix() + tok.ExpiresIn
	if tok.ExpiresIn <= 0 {
		expiry = time.Now().Unix() + 3000
	}
	_, _ = s.assistant.store.updateMCPServer(serverID, func(m *MCPServer) {
		m.AccessToken = tok.AccessToken
		m.TokenExpiry = expiry
		if tok.RefreshToken != "" {
			m.RefreshToken = tok.RefreshToken
		}
		if tok.Scope != "" {
			m.Scope = tok.Scope
		}
		m.LastError = ""
	})
	return tok.AccessToken, nil
}

func (s *Server) assistantMCPForceRefresh(ctx context.Context, serverID string) error {
	_, _ = s.assistant.store.updateMCPServer(serverID, func(m *MCPServer) {
		m.AccessToken = ""
		m.TokenExpiry = 0
	})
	_, err := s.assistantMCPRefreshToken(ctx, serverID)
	return err
}

type mcpProtectedResourceMeta struct {
	Resource             string   `json:"resource"`
	AuthorizationServers []string `json:"authorization_servers"`
	ScopesSupported      []string `json:"scopes_supported"`
	ResourceName         string   `json:"resource_name"`
}

type mcpAuthServerMeta struct {
	Issuer                            string   `json:"issuer"`
	AuthorizationEndpoint             string   `json:"authorization_endpoint"`
	TokenEndpoint                     string   `json:"token_endpoint"`
	RegistrationEndpoint              string   `json:"registration_endpoint"`
	RevocationEndpoint                string   `json:"revocation_endpoint"`
	ScopesSupported                   []string `json:"scopes_supported"`
	CodeChallengeMethodsSupported     []string `json:"code_challenge_methods_supported"`
	TokenEndpointAuthMethodsSupported []string `json:"token_endpoint_auth_methods_supported"`
}

func mcpFetchJSON(ctx context.Context, rawURL string, out any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/json")
	resp, err := assistantMCPOAuthHTTP.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 16<<10))
		return fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return err
	}
	return json.Unmarshal(b, out)
}

var mcpResourceMetaRe = regexp.MustCompile(`resource_metadata="([^"]+)"`)

func mcpProbeResourceMetadataURL(ctx context.Context, endpoint string) string {
	body, _ := json.Marshal(mcpRPCRequest{JSONRPC: "2.0", ID: 1, Method: "initialize", Params: map[string]any{
		"protocolVersion": mcpProtocolVersion, "capabilities": map[string]any{},
		"clientInfo": map[string]any{"name": "vpsdash-assistant", "version": "1.0"},
	}})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return ""
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	resp, err := assistantMCPOAuthHTTP.Do(req)
	if err != nil {
		return ""
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
	if m := mcpResourceMetaRe.FindStringSubmatch(resp.Header.Get("Www-Authenticate")); len(m) == 2 {
		return m[1]
	}
	return ""
}

func mcpDiscover(ctx context.Context, endpoint string) (mcpProtectedResourceMeta, mcpAuthServerMeta, error) {
	var pr mcpProtectedResourceMeta
	var as mcpAuthServerMeta
	u, err := url.Parse(endpoint)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return pr, as, errors.New("URL endpoint MCP tidak valid")
	}
	origin := u.Scheme + "://" + u.Host
	var prCandidates []string
	if p := strings.TrimRight(u.Path, "/"); p != "" {
		prCandidates = append(prCandidates, origin+"/.well-known/oauth-protected-resource"+p)
	}
	prCandidates = append(prCandidates, origin+"/.well-known/oauth-protected-resource")
	var prErr error
	found := false
	for _, c := range prCandidates {
		if err := mcpFetchJSON(ctx, c, &pr); err == nil {
			found = true
			break
		} else {
			prErr = err
		}
	}
	if !found {
		if metaURL := mcpProbeResourceMetadataURL(ctx, endpoint); metaURL != "" {
			if err := mcpFetchJSON(ctx, metaURL, &pr); err == nil {
				found = true
			} else {
				prErr = err
			}
		}
	}
	if !found {
		return pr, as, fmt.Errorf("tidak bisa membaca metadata OAuth server MCP: %v", prErr)
	}
	if strings.TrimSpace(pr.Resource) == "" {
		pr.Resource = endpoint
	}
	authServers := pr.AuthorizationServers
	if len(authServers) == 0 {
		authServers = []string{origin}
	}
	var asErr error
	for _, srv := range authServers {
		su, err := url.Parse(srv)
		if err != nil || su.Scheme == "" || su.Host == "" {
			continue
		}
		sOrigin := su.Scheme + "://" + su.Host
		candidates := []string{}
		if p := strings.TrimRight(su.Path, "/"); p != "" {
			candidates = append(candidates, sOrigin+"/.well-known/oauth-authorization-server"+p)
			candidates = append(candidates, sOrigin+"/.well-known/openid-configuration"+p)
		}
		candidates = append(candidates,
			sOrigin+"/.well-known/oauth-authorization-server",
			sOrigin+"/.well-known/openid-configuration",
		)
		for _, c := range candidates {
			var candidate mcpAuthServerMeta
			if err := mcpFetchJSON(ctx, c, &candidate); err == nil && candidate.AuthorizationEndpoint != "" && candidate.TokenEndpoint != "" {
				as = candidate
				asErr = nil
				goto metaDone
			} else if err != nil {
				asErr = err
			}
		}
	}
metaDone:
	if as.AuthorizationEndpoint == "" || as.TokenEndpoint == "" {
		return pr, as, fmt.Errorf("metadata OAuth server otorisasi tidak ditemukan: %v", asErr)
	}
	return pr, as, nil
}

func mcpRegisterClient(ctx context.Context, meta mcpAuthServerMeta, redirectURI, scope string) (string, string, error) {
	if strings.TrimSpace(meta.RegistrationEndpoint) == "" {
		return "", "", errors.New("server OAuth tidak mendukung pendaftaran klien dinamis")
	}
	body := map[string]any{
		"client_name":                "vpsdash AI Assistant",
		"redirect_uris":              []string{redirectURI},
		"grant_types":                []string{"authorization_code", "refresh_token"},
		"response_types":             []string{"code"},
		"token_endpoint_auth_method": "none",
	}
	if scope != "" {
		body["scope"] = scope
	}
	b, _ := json.Marshal(body)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, meta.RegistrationEndpoint, bytes.NewReader(b))
	if err != nil {
		return "", "", err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	resp, err := assistantMCPOAuthHTTP.Do(req)
	if err != nil {
		return "", "", fmt.Errorf("tidak bisa mendaftarkan klien OAuth MCP: %v", err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusCreated {
		return "", "", fmt.Errorf("pendaftaran klien OAuth MCP ditolak (HTTP %d): %s", resp.StatusCode, clipRunes(strings.TrimSpace(string(raw)), 240))
	}
	var out struct {
		ClientID     string `json:"client_id"`
		ClientSecret string `json:"client_secret"`
	}
	if err := json.Unmarshal(raw, &out); err != nil || strings.TrimSpace(out.ClientID) == "" {
		return "", "", errors.New("jawaban pendaftaran klien OAuth MCP tidak valid")
	}
	return out.ClientID, out.ClientSecret, nil
}

func (s *Server) assistantMCPBeginOAuth(ctx context.Context, srv MCPServer, userID, redirectURI string) (string, error) {
	pr, meta, err := mcpDiscover(ctx, srv.URL)
	if err != nil {
		return "", err
	}
	scope := strings.Join(pr.ScopesSupported, " ")
	if scope == "" && len(meta.ScopesSupported) > 0 {
		scope = strings.Join(meta.ScopesSupported, " ")
	}
	clientID, clientSecret, err := mcpRegisterClient(ctx, meta, redirectURI, scope)
	if err != nil {
		return "", err
	}
	verifier := randomPKCEVerifier()
	resource := strings.TrimSpace(pr.Resource)
	if resource == "" {
		resource = srv.URL
	}
	st := assistantMCPOAuthState{
		UserID: userID, ServerID: srv.ID, RedirectURI: redirectURI, Verifier: verifier,
		TokenEndpoint: meta.TokenEndpoint, ClientID: clientID, ClientSecret: clientSecret,
		Resource: resource, Scope: scope, RevocationEndpoint: meta.RevocationEndpoint,
	}
	state := s.assistant.putMCPState(st)
	q := url.Values{}
	q.Set("response_type", "code")
	q.Set("client_id", clientID)
	q.Set("redirect_uri", redirectURI)
	q.Set("code_challenge", pkceChallenge(verifier))
	q.Set("code_challenge_method", "S256")
	q.Set("state", state)
	if scope != "" {
		q.Set("scope", scope)
	}
	if resource != "" {
		q.Set("resource", resource)
	}
	sep := "?"
	if strings.Contains(meta.AuthorizationEndpoint, "?") {
		sep = "&"
	}
	return meta.AuthorizationEndpoint + sep + q.Encode(), nil
}

func mcpExchangeCode(ctx context.Context, st assistantMCPOAuthState, code string) (*mcpTokenResponse, error) {
	form := url.Values{}
	form.Set("grant_type", "authorization_code")
	form.Set("code", code)
	form.Set("redirect_uri", st.RedirectURI)
	form.Set("client_id", st.ClientID)
	form.Set("code_verifier", st.Verifier)
	if st.ClientSecret != "" {
		form.Set("client_secret", st.ClientSecret)
	}
	if st.Resource != "" {
		form.Set("resource", st.Resource)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, st.TokenEndpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	resp, err := assistantMCPOAuthHTTP.Do(req)
	if err != nil {
		return nil, fmt.Errorf("tidak bisa menghubungi server token: %v", err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	var tok mcpTokenResponse
	_ = json.Unmarshal(b, &tok)
	if resp.StatusCode != http.StatusOK || tok.Error != "" || tok.AccessToken == "" {
		return nil, fmt.Errorf("server token menolak kode otorisasi: %s", tok.errMessage(resp.StatusCode))
	}
	return &tok, nil
}

func mcpRevokeToken(ctx context.Context, endpoint, clientID, clientSecret, token string) {
	if strings.TrimSpace(endpoint) == "" || strings.TrimSpace(token) == "" {
		return
	}
	form := url.Values{}
	form.Set("token", token)
	form.Set("client_id", clientID)
	if clientSecret != "" {
		form.Set("client_secret", clientSecret)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := assistantMCPOAuthHTTP.Do(req)
	if err == nil {
		resp.Body.Close()
	}
}

// ---------- tools/list & tools/call ----------

func sanitizeMCPIdent(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '_', r == '-':
			b.WriteRune(r)
		default:
			b.WriteByte('_')
		}
	}
	return b.String()
}

func uniqueMCPToolName(serverID, tool string, used map[string]bool) string {
	prefix := "mcp_" + sanitizeMCPIdent(serverID) + "_"
	if len(prefix) > 40 {
		prefix = prefix[:40]
	}
	base := sanitizeMCPIdent(tool)
	if base == "" {
		base = "tool"
	}
	maxTail := 64 - len(prefix)
	if maxTail < 1 {
		maxTail = 1
	}
	if len(base) > maxTail {
		base = base[:maxTail]
	}
	name := prefix + base
	if used[name] {
		for i := 2; ; i++ {
			suf := fmt.Sprintf("_%d", i)
			tail := base
			if len(tail)+len(suf) > maxTail {
				tail = tail[:maxTail-len(suf)]
			}
			cand := prefix + tail + suf
			if !used[cand] {
				name = cand
				break
			}
		}
	}
	used[name] = true
	return name
}

func (s *Server) assistantMCPListTools(ctx context.Context, serverID string) ([]MCPTool, error) {
	var all []MCPTool
	cursor := ""
	for page := 0; page < 10; page++ {
		params := map[string]any{}
		if cursor != "" {
			params["cursor"] = cursor
		}
		raw, err := s.assistantMCPRPC(ctx, serverID, "tools/list", params, false)
		if err != nil {
			s.assistantMCPSetError(serverID, err)
			return nil, err
		}
		var out struct {
			Tools []struct {
				Name        string         `json:"name"`
				Title       string         `json:"title"`
				Description string         `json:"description"`
				InputSchema map[string]any `json:"inputSchema"`
			} `json:"tools"`
			NextCursor string `json:"nextCursor"`
		}
		if err := json.Unmarshal(raw, &out); err != nil {
			err = fmt.Errorf("daftar tool %s tidak valid", serverID)
			s.assistantMCPSetError(serverID, err)
			return nil, err
		}
		for _, t := range out.Tools {
			name := strings.TrimSpace(t.Name)
			if name == "" {
				continue
			}
			all = append(all, MCPTool{
				Name: name, Title: strings.TrimSpace(t.Title),
				Description: strings.TrimSpace(t.Description), InputSchema: t.InputSchema,
			})
		}
		if out.NextCursor == "" || out.NextCursor == cursor {
			break
		}
		cursor = out.NextCursor
	}
	used := map[string]bool{}
	for i := range all {
		all[i].Exposed = uniqueMCPToolName(serverID, all[i].Name, used)
	}
	_, err := s.assistant.store.updateMCPServer(serverID, func(m *MCPServer) {
		m.Tools = all
		m.ToolsAt = time.Now().Unix()
		m.LastError = ""
	})
	if err != nil {
		return nil, err
	}
	return all, nil
}

func mcpToolSchema(in map[string]any) map[string]any {
	out := map[string]any{}
	for k, v := range in {
		if k == "$schema" {
			continue
		}
		out[k] = v
	}
	if _, ok := out["type"]; !ok {
		out["type"] = "object"
	}
	if out["type"] == "object" {
		if _, ok := out["properties"]; !ok {
			out["properties"] = map[string]any{}
		}
	}
	return out
}

func (s *Server) assistantMCPCallTool(ctx context.Context, serverID, toolName string, args map[string]any) (any, error) {
	if args == nil {
		args = map[string]any{}
	}
	raw, err := s.assistantMCPRPC(ctx, serverID, "tools/call", map[string]any{"name": toolName, "arguments": args}, false)
	if err != nil {
		s.assistantMCPSetError(serverID, err)
		return nil, err
	}
	var res struct {
		Content           []map[string]any `json:"content"`
		IsError           bool             `json:"isError"`
		StructuredContent any              `json:"structuredContent,omitempty"`
	}
	if err := json.Unmarshal(raw, &res); err != nil {
		return map[string]any{"raw": clipRunes(string(raw), 12000)}, nil
	}
	if res.IsError {
		var texts []string
		for _, c := range res.Content {
			if t, _ := c["text"].(string); strings.TrimSpace(t) != "" {
				texts = append(texts, t)
			}
		}
		msg := strings.TrimSpace(strings.Join(texts, "\n"))
		if msg == "" {
			msg = "tool MCP mengembalikan galat"
		}
		return nil, errors.New(clipRunes(msg, 800))
	}
	out := map[string]any{}
	if len(res.Content) > 0 {
		out["content"] = res.Content
		var texts []string
		for _, c := range res.Content {
			if t, _ := c["text"].(string); t != "" {
				texts = append(texts, t)
			}
		}
		if len(texts) > 0 {
			out["text"] = strings.Join(texts, "\n")
		}
	}
	if res.StructuredContent != nil {
		out["structuredContent"] = res.StructuredContent
	}
	return out, nil
}

// assistantMCPAssistantTools builds function-calling tools from every enabled
// and connected MCP server (using the cached tools/list result).
func (s *Server) assistantMCPAssistantTools() []assistantTool {
	if s.assistant == nil {
		return nil
	}
	var out []assistantTool
	for _, srv := range s.assistant.store.mcpServers() {
		if !srv.Enabled || !mcpServerConnected(srv) || len(srv.Tools) == 0 {
			continue
		}
		used := map[string]bool{}
		for _, t := range srv.Tools {
			exposed := t.Exposed
			if exposed == "" {
				exposed = uniqueMCPToolName(srv.ID, t.Name, used)
			} else {
				used[exposed] = true
			}
			orig := t.Name
			srvID := srv.ID
			desc := strings.TrimSpace(t.Description)
			if desc == "" {
				desc = "tool " + orig
			}
			desc = "[MCP " + srv.Name + "] " + desc
			out = append(out, assistantTool{
				Name:        exposed,
				Description: desc,
				Parameters:  mcpToolSchema(t.InputSchema),
				Run: func(ctx context.Context, _ *Server, args map[string]any) (any, error) {
					return s.assistantMCPCallTool(ctx, srvID, orig, args)
				},
			})
		}
	}
	return out
}
