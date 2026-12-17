package panel

import (
	"errors"
	"net/url"
	"strings"
	"time"
)

// ============================================================================
// AI Assistant — pengaturan, akun Google yang ditautkan, dan percakapan.
// Disimpan di volume panel (assistant.json, 0600). Token Google tidak pernah
// dikirim ke browser; halaman hanya menerima status dan daftar akun ringkas.
// ============================================================================

type AssistantSettings struct {
	Model              string  `json:"model"` // kosong = ikuti model router aktif
	SystemPrompt       string  `json:"systemPrompt"`
	PublicURL          string  `json:"publicUrl"` // basis URL untuk redirect URI Google
	GoogleClientID     string  `json:"googleClientId"`
	GoogleClientSecret string  `json:"googleClientSecret"`
	MapsAPIKey         string  `json:"mapsApiKey"`
	MaxSteps           int     `json:"maxSteps"`
	Temperature        float64 `json:"temperature"`
	HistoryTurns       int     `json:"historyTurns"`
}

func defaultAssistantSettings() AssistantSettings {
	return AssistantSettings{MaxSteps: 8, Temperature: 0.2, HistoryTurns: 16}
}

func (s *AssistantSettings) normalize() {
	if s.MaxSteps <= 0 {
		s.MaxSteps = 8
	}
	if s.MaxSteps > 16 {
		s.MaxSteps = 16
	}
	if s.Temperature <= 0 {
		s.Temperature = 0.2
	}
	if s.HistoryTurns <= 0 {
		s.HistoryTurns = 16
	}
	if s.HistoryTurns > 40 {
		s.HistoryTurns = 40
	}
	s.Model = strings.TrimSpace(s.Model)
	s.PublicURL = strings.TrimRight(strings.TrimSpace(s.PublicURL), "/")
	s.GoogleClientID = strings.TrimSpace(s.GoogleClientID)
	s.GoogleClientSecret = strings.TrimSpace(s.GoogleClientSecret)
	s.MapsAPIKey = strings.TrimSpace(s.MapsAPIKey)
}

func (s *AssistantSettings) validate() error {
	s.normalize()
	if s.Model != "" && !botModelRe.MatchString(s.Model) {
		return errors.New("nama model AI tidak valid")
	}
	if len([]rune(s.SystemPrompt)) > 8000 {
		return errors.New("instruksi sistem maksimal 4000–8000 karakter")
	}
	if s.PublicURL != "" {
		if len(s.PublicURL) > 300 {
			return errors.New("URL publik terlalu panjang")
		}
		u, err := url.Parse(s.PublicURL)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			return errors.New("URL publik tidak valid (contoh: https://host.tailnet.ts.net:8443)")
		}
	}
	if len(s.GoogleClientID) > 300 || len(s.GoogleClientSecret) > 300 {
		return errors.New("kredensial Google terlalu panjang")
	}
	if len(s.MapsAPIKey) > 300 {
		return errors.New("API key Google Maps terlalu panjang")
	}
	if s.MaxSteps < 1 || s.MaxSteps > 16 {
		return errors.New("batas langkah tool harus 1–16")
	}
	if s.Temperature < 0 || s.Temperature > 1.5 {
		return errors.New("temperature harus antara 0 dan 1.5")
	}
	if s.HistoryTurns < 0 || s.HistoryTurns > 40 {
		return errors.New("riwayat percakapan harus 0–40 pesan")
	}
	return nil
}

type GoogleAccount struct {
	ID           string   `json:"id"`
	Sub          string   `json:"sub"`
	Email        string   `json:"email"`
	Name         string   `json:"name"`
	Picture      string   `json:"picture"`
	Scopes       []string `json:"scopes"`
	RefreshToken string   `json:"refreshToken,omitempty"`
	AccessToken  string   `json:"accessToken,omitempty"`
	Expiry       int64    `json:"expiry"`
	ConnectedAt  int64    `json:"connectedAt"`
	LastUsedAt   int64    `json:"lastUsedAt,omitempty"`
	Error        string   `json:"error,omitempty"`
}

func (a GoogleAccount) clone() GoogleAccount {
	out := a
	out.Scopes = append([]string(nil), a.Scopes...)
	return out
}

func googleScopesString(scopes []string) string { return strings.Join(scopes, " ") }

type AssistantToolEvent struct {
	Name    string `json:"name"`
	Summary string `json:"summary,omitempty"`
	OK      bool   `json:"ok"`
	Error   string `json:"error,omitempty"`
}

type AssistantMessage struct {
	ID     string               `json:"id,omitempty"`
	TS     int64                `json:"ts"`
	Role   string               `json:"role"` // user | assistant
	Text   string               `json:"text"`
	Tools  []AssistantToolEvent `json:"tools,omitempty"`
	Model  string               `json:"model,omitempty"`
	Error  string               `json:"error,omitempty"`
	Source string               `json:"source,omitempty"` // web | wa
}

type AssistantChat struct {
	ID       string             `json:"id"`
	Title    string             `json:"title"`
	Created  int64              `json:"created"`
	Updated  int64              `json:"updated"`
	Source   string             `json:"source,omitempty"`
	Messages []AssistantMessage `json:"messages"`
}

// MCPTool is one tool advertised by an MCP server (cached from tools/list).
type MCPTool struct {
	Name        string         `json:"name"`
	Exposed     string         `json:"exposed,omitempty"` // nama function-calling ke model
	Title       string         `json:"title,omitempty"`
	Description string         `json:"description,omitempty"`
	InputSchema map[string]any `json:"inputSchema,omitempty"`
}

// MCPServer is a remote MCP server (Linear/Notion/Canva). Kredensial OAuth
// dan token disimpan di assistant.json dan tidak pernah dikirim ke browser.
type MCPServer struct {
	ID                 string    `json:"id"`
	Name               string    `json:"name"`
	URL                string    `json:"url"`
	Enabled            bool      `json:"enabled"`
	AuthMode           string    `json:"authMode"` // oauth | token
	Token              string    `json:"token,omitempty"`
	ClientID           string    `json:"clientId,omitempty"`
	ClientSecret       string    `json:"clientSecret,omitempty"`
	AccessToken        string    `json:"accessToken,omitempty"`
	RefreshToken       string    `json:"refreshToken,omitempty"`
	TokenExpiry        int64     `json:"tokenExpiry,omitempty"`
	TokenEndpoint      string    `json:"tokenEndpoint,omitempty"`
	Resource           string    `json:"resource,omitempty"`
	Scope              string    `json:"scope,omitempty"`
	RevocationEndpoint string    `json:"revocationEndpoint,omitempty"`
	ConnectedAt        int64     `json:"connectedAt,omitempty"`
	ToolsAt            int64     `json:"toolsAt,omitempty"`
	LastError          string    `json:"lastError,omitempty"`
	Tools              []MCPTool `json:"tools,omitempty"`
}

func (m MCPServer) clone() MCPServer {
	out := m
	if m.Tools != nil {
		out.Tools = make([]MCPTool, len(m.Tools))
		copy(out.Tools, m.Tools)
	}
	return out
}

type AssistantConfig struct {
	Settings AssistantSettings `json:"settings"`
	Accounts []GoogleAccount   `json:"accounts"`
	Chats    []AssistantChat   `json:"chats"`
	MCP      []MCPServer       `json:"mcp,omitempty"`
}

func nowUnix() int64 { return time.Now().Unix() }
