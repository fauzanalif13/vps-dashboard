package panel

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

const (
	assistantChatsMax        = 60
	assistantChatMessagesMax = 200
)

type assistantStore struct {
	mu   sync.Mutex
	path string
	cfg  AssistantConfig
}

func openAssistantStore(dir string) (*assistantStore, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	st := &assistantStore{path: filepath.Join(dir, "assistant.json")}
	b, err := os.ReadFile(st.path)
	if err == nil {
		if err := json.Unmarshal(b, &st.cfg); err != nil {
			return nil, err
		}
	} else if !os.IsNotExist(err) {
		return nil, err
	}
	st.normalizeLocked()
	return st, st.saveLocked()
}

func (s *assistantStore) normalizeLocked() {
	if s.cfg.Settings == (AssistantSettings{}) {
		s.cfg.Settings = defaultAssistantSettings()
	}
	s.cfg.Settings.normalize()
	if s.cfg.Accounts == nil {
		s.cfg.Accounts = []GoogleAccount{}
	}
	if s.cfg.Chats == nil {
		s.cfg.Chats = []AssistantChat{}
	}
	for i := range s.cfg.Chats {
		if s.cfg.Chats[i].Messages == nil {
			s.cfg.Chats[i].Messages = []AssistantMessage{}
		}
	}
	for _, p := range assistantMCPPresets {
		found := false
		for i := range s.cfg.MCP {
			if strings.EqualFold(s.cfg.MCP[i].ID, p.ID) {
				found = true
				if strings.TrimSpace(s.cfg.MCP[i].Name) == "" {
					s.cfg.MCP[i].Name = p.Name
				}
				if strings.TrimSpace(s.cfg.MCP[i].URL) == "" {
					s.cfg.MCP[i].URL = p.URL
				}
				if strings.TrimSpace(s.cfg.MCP[i].AuthMode) == "" {
					s.cfg.MCP[i].AuthMode = "oauth"
				}
				break
			}
		}
		if !found {
			s.cfg.MCP = append(s.cfg.MCP, MCPServer{ID: p.ID, Name: p.Name, URL: p.URL, Enabled: true, AuthMode: "oauth"})
		}
	}
}

func (s *assistantStore) saveLocked() error {
	b, err := json.MarshalIndent(s.cfg, "", " ")
	if err != nil {
		return err
	}
	tmp := s.path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, s.path)
}

func (s *assistantStore) update(fn func(*AssistantConfig) error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := fn(&s.cfg); err != nil {
		return err
	}
	s.trimChatsLocked()
	return s.saveLocked()
}

func (s *assistantStore) trimChatsLocked() {
	for i := range s.cfg.Chats {
		msgs := s.cfg.Chats[i].Messages
		if len(msgs) > assistantChatMessagesMax {
			s.cfg.Chats[i].Messages = append([]AssistantMessage(nil), msgs[len(msgs)-assistantChatMessagesMax:]...)
		}
	}
	if len(s.cfg.Chats) > assistantChatsMax {
		chats := append([]AssistantChat(nil), s.cfg.Chats...)
		sort.SliceStable(chats, func(i, j int) bool { return chats[i].Updated > chats[j].Updated })
		s.cfg.Chats = chats[:assistantChatsMax]
	}
}

func (s *assistantStore) settings() AssistantSettings {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cfg.Settings
}

func (s *assistantStore) saveSettings(v AssistantSettings) (AssistantSettings, error) {
	if err := v.validate(); err != nil {
		return AssistantSettings{}, err
	}
	err := s.update(func(c *AssistantConfig) error { c.Settings = v; return nil })
	return v, err
}

func (s *assistantStore) mcpServers() []MCPServer {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]MCPServer, len(s.cfg.MCP))
	for i, m := range s.cfg.MCP {
		out[i] = m.clone()
	}
	return out
}

func (s *assistantStore) mcpServer(id string) (MCPServer, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	id = strings.ToLower(strings.TrimSpace(id))
	for _, m := range s.cfg.MCP {
		if strings.ToLower(m.ID) == id {
			return m.clone(), true
		}
	}
	return MCPServer{}, false
}

// updateMCPServer applies fn to the stored server and returns the new copy.
func (s *assistantStore) updateMCPServer(id string, fn func(*MCPServer)) (MCPServer, error) {
	id = strings.ToLower(strings.TrimSpace(id))
	var out MCPServer
	err := s.update(func(c *AssistantConfig) error {
		for i := range c.MCP {
			if strings.ToLower(c.MCP[i].ID) == id {
				fn(&c.MCP[i])
				out = c.MCP[i].clone()
				return nil
			}
		}
		return errors.New("server MCP tidak ditemukan")
	})
	return out, err
}

func (s *assistantStore) accounts() []GoogleAccount {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]GoogleAccount, len(s.cfg.Accounts))
	for i, a := range s.cfg.Accounts {
		out[i] = a.clone()
	}
	return out
}

func (s *assistantStore) account(ref string) (GoogleAccount, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	ref = strings.ToLower(strings.TrimSpace(ref))
	for _, a := range s.cfg.Accounts {
		if ref == "" || strings.ToLower(a.ID) == ref || strings.ToLower(a.Email) == ref || strings.ToLower(a.Sub) == ref {
			return a.clone(), true
		}
	}
	return GoogleAccount{}, false
}

func (s *assistantStore) upsertAccount(in GoogleAccount) (GoogleAccount, error) {
	in.Email = strings.TrimSpace(in.Email)
	if in.Email == "" && in.Sub == "" {
		return GoogleAccount{}, errors.New("identitas akun Google tidak lengkap")
	}
	var out GoogleAccount
	err := s.update(func(c *AssistantConfig) error {
		for i := range c.Accounts {
			a := &c.Accounts[i]
			if (in.Sub != "" && a.Sub == in.Sub) || (in.Email != "" && strings.EqualFold(a.Email, in.Email)) {
				if a.ID == "" {
					a.ID = randomID(6)
				}
				a.Sub = in.Sub
				a.Email = in.Email
				a.Name = in.Name
				a.Picture = in.Picture
				a.Scopes = append([]string(nil), in.Scopes...)
				if in.RefreshToken != "" {
					a.RefreshToken = in.RefreshToken
				}
				a.AccessToken = in.AccessToken
				a.Expiry = in.Expiry
				a.ConnectedAt = time.Now().Unix()
				a.Error = ""
				out = a.clone()
				return nil
			}
		}
		in.ID = randomID(6)
		if in.ConnectedAt == 0 {
			in.ConnectedAt = time.Now().Unix()
		}
		in.Scopes = append([]string(nil), in.Scopes...)
		c.Accounts = append(c.Accounts, in)
		out = in.clone()
		return nil
	})
	return out, err
}

func (s *assistantStore) updateAccount(id string, fn func(*GoogleAccount)) error {
	return s.update(func(c *AssistantConfig) error {
		for i := range c.Accounts {
			if c.Accounts[i].ID == id {
				fn(&c.Accounts[i])
				return nil
			}
		}
		return errors.New("akun Google tidak ditemukan")
	})
}

func (s *assistantStore) removeAccount(id string) (GoogleAccount, error) {
	var removed GoogleAccount
	err := s.update(func(c *AssistantConfig) error {
		for i, a := range c.Accounts {
			if a.ID == id || strings.EqualFold(a.Email, id) {
				removed = a.clone()
				c.Accounts = append(c.Accounts[:i], c.Accounts[i+1:]...)
				return nil
			}
		}
		return errors.New("akun Google tidak ditemukan")
	})
	return removed, err
}

func cloneChat(c AssistantChat) AssistantChat {
	out := c
	out.Messages = make([]AssistantMessage, len(c.Messages))
	for i, m := range c.Messages {
		m.Tools = append([]AssistantToolEvent(nil), m.Tools...)
		out.Messages[i] = m
	}
	return out
}

// chats returns summaries (messages included; callers trim/clip as needed),
// newest activity first.
func (s *assistantStore) chats() []AssistantChat {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]AssistantChat, len(s.cfg.Chats))
	for i, c := range s.cfg.Chats {
		out[i] = cloneChat(c)
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Updated > out[j].Updated })
	return out
}

func (s *assistantStore) chat(id string) (AssistantChat, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, c := range s.cfg.Chats {
		if c.ID == id {
			return cloneChat(c), true
		}
	}
	return AssistantChat{}, false
}

func (s *assistantStore) createChat(source string) AssistantChat {
	c := AssistantChat{ID: randomID(8), Created: nowUnix(), Updated: nowUnix(), Source: source, Messages: []AssistantMessage{}}
	_ = s.update(func(cfg *AssistantConfig) error {
		cfg.Chats = append(cfg.Chats, c)
		return nil
	})
	return c
}

// ensureChat returns the chat with the given id, creating it when missing.
func (s *assistantStore) ensureChat(id, source string) AssistantChat {
	s.mu.Lock()
	for _, c := range s.cfg.Chats {
		if c.ID == id {
			out := cloneChat(c)
			s.mu.Unlock()
			return out
		}
	}
	s.mu.Unlock()
	c := AssistantChat{ID: id, Created: nowUnix(), Updated: nowUnix(), Source: source, Messages: []AssistantMessage{}}
	_ = s.update(func(cfg *AssistantConfig) error {
		for _, x := range cfg.Chats {
			if x.ID == id {
				return nil
			}
		}
		cfg.Chats = append(cfg.Chats, c)
		return nil
	})
	return c
}

func (s *assistantStore) deleteChat(id string) bool {
	removed := false
	_ = s.update(func(cfg *AssistantConfig) error {
		for i, c := range cfg.Chats {
			if c.ID == id {
				cfg.Chats = append(cfg.Chats[:i], cfg.Chats[i+1:]...)
				removed = true
				return nil
			}
		}
		return nil
	})
	return removed
}

func (s *assistantStore) clearChat(id string) bool {
	found := false
	_ = s.update(func(cfg *AssistantConfig) error {
		for i := range cfg.Chats {
			if cfg.Chats[i].ID == id {
				cfg.Chats[i].Messages = []AssistantMessage{}
				cfg.Chats[i].Updated = nowUnix()
				found = true
				return nil
			}
		}
		return nil
	})
	return found
}

func (s *assistantStore) appendMessage(chatID string, msg AssistantMessage) (AssistantChat, error) {
	if msg.ID == "" {
		msg.ID = randomID(4)
	}
	if msg.TS == 0 {
		msg.TS = nowUnix()
	}
	var out AssistantChat
	err := s.update(func(cfg *AssistantConfig) error {
		for i := range cfg.Chats {
			c := &cfg.Chats[i]
			if c.ID != chatID {
				continue
			}
			c.Messages = append(c.Messages, msg)
			if len(c.Messages) > assistantChatMessagesMax {
				c.Messages = append([]AssistantMessage(nil), c.Messages[len(c.Messages)-assistantChatMessagesMax:]...)
			}
			if msg.Role == "user" && strings.TrimSpace(c.Title) == "" {
				title := strings.TrimSpace(strings.SplitN(msg.Text, "\n", 2)[0])
				if title == "" {
					title = "Percakapan"
				}
				c.Title = clipRunes(title, 70)
			}
			if msg.TS > c.Updated {
				c.Updated = msg.TS
			}
			out = cloneChat(*c)
			return nil
		}
		return errors.New("percakapan tidak ditemukan")
	})
	return out, err
}
