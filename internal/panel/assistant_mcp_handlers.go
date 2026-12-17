package panel

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// ============================================================================
// Endpoint MCP untuk AI Assistant (admin): hubungkan Linear/Notion/Canva lewat
// OAuth (registrasi klien dinamis + PKCE) atau token Bearer, kelola tool, dan
// callback OAuth.
// ============================================================================

func (s *Server) assistantMCPPublic() []map[string]any {
	servers := s.assistant.store.mcpServers()
	out := make([]map[string]any, 0, len(servers))
	for _, m := range servers {
		desc := ""
		if p, ok := assistantMCPPreset(m.ID); ok {
			desc = p.Description
		}
		tools := make([]string, 0, len(m.Tools))
		for _, t := range m.Tools {
			name := t.Exposed
			if name == "" {
				name = t.Name
			}
			tools = append(tools, name)
		}
		out = append(out, map[string]any{
			"id":          m.ID,
			"name":        m.Name,
			"description": desc,
			"url":         m.URL,
			"enabled":     m.Enabled,
			"authMode":    m.AuthMode,
			"connected":   mcpServerConnected(m),
			"hasToken":    strings.TrimSpace(m.Token) != "",
			"hasRefresh":  strings.TrimSpace(m.RefreshToken) != "",
			"connectedAt": m.ConnectedAt,
			"toolsAt":     m.ToolsAt,
			"toolCount":   len(m.Tools),
			"tools":       tools,
			"lastError":   m.LastError,
		})
	}
	return out
}

func (s *Server) handleAssistantMCPConnect(w http.ResponseWriter, r *http.Request) error {
	var q struct {
		ID       string `json:"id"`
		AuthMode string `json:"authMode"`
		Token    string `json:"token"`
	}
	if err := decode(r, &q); err != nil {
		return err
	}
	id := strings.ToLower(strings.TrimSpace(q.ID))
	srv, ok := s.assistant.store.mcpServer(id)
	if !ok {
		return errf(404, "server MCP tidak dikenal")
	}
	mode := strings.ToLower(strings.TrimSpace(q.AuthMode))
	if mode == "" {
		mode = "oauth"
	}
	ctx, cancel := context.WithTimeout(r.Context(), 55*time.Second)
	defer cancel()
	switch mode {
	case "token":
		token := strings.TrimSpace(q.Token)
		if token == "" {
			return errf(400, "token wajib diisi")
		}
		if len(token) > 4000 {
			return errf(400, "token terlalu panjang")
		}
		_, err := s.assistant.store.updateMCPServer(id, func(m *MCPServer) {
			m.AuthMode = "token"
			m.Token = token
			m.AccessToken = ""
			m.RefreshToken = ""
			m.TokenExpiry = 0
			m.ConnectedAt = time.Now().Unix()
			m.LastError = ""
		})
		if err != nil {
			return errf(500, err.Error())
		}
		s.assistantMCPSessionReset(id)
		if _, err := s.assistantMCPListTools(ctx, id); err != nil {
			return errf(502, "Token disimpan, tetapi gagal mengambil daftar tool: "+err.Error())
		}
		s.note(r, userOf(r).Username, "assistant.mcp.connect", id, "ok", "mode token")
		writeJSON(w, 200, map[string]any{"ok": true, "servers": s.assistantMCPPublic()})
		return nil

	case "oauth":
		set := s.assistant.store.settings()
		redirect := s.assistantPublicBase(r, set) + "/api/assistant/mcp/callback"
		pu, perr := url.Parse(redirect)
		if perr != nil || pu.Host == "" || (pu.Scheme != "https" && pu.Hostname() != "localhost" && pu.Hostname() != "127.0.0.1") {
			return errf(400, "Menghubungkan MCP lewat OAuth butuh URL publik HTTPS. Isi 'URL publik dashboard' di tab Pengaturan (mis. https://host.tailnet.ts.net) lalu coba lagi.")
		}
		authURL, err := s.assistantMCPBeginOAuth(ctx, srv, userOf(r).Username, redirect)
		if err != nil {
			s.assistantMCPSetError(id, err)
			return errf(502, err.Error())
		}
		writeJSON(w, 200, map[string]any{"url": authURL, "redirectUri": redirect})
		return nil

	default:
		return errf(400, "authMode harus oauth atau token")
	}
}

func (s *Server) handleAssistantMCPDisconnect(w http.ResponseWriter, r *http.Request) error {
	var q struct {
		ID string `json:"id"`
	}
	if err := decode(r, &q); err != nil {
		return err
	}
	id := strings.ToLower(strings.TrimSpace(q.ID))
	srv, ok := s.assistant.store.mcpServer(id)
	if !ok {
		return errf(404, "server MCP tidak dikenal")
	}
	revokeToken := srv.AccessToken
	if srv.AuthMode == "token" {
		revokeToken = ""
	}
	if revokeToken != "" || srv.RefreshToken != "" {
		ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
		tok := srv.RefreshToken
		if tok == "" {
			tok = revokeToken
		}
		mcpRevokeToken(ctx, srv.RevocationEndpoint, srv.ClientID, srv.ClientSecret, tok)
		cancel()
	}
	_, err := s.assistant.store.updateMCPServer(id, func(m *MCPServer) {
		m.Token = ""
		m.AccessToken = ""
		m.RefreshToken = ""
		m.TokenExpiry = 0
		m.ClientID = ""
		m.ClientSecret = ""
		m.TokenEndpoint = ""
		m.Resource = ""
		m.Scope = ""
		m.RevocationEndpoint = ""
		m.ConnectedAt = 0
		m.Tools = nil
		m.ToolsAt = 0
		m.LastError = ""
		m.AuthMode = "oauth"
	})
	if err != nil {
		return errf(500, err.Error())
	}
	s.assistantMCPSessionReset(id)
	s.note(r, userOf(r).Username, "assistant.mcp.disconnect", id, "ok", "")
	writeJSON(w, 200, map[string]any{"ok": true, "servers": s.assistantMCPPublic()})
	return nil
}

func (s *Server) handleAssistantMCPToggle(w http.ResponseWriter, r *http.Request) error {
	var q struct {
		ID      string `json:"id"`
		Enabled bool   `json:"enabled"`
	}
	if err := decode(r, &q); err != nil {
		return err
	}
	id := strings.ToLower(strings.TrimSpace(q.ID))
	if _, ok := s.assistant.store.mcpServer(id); !ok {
		return errf(404, "server MCP tidak dikenal")
	}
	_, err := s.assistant.store.updateMCPServer(id, func(m *MCPServer) { m.Enabled = q.Enabled })
	if err != nil {
		return errf(500, err.Error())
	}
	s.note(r, userOf(r).Username, "assistant.mcp.toggle", id, "ok", map[bool]string{true: "aktif", false: "nonaktif"}[q.Enabled])
	writeJSON(w, 200, map[string]any{"ok": true, "servers": s.assistantMCPPublic()})
	return nil
}

func (s *Server) handleAssistantMCPRefresh(w http.ResponseWriter, r *http.Request) error {
	var q struct {
		ID string `json:"id"`
	}
	if err := decode(r, &q); err != nil {
		return err
	}
	id := strings.ToLower(strings.TrimSpace(q.ID))
	srv, ok := s.assistant.store.mcpServer(id)
	if !ok {
		return errf(404, "server MCP tidak dikenal")
	}
	if !mcpServerConnected(srv) {
		return errf(400, "server MCP belum terhubung")
	}
	ctx, cancel := context.WithTimeout(r.Context(), 45*time.Second)
	defer cancel()
	s.assistantMCPSessionReset(id)
	tools, err := s.assistantMCPListTools(ctx, id)
	if err != nil {
		return errf(502, err.Error())
	}
	s.note(r, userOf(r).Username, "assistant.mcp.refresh", id, "ok", "")
	writeJSON(w, 200, map[string]any{"ok": true, "toolCount": len(tools), "servers": s.assistantMCPPublic()})
	return nil
}

func (s *Server) handleAssistantMCPCallback(w http.ResponseWriter, r *http.Request) {
	fail := func(status int, msg string) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(status)
		_, _ = w.Write([]byte(assistantCallbackHTML("Koneksi MCP gagal", msg, "/#/assistant/mcp")))
	}
	q := r.URL.Query()
	if e := strings.TrimSpace(q.Get("error")); e != "" {
		desc := strings.TrimSpace(q.Get("error_description"))
		if desc != "" {
			e += ": " + desc
		}
		fail(http.StatusBadRequest, "Server MCP menolak permintaan ("+e+").")
		return
	}
	st, ok := s.assistant.takeMCPState(strings.TrimSpace(q.Get("state")))
	if !ok {
		fail(http.StatusBadRequest, "Sesi OAuth MCP tidak valid atau sudah kedaluwarsa. Ulangi menghubungkan dari halaman AI Assistant › MCP.")
		return
	}
	code := strings.TrimSpace(q.Get("code"))
	if code == "" {
		fail(http.StatusBadRequest, "Kode otorisasi MCP tidak ada.")
		return
	}
	srv, ok := s.assistant.store.mcpServer(st.ServerID)
	if !ok {
		fail(http.StatusBadRequest, "Server MCP tidak ditemukan.")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 45*time.Second)
	defer cancel()
	tok, err := mcpExchangeCode(ctx, st, code)
	if err != nil {
		s.assistantMCPSetError(srv.ID, err)
		fail(http.StatusBadGateway, "Gagal menukar kode MCP: "+err.Error())
		return
	}
	expiry := time.Now().Unix() + tok.ExpiresIn
	if tok.ExpiresIn <= 0 {
		expiry = time.Now().Unix() + 3000
	}
	scope := tok.Scope
	if scope == "" {
		scope = st.Scope
	}
	_, err = s.assistant.store.updateMCPServer(srv.ID, func(m *MCPServer) {
		m.AuthMode = "oauth"
		m.Token = ""
		m.AccessToken = tok.AccessToken
		m.RefreshToken = tok.RefreshToken
		m.TokenExpiry = expiry
		m.ClientID = st.ClientID
		m.ClientSecret = st.ClientSecret
		m.TokenEndpoint = st.TokenEndpoint
		m.Resource = st.Resource
		m.Scope = scope
		m.RevocationEndpoint = st.RevocationEndpoint
		m.ConnectedAt = time.Now().Unix()
		m.LastError = ""
	})
	if err != nil {
		fail(http.StatusInternalServerError, "Token MCP tidak bisa disimpan: "+err.Error())
		return
	}
	s.assistantMCPSessionReset(srv.ID)
	if _, err := s.assistantMCPListTools(ctx, srv.ID); err != nil {
		s.assistantMCPSetError(srv.ID, err)
	}
	s.note(r, st.UserID, "assistant.mcp.connect", srv.ID, "ok", "mode oauth")
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = w.Write([]byte(assistantCallbackHTML("Akun MCP tertaut",
		"Akun "+srv.Name+" berhasil ditautkan. Mengalihkan kembali ke dashboard…",
		"/#/assistant/mcp?connected=1")))
}

// assistantMCPSummary is used by the assistant_status tool.
func (s *Server) assistantMCPSummary() []map[string]any {
	out := []map[string]any{}
	for _, m := range s.assistant.store.mcpServers() {
		out = append(out, map[string]any{
			"id": m.ID, "name": m.Name, "enabled": m.Enabled,
			"connected": mcpServerConnected(m), "toolCount": len(m.Tools),
			"lastError": m.LastError,
		})
	}
	return out
}
