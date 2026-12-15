package agent

import (
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"vpsdash/internal/wire"
)

// External AI providers. Claude Code is normally pointed at the built-in AI
// router (ANTHROPIC_BASE_URL=http://127.0.0.1:20128); these actions let an
// admin point it at an external provider instead, and back again.
//
//   ai.provider.list    masked config (admin, keys never leave the host)
//   ai.provider.save    store one provider's base URL / model / key
//   ai.provider.use     activate a provider (or the router) in settings.json
//   ai.provider.clear   forget a provider's key
//
// Keys live in ~/.claude/providers.json (0600, owned by the login user), never
// in the agent's config volume, so they survive a rebuild but stay private.

const (
	providerOpenAI    = "openai"
	providerAnthropic = "anthropic"
	providerKimi      = "kimi"
	providerDeepSeek  = "deepseek"
	providerCustom    = "custom"
	providerRouter    = "router"
)

// providerTemplate is the fixed menu. The set is closed: the agent can only
// ever store these five, so there is no arbitrary key storage surface.
type providerTemplate struct {
	ID      string
	Label   string
	BaseURL string // sensible default; empty means "let Claude Code decide"
	Model   string
	Hint    string
}

var providerTemplates = []providerTemplate{
	{ID: providerOpenAI, Label: "OpenAI", BaseURL: "https://api.openai.com/v1", Model: "gpt-4o", Hint: "API resmi OpenAI"},
	{ID: providerAnthropic, Label: "Anthropic", BaseURL: "https://api.anthropic.com", Model: "claude-sonnet-5-5", Hint: "API resmi Anthropic (Claude)"},
	{ID: providerKimi, Label: "Kimi", BaseURL: "https://api.moonshot.cn/v1", Model: "moonshot-v1-8k", Hint: "Moonshot / Kimi"},
	{ID: providerDeepSeek, Label: "DeepSeek", BaseURL: "https://api.deepseek.com/v1", Model: "deepseek-chat", Hint: "API resmi DeepSeek"},
	{ID: providerCustom, Label: "Custom", Hint: "Provider / router pihak ketiga (mis. CheapestInference)"},
}

func templateByID(id string) *providerTemplate {
	for i := range providerTemplates {
		if providerTemplates[i].ID == id {
			return &providerTemplates[i]
		}
	}
	return nil
}

type providerEntry struct {
	BaseURL string `json:"baseURL"`
	APIKey  string `json:"apiKey"`
	Model   string `json:"model"`
}

// providerStore is the on-disk state. Router holds the baseline to return to
// the built-in router; it is captured once, when the admin first switches away.
type providerStore struct {
	Router    providerEntry            `json:"router"`
	Active    string                   `json:"active"` // provider id or "router"
	Providers map[string]providerEntry `json:"providers"`
}

type providerView struct {
	ID             string `json:"id"`
	Label          string `json:"label"`
	Hint           string `json:"hint"`
	BaseURL        string `json:"baseURL"`
	Model          string `json:"model"`
	DefaultBaseURL string `json:"defaultBaseURL"`
	DefaultModel   string `json:"defaultModel"`
	HasKey         bool   `json:"hasKey"`
	KeyTail        string `json:"keyTail,omitempty"`
}

func (a *Agent) providersPath() string {
	return filepath.Join(a.homeDir(), ".claude", "providers.json")
}

func (a *Agent) loadProviders() (*providerStore, error) {
	st := &providerStore{Active: providerRouter, Providers: map[string]providerEntry{}}
	b, err := os.ReadFile(a.providersPath())
	if os.IsNotExist(err) {
		return st, nil
	}
	if err != nil {
		return nil, fmt.Errorf("providers.json tidak terbaca")
	}
	if err := json.Unmarshal(b, st); err != nil {
		return nil, fmt.Errorf("providers.json tidak valid")
	}
	if st.Providers == nil {
		st.Providers = map[string]providerEntry{}
	}
	if st.Active == "" {
		st.Active = providerRouter
	}
	return st, nil
}

// saveProviders writes the store atomically, 0600, owned by whoever owns the
// .claude folder (the login user), not root.
func (a *Agent) saveProviders(st *providerStore) error {
	path := a.providersPath()
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("tidak bisa membuat folder .claude: %v", err)
	}
	dfi, err := os.Stat(dir)
	if err != nil {
		return err
	}
	out, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return err
	}
	out = append(out, '\n')
	tmp, err := os.CreateTemp(dir, ".providers-*.json")
	if err != nil {
		return fmt.Errorf("tidak bisa menulis providers.json: %v", err)
	}
	tmpName := tmp.Name()
	ok := false
	defer func() {
		if !ok {
			tmp.Close()
			os.Remove(tmpName)
		}
	}()
	if st2, yes := dfi.Sys().(*syscall.Stat_t); yes {
		_ = tmp.Chown(int(st2.Uid), int(st2.Gid))
	}
	if err := tmp.Chmod(0o600); err != nil {
		return err
	}
	if _, err := tmp.Write(out); err != nil {
		return err
	}
	if err := tmp.Sync(); err != nil {
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpName, path); err != nil {
		return err
	}
	ok = true
	return nil
}

func maskKey(k string) (bool, string) {
	if k == "" {
		return false, ""
	}
	if len(k) <= 4 {
		return true, "••••"
	}
	return true, "…" + k[len(k)-4:]
}

func (a *Agent) providerListLocked(st *providerStore) map[string]any {
	views := make([]providerView, 0, len(providerTemplates))
	for _, t := range providerTemplates {
		e := st.Providers[t.ID]
		has, tail := maskKey(e.APIKey)
		views = append(views, providerView{
			ID: t.ID, Label: t.Label, Hint: t.Hint,
			BaseURL: e.BaseURL, Model: e.Model,
			DefaultBaseURL: t.BaseURL, DefaultModel: t.Model,
			HasKey: has, KeyTail: tail,
		})
	}
	rHas, rTail := maskKey(st.Router.APIKey)
	return map[string]any{
		"active":    st.Active,
		"router":    map[string]any{"baseURL": st.Router.BaseURL, "model": st.Router.Model, "hasKey": rHas, "keyTail": rTail},
		"providers": views,
	}
}

func (a *Agent) providerList() (any, error) {
	a.provMu.Lock()
	defer a.provMu.Unlock()
	st, err := a.loadProviders()
	if err != nil {
		return nil, err
	}
	out := a.providerListLocked(st)
	// What settings.json actually points at right now (source of truth).
	eff := map[string]any{"baseURL": "", "model": ""}
	if cs, err := a.claudeSettings(); err == nil {
		eff["baseURL"], _ = cs["baseURL"].(string)
		eff["model"], _ = cs["model"].(string)
	}
	out["effective"] = eff
	return out, nil
}

func validBaseURL(s string) bool {
	if s == "" {
		return true
	}
	u, err := url.Parse(s)
	if err != nil {
		return false
	}
	return (u.Scheme == "http" || u.Scheme == "https") && u.Host != ""
}

func (a *Agent) providerSave(id, baseURL, model, apiKey string) (any, error) {
	if templateByID(id) == nil {
		return nil, bad("provider tidak dikenal")
	}
	baseURL = strings.TrimSpace(baseURL)
	if !validBaseURL(baseURL) {
		return nil, bad("Base URL tidak valid (harus http atau https)")
	}
	model = strings.TrimSpace(model)
	if model != "" && !modelRe.MatchString(model) {
		return nil, bad("nama model tidak valid")
	}
	apiKey = strings.TrimSpace(apiKey)

	a.provMu.Lock()
	defer a.provMu.Unlock()
	st, err := a.loadProviders()
	if err != nil {
		return nil, err
	}
	e := st.Providers[id]
	e.BaseURL = baseURL
	e.Model = model
	if apiKey != "" {
		e.APIKey = apiKey
	}
	st.Providers[id] = e
	if err := a.saveProviders(st); err != nil {
		return nil, err
	}
	return a.providerListLocked(st), nil
}

func (a *Agent) providerClear(id string) (any, error) {
	if templateByID(id) == nil {
		return nil, bad("provider tidak dikenal")
	}
	a.provMu.Lock()
	defer a.provMu.Unlock()
	st, err := a.loadProviders()
	if err != nil {
		return nil, err
	}
	e := st.Providers[id]
	e.APIKey = ""
	st.Providers[id] = e
	if err := a.saveProviders(st); err != nil {
		return nil, err
	}
	return a.providerListLocked(st), nil
}

func (a *Agent) providerUse(id string) (any, error) {
	if id != providerRouter && templateByID(id) == nil {
		return nil, bad("provider tidak dikenal")
	}
	a.provMu.Lock()
	defer a.provMu.Unlock()
	st, err := a.loadProviders()
	if err != nil {
		return nil, err
	}

	cur := map[string]any{}
	if cs, err := a.claudeSettings(); err == nil {
		cur = cs
	}
	str := func(k string) string { s, _ := cur[k].(string); return s }

	var base, key, model, label string
	if id == providerRouter {
		// The first time, capture the current (router) values so we can return.
		if st.Router.APIKey == "" {
			st.Router = providerEntry{BaseURL: str("baseURL"), APIKey: str("key"), Model: str("model")}
		}
		base, key, model = st.Router.BaseURL, st.Router.APIKey, st.Router.Model
		label = "Router bawaan"
		if key == "" {
			return nil, bad("key router bawaan tidak ditemukan di settings.json")
		}
	} else {
		t := templateByID(id)
		e := st.Providers[id]
		if e.APIKey == "" {
			return nil, bad("isi API key %s dulu", t.Label)
		}
		// Before leaving the router, remember how to get back.
		if st.Router.APIKey == "" {
			st.Router = providerEntry{BaseURL: str("baseURL"), APIKey: str("key"), Model: str("model")}
		}
		base, key, model = e.BaseURL, e.APIKey, e.Model
		label = t.Label
	}

	if err := a.setClaudeEnv(map[string]string{
		"ANTHROPIC_BASE_URL":   base,
		"ANTHROPIC_AUTH_TOKEN": key,
		"ANTHROPIC_MODEL":      model,
	}); err != nil {
		return nil, err
	}
	st.Active = id
	if err := a.saveProviders(st); err != nil {
		return nil, err
	}
	out := a.providerListLocked(st)
	out["effective"] = map[string]any{"baseURL": base, "model": model, "label": label}
	return out, nil
}

func (a *Agent) registerProviders() {
	a.register(
		&Action{Name: "ai.provider.list", Min: wire.RoleAdmin, Audit: auditSensitive, Timeout: 15 * time.Second,
			Run: func(c *Call, p json.RawMessage) (any, error) { return a.providerList() }},
		&Action{Name: "ai.provider.save", Min: wire.RoleAdmin, Audit: auditChange, Timeout: 15 * time.Second,
			Target: func(p json.RawMessage) string { return field(p, "id") },
			Run: func(c *Call, p json.RawMessage) (any, error) {
				var q struct{ ID, BaseURL, Model, APIKey string }
				if err := json.Unmarshal(p, &q); err != nil {
					return nil, bad("data tidak valid")
				}
				return a.providerSave(q.ID, q.BaseURL, q.Model, q.APIKey)
			}},
		&Action{Name: "ai.provider.use", Min: wire.RoleAdmin, Audit: auditChange, Timeout: 15 * time.Second,
			Target: func(p json.RawMessage) string { return field(p, "id") },
			Run: func(c *Call, p json.RawMessage) (any, error) {
				var q struct{ ID string }
				if err := json.Unmarshal(p, &q); err != nil {
					return nil, bad("data tidak valid")
				}
				return a.providerUse(strings.TrimSpace(q.ID))
			}},
		&Action{Name: "ai.provider.clear", Min: wire.RoleAdmin, Audit: auditChange, Timeout: 15 * time.Second,
			Target: func(p json.RawMessage) string { return field(p, "id") },
			Run: func(c *Call, p json.RawMessage) (any, error) {
				var q struct{ ID string }
				if err := json.Unmarshal(p, &q); err != nil {
					return nil, bad("data tidak valid")
				}
				return a.providerClear(strings.TrimSpace(q.ID))
			}},
	)
}
