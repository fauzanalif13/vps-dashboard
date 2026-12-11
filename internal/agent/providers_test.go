package agent

import (
	"encoding/json"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"testing"

	"vpsdash/internal/wire"
)

// newProviderAgent builds an agent whose home root maps to a temp dir, with
// the provider actions registered and a Claude settings.json present.
func newProviderAgent(t *testing.T) (*Agent, string) {
	t.Helper()
	host := t.TempDir()
	data := t.TempDir()
	cfg, err := loadConfig(data)
	if err != nil {
		t.Fatal(err)
	}
	if err := cfg.update(func(c *Config) error {
		c.Roots = []Root{{ID: "home", Name: "Home", Path: "/home/me"}}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	a := &Agent{opt: Options{HostPrefix: host}, log: slog.New(slog.NewTextHandler(io.Discard, nil)), cfg: cfg,
		actions: map[string]*Action{}, self: map[string]bool{}}
	au, err := openAudit(data)
	if err != nil {
		t.Fatal(err)
	}
	a.audit = au
	a.owners = newOwners(filepath.Join(host, "etc"))
	a.registerProviders()
	return a, host
}

func writeClaudeSettings(t *testing.T, host, body string) {
	t.Helper()
	dir := filepath.Join(host, "home/me/.claude")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "settings.json"), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestProviderRoles(t *testing.T) {
	a, _ := newProviderAgent(t)
	for _, action := range []string{"ai.provider.list", "ai.provider.save", "ai.provider.use", "ai.provider.clear"} {
		if code, _ := call(a, wire.RoleOperator, action, map[string]any{}); code != 403 {
			t.Errorf("operator %s = %d, want 403", action, code)
		}
	}
	if code, out := call(a, wire.RoleAdmin, "ai.provider.list", map[string]any{}); code != 200 {
		t.Fatalf("admin list = %d %v", code, out)
	}
}

func TestProviderSaveValidates(t *testing.T) {
	a, _ := newProviderAgent(t)
	if code, _ := call(a, wire.RoleAdmin, "ai.provider.save", map[string]any{"id": "nope", "baseURL": "https://x"}); code != 400 {
		t.Fatal("unknown provider accepted")
	}
	if code, _ := call(a, wire.RoleAdmin, "ai.provider.save", map[string]any{"id": "openai", "baseURL": "ftp://x"}); code != 400 {
		t.Fatal("bad base URL accepted")
	}
	if code, _ := call(a, wire.RoleAdmin, "ai.provider.save", map[string]any{"id": "openai", "baseURL": "https://api.openai.com/v1", "model": "gpt 4o"}); code != 400 {
		t.Fatal("bad model name accepted")
	}
	if code, out := call(a, wire.RoleAdmin, "ai.provider.save", map[string]any{"id": "openai", "baseURL": "https://api.openai.com/v1", "model": "gpt-4o", "apiKey": "sk-test"}); code != 200 {
		t.Fatalf("valid save = %d %v", code, out)
	}
}

func TestProviderUseSwitchesAndReturns(t *testing.T) {
	a, host := newProviderAgent(t)
	writeClaudeSettings(t, host, `{"env":{"ANTHROPIC_BASE_URL":"http://127.0.0.1:20128","ANTHROPIC_AUTH_TOKEN":"router-key","ANTHROPIC_MODEL":"auto"},"statusLine":{"type":"command"}}`)

	// Activating a provider without a key is refused.
	if code, _ := call(a, wire.RoleAdmin, "ai.provider.use", map[string]any{"id": "openai"}); code != 400 {
		t.Fatal("use without key accepted")
	}

	// Save a key, then activate.
	if code, out := call(a, wire.RoleAdmin, "ai.provider.save", map[string]any{"id": "openai", "baseURL": "https://api.openai.com/v1", "model": "gpt-4o", "apiKey": "sk-openai"}); code != 200 {
		t.Fatalf("save = %d %v", code, out)
	}
	if code, out := call(a, wire.RoleAdmin, "ai.provider.use", map[string]any{"id": "openai"}); code != 200 {
		t.Fatalf("use = %d %v", code, out)
	}

	b, _ := os.ReadFile(filepath.Join(host, "home/me/.claude/settings.json"))
	var doc struct {
		Env map[string]string `json:"env"`
	}
	if err := json.Unmarshal(b, &doc); err != nil {
		t.Fatal(err)
	}
	if doc.Env["ANTHROPIC_BASE_URL"] != "https://api.openai.com/v1" ||
		doc.Env["ANTHROPIC_AUTH_TOKEN"] != "sk-openai" ||
		doc.Env["ANTHROPIC_MODEL"] != "gpt-4o" {
		t.Fatalf("settings.json after use = %v", doc.Env)
	}

	// The keys must never be sent back to the browser in full.
	if code, out := call(a, wire.RoleAdmin, "ai.provider.list", map[string]any{}); code != 200 {
		t.Fatal("list failed")
	} else if d, _ := out["data"].(map[string]any); d != nil {
		if provs, ok := d["providers"].([]any); ok && len(provs) > 0 {
			p := provs[0].(map[string]any)
			if p["apiKey"] != nil || p["hasKey"] != true {
				t.Errorf("full key leaked: %v", p)
			}
		}
	}

	// Returning to the router restores the captured baseline.
	if code, out := call(a, wire.RoleAdmin, "ai.provider.use", map[string]any{"id": "router"}); code != 200 {
		t.Fatalf("use router = %d %v", code, out)
	}
	b, _ = os.ReadFile(filepath.Join(host, "home/me/.claude/settings.json"))
	if err := json.Unmarshal(b, &doc); err != nil {
		t.Fatal(err)
	}
	if doc.Env["ANTHROPIC_BASE_URL"] != "http://127.0.0.1:20128" || doc.Env["ANTHROPIC_AUTH_TOKEN"] != "router-key" {
		t.Fatalf("router not restored: %v", doc.Env)
	}
}

func TestProviderClearForgetsKey(t *testing.T) {
	a, host := newProviderAgent(t)
	writeClaudeSettings(t, host, `{"env":{}}`)
	if code, _ := call(a, wire.RoleAdmin, "ai.provider.save", map[string]any{"id": "deepseek", "apiKey": "sk-ds"}); code != 200 {
		t.Fatal("save failed")
	}
	if code, _ := call(a, wire.RoleAdmin, "ai.provider.clear", map[string]any{"id": "deepseek"}); code != 200 {
		t.Fatal("clear failed")
	}
	if code, out := call(a, wire.RoleAdmin, "ai.provider.use", map[string]any{"id": "deepseek"}); code != 400 {
		t.Fatalf("use after clear = %d %v, want 400", code, out)
	}
}
