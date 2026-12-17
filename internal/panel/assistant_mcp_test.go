package panel

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"
)

type fakeMCPServer struct {
	t           *testing.T
	srv         *httptest.Server
	mu          sync.Mutex
	requireAuth string
	sessions    int
	lastText    string
	listSSE     bool
	tools       []map[string]any
	tokenCalls  int
	challenge   string
	clientID    string
	expiresTok  string
}

func newFakeMCPServer(t *testing.T, token string) *fakeMCPServer {
	t.Helper()
	f := &fakeMCPServer{
		t: t, requireAuth: token,
		expiresTok: token,
		tools: []map[string]any{{
			"name":        "echo",
			"description": "Echo text",
			"inputSchema": map[string]any{
				"type":       "object",
				"properties": map[string]any{"text": map[string]any{"type": "string"}},
				"required":   []string{"text"},
			},
		}},
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/mcp", f.handleMCP)
	mux.HandleFunc("/.well-known/oauth-protected-resource/mcp", func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(map[string]any{
			"resource":              f.srv.URL + "/mcp",
			"authorization_servers": []string{f.srv.URL},
			"scopes_supported":      []string{"read", "write"},
		})
	})
	mux.HandleFunc("/.well-known/oauth-authorization-server", func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(map[string]any{
			"issuer":                           f.srv.URL,
			"authorization_endpoint":           f.srv.URL + "/authorize",
			"token_endpoint":                   f.srv.URL + "/token",
			"registration_endpoint":            f.srv.URL + "/register",
			"revocation_endpoint":              f.srv.URL + "/token",
			"code_challenge_methods_supported": []string{"S256"},
		})
	})
	mux.HandleFunc("/register", func(w http.ResponseWriter, r *http.Request) {
		var q struct {
			RedirectURIs []string `json:"redirect_uris"`
		}
		_ = json.NewDecoder(r.Body).Decode(&q)
		if len(q.RedirectURIs) == 0 || !strings.HasSuffix(q.RedirectURIs[0], "/api/assistant/mcp/callback") {
			http.Error(w, "bad redirect", 400)
			return
		}
		f.mu.Lock()
		f.clientID = "cid-1"
		f.mu.Unlock()
		w.WriteHeader(201)
		json.NewEncoder(w).Encode(map[string]any{"client_id": "cid-1"})
	})
	mux.HandleFunc("/token", f.handleToken)
	f.srv = httptest.NewServer(mux)
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeMCPServer) handleToken(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		http.Error(w, "bad form", 400)
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.tokenCalls++
	switch r.Form.Get("grant_type") {
	case "authorization_code":
		if r.Form.Get("code") != "code-1" || r.Form.Get("client_id") != "cid-1" {
			http.Error(w, `{"error":"invalid_grant"}`, 400)
			return
		}
		v := r.Form.Get("code_verifier")
		h := sha256.Sum256([]byte(v))
		if base64.RawURLEncoding.EncodeToString(h[:]) != f.challenge {
			http.Error(w, `{"error":"invalid_grant","error_description":"pkce mismatch"}`, 400)
			return
		}
		json.NewEncoder(w).Encode(map[string]any{
			"access_token": "at-1", "refresh_token": "rt-1", "expires_in": 3600, "token_type": "Bearer", "scope": "read write",
		})
	case "refresh_token":
		if r.Form.Get("refresh_token") != "rt-1" || r.Form.Get("client_id") != "cid-1" {
			http.Error(w, `{"error":"invalid_grant"}`, 400)
			return
		}
		f.expiresTok = "at-2"
		json.NewEncoder(w).Encode(map[string]any{
			"access_token": "at-2", "refresh_token": "rt-1", "expires_in": 3600, "token_type": "Bearer",
		})
	default:
		http.Error(w, `{"error":"unsupported_grant_type"}`, 400)
	}
}

type mcpTestReq struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      any             `json:"id"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params"`
}

func (f *fakeMCPServer) writeResult(w http.ResponseWriter, id any, result any, sse bool) {
	payload, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": id, "result": result})
	if sse {
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(200)
		fmt.Fprintf(w, "event: message\ndata: %s\n\n", payload)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Write(payload)
}

func (f *fakeMCPServer) handleMCP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	require := f.requireAuth
	expected := f.expiresTok
	f.mu.Unlock()
	if require != "" && r.Header.Get("Authorization") != "Bearer "+expected {
		w.Header().Set("WWW-Authenticate", `Bearer realm="OAuth", resource_metadata="`+f.srv.URL+`/.well-known/oauth-protected-resource/mcp"`)
		w.WriteHeader(401)
		return
	}
	if r.Method != http.MethodPost {
		http.Error(w, "method", 405)
		return
	}
	body, _ := io.ReadAll(r.Body)
	var req mcpTestReq
	if err := json.Unmarshal(body, &req); err != nil {
		http.Error(w, "bad json", 400)
		return
	}
	switch req.Method {
	case "initialize":
		if req.ID == nil {
			http.Error(w, "missing id", 400)
			return
		}
		f.mu.Lock()
		f.sessions++
		f.mu.Unlock()
		w.Header().Set("Mcp-Session-Id", "sess-1")
		f.writeResult(w, req.ID, map[string]any{
			"protocolVersion": mcpProtocolVersion,
			"capabilities":    map[string]any{"tools": map[string]any{}},
			"serverInfo":      map[string]any{"name": "fake", "version": "1.0"},
		}, false)
	case "notifications/initialized":
		if r.Header.Get("Mcp-Session-Id") != "sess-1" {
			http.Error(w, "no session", 400)
			return
		}
		w.WriteHeader(202)
	case "tools/list":
		if r.Header.Get("Mcp-Session-Id") != "sess-1" || req.ID == nil {
			http.Error(w, "no session", 400)
			return
		}
		f.mu.Lock()
		tools := f.tools
		sse := f.listSSE
		f.mu.Unlock()
		f.writeResult(w, req.ID, map[string]any{"tools": tools}, sse)
	case "tools/call":
		if r.Header.Get("Mcp-Session-Id") != "sess-1" || req.ID == nil {
			http.Error(w, "no session", 400)
			return
		}
		var p struct {
			Name      string         `json:"name"`
			Arguments map[string]any `json:"arguments"`
		}
		if err := json.Unmarshal(req.Params, &p); err != nil || p.Name != "echo" {
			http.Error(w, "bad tool", 400)
			return
		}
		txt, _ := p.Arguments["text"].(string)
		f.mu.Lock()
		f.lastText = txt
		f.mu.Unlock()
		f.writeResult(w, req.ID, map[string]any{
			"content": []map[string]any{{"type": "text", "text": "echo: " + txt}},
			"isError": false,
		}, false)
	default:
		http.Error(w, "unknown method", 400)
	}
}

func TestAssistantMCPTokenConnectAndTools(t *testing.T) {
	s, _ := newAssistantTestServer(t)
	fake := newFakeMCPServer(t, "tok-123")
	fake.listSSE = true // tools/list arrives as text/event-stream
	if _, err := s.assistant.store.updateMCPServer("linear", func(m *MCPServer) {
		m.URL = fake.srv.URL + "/mcp"
		m.AuthMode = "token"
		m.Token = "tok-123"
		m.Enabled = true
	}); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	tools, err := s.assistantMCPListTools(ctx, "linear")
	if err != nil {
		t.Fatalf("list tools: %v", err)
	}
	if len(tools) != 1 || tools[0].Exposed != "mcp_linear_echo" {
		t.Fatalf("tools = %+v", tools)
	}
	all := s.assistantTools()
	found := false
	for _, tl := range all {
		if tl.Name == "mcp_linear_echo" {
			found = true
			if !strings.HasPrefix(tl.Description, "[MCP Linear]") {
				t.Fatalf("description = %q", tl.Description)
			}
		}
	}
	if !found {
		t.Fatal("mcp_linear_echo not exposed in assistantTools()")
	}
	res, err := s.runAssistantTool(ctx, "mcp_linear_echo", map[string]any{"text": "halo"})
	if err != nil {
		t.Fatalf("call tool: %v", err)
	}
	if !strings.Contains(res, "echo: halo") {
		t.Fatalf("result = %s", res)
	}
	fake.mu.Lock()
	defer fake.mu.Unlock()
	if fake.lastText != "halo" {
		t.Fatalf("server received %q", fake.lastText)
	}
	// Disabled servers must not expose tools.
	if _, err := s.assistant.store.updateMCPServer("linear", func(m *MCPServer) { m.Enabled = false }); err != nil {
		t.Fatal(err)
	}
	for _, tl := range s.assistantTools() {
		if tl.Name == "mcp_linear_echo" {
			t.Fatal("disabled MCP server still exposes tools")
		}
	}
}

func TestAssistantMCPOAuthFlowAndRefresh(t *testing.T) {
	s, _ := newAssistantTestServer(t)
	set := s.assistant.store.settings()
	set.PublicURL = "https://dash.example.test"
	if _, err := s.assistant.store.saveSettings(set); err != nil {
		t.Fatal(err)
	}
	fake := newFakeMCPServer(t, "at-1")
	if _, err := s.assistant.store.updateMCPServer("notion", func(m *MCPServer) {
		m.URL = fake.srv.URL + "/mcp"
		m.AuthMode = "oauth"
		m.Enabled = true
	}); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	srv, _ := s.assistant.store.mcpServer("notion")
	redirect := "https://dash.example.test/api/assistant/mcp/callback"
	authURL, err := s.assistantMCPBeginOAuth(ctx, srv, "admin", redirect)
	if err != nil {
		t.Fatalf("begin oauth: %v", err)
	}
	u, err := url.Parse(authURL)
	if err != nil {
		t.Fatal(err)
	}
	q := u.Query()
	if q.Get("client_id") != "cid-1" || q.Get("code_challenge_method") != "S256" || q.Get("resource") != fake.srv.URL+"/mcp" {
		t.Fatalf("auth url query = %v", q)
	}
	fake.mu.Lock()
	fake.challenge = q.Get("code_challenge")
	fake.mu.Unlock()
	// Callback with the code.
	cb := httptest.NewRequest(http.MethodGet, "/api/assistant/mcp/callback?code=code-1&state="+url.QueryEscape(q.Get("state")), nil)
	rec := httptest.NewRecorder()
	s.handleAssistantMCPCallback(rec, cb)
	if rec.Code != 200 {
		t.Fatalf("callback status = %d body=%s", rec.Code, rec.Body.String())
	}
	srv, ok := s.assistant.store.mcpServer("notion")
	if !ok || !mcpServerConnected(srv) || srv.AccessToken != "at-1" || srv.RefreshToken != "rt-1" {
		t.Fatalf("server after callback = %+v", srv)
	}
	if len(srv.Tools) != 1 || srv.Tools[0].Exposed != "mcp_notion_echo" {
		t.Fatalf("tools after callback = %+v", srv.Tools)
	}
	// Force expiry -> tool call must refresh the token to at-2.
	if _, err := s.assistant.store.updateMCPServer("notion", func(m *MCPServer) {
		m.AccessToken = "at-1"
		m.TokenExpiry = time.Now().Unix() - 10
	}); err != nil {
		t.Fatal(err)
	}
	res, err := s.runAssistantTool(ctx, "mcp_notion_echo", map[string]any{"text": "refresh"})
	if err != nil {
		t.Fatalf("call after expiry: %v", err)
	}
	if !strings.Contains(res, "echo: refresh") {
		t.Fatalf("result = %s", res)
	}
	srv, _ = s.assistant.store.mcpServer("notion")
	if srv.AccessToken != "at-2" {
		t.Fatalf("token not refreshed: %+v", srv)
	}
	fake.mu.Lock()
	calls := fake.tokenCalls
	fake.mu.Unlock()
	if calls != 2 {
		t.Fatalf("token endpoint calls = %d, want 2", calls)
	}
}

func TestAssistantMCPPublicViewHidesSecrets(t *testing.T) {
	s, _ := newAssistantTestServer(t)
	if _, err := s.assistant.store.updateMCPServer("canva", func(m *MCPServer) {
		m.AuthMode = "token"
		m.Token = "super-secret-token"
		m.Tools = []MCPTool{{Name: "list_designs", Exposed: "mcp_canva_list_designs"}}
	}); err != nil {
		t.Fatal(err)
	}
	view, _ := json.Marshal(s.assistantMCPPublic())
	if strings.Contains(string(view), "super-secret-token") {
		t.Fatal("public view leaked token")
	}
	servers := s.assistantMCPPublic()
	var canva map[string]any
	for _, m := range servers {
		if m["id"] == "canva" {
			canva = m
		}
	}
	if canva == nil || canva["connected"] != true || canva["toolCount"] != 1 {
		t.Fatalf("canva view = %+v", canva)
	}
	// Presets are always present, even on a fresh store.
	if len(servers) != 3 {
		t.Fatalf("servers = %d, want 3 presets", len(servers))
	}
}
