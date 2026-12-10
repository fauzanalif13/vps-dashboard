package agent

import (
	"encoding/json"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"vpsdash/internal/wire"
)

// TestLastRouterCall checks that the newest call is returned, and that a
// session filter picks that session's call rather than simply the newest one.
func TestLastRouterCall(t *testing.T) {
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
	a := &Agent{opt: Options{HostPrefix: host}, log: slog.New(slog.NewTextHandler(io.Discard, nil)), cfg: cfg}

	dir := filepath.Join(host, "home/me/ai-router/omniroute-data/call_logs/2026-12-10")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	write := func(name, sid, model string) {
		t.Helper()
		body := `{"summary":{"id":"` + name + `","timestamp":"2026-12-10T10:00:00.000Z","status":200,"model":"` + model + `","requestedModel":"p/` + model + `","provider":"p","duration":1200,"tokens":{"in":10,"out":2,"cacheRead":8}},"requestBody":{"metadata":{"user_id":"{\"session_id\":\"` + sid + `\"}"}}}`
		if err := os.WriteFile(filepath.Join(dir, name+".json"), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("2026-12-10T09-00-00.000Z_a", "sess-a", "model-old")
	write("2026-12-10T10-00-00.000Z_b", "sess-b", "model-new")

	got := a.lastRouterCall("")
	if got["found"] != true || got["model"] != "model-new" {
		t.Fatalf("newest call = %v, want model-new", got)
	}
	if got["durationMs"] != int64(1200) && got["durationMs"] != 1200 {
		t.Errorf("durationMs = %v, want 1200", got["durationMs"])
	}

	got = a.lastRouterCall("sess-a")
	if got["found"] != true || got["model"] != "model-old" || got["session"] != "sess-a" {
		t.Fatalf("session call = %v, want model-old for sess-a", got)
	}

	if got := a.lastRouterCall("nobody"); got["found"] != false {
		t.Errorf("unknown session = %v, want found=false", got)
	}
}

func TestRouterActionRoles(t *testing.T) {
	a, _ := newTestAgent(t)
	a.registerRouter()
	if code, out := call(a, wire.RoleViewer, "router.last", map[string]any{}); code != 403 {
		t.Errorf("viewer router.last = %d %v, want 403", code, out)
	}
	code, out := call(a, wire.RoleOperator, "router.last", map[string]any{})
	data, _ := out["data"].(map[string]any)
	if code != 200 || data["found"] != false {
		t.Errorf("operator router.last = %d %v, want 200 found=false", code, out)
	}
	if code, _ := call(a, wire.RoleOperator, "router.model.set", map[string]any{"model": "auto"}); code != 403 {
		t.Errorf("operator router.model.set = %d, want 403", code)
	}
}

func TestSetClaudeModelKeepsOtherSettings(t *testing.T) {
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
	a := &Agent{opt: Options{HostPrefix: host}, log: slog.New(slog.NewTextHandler(io.Discard, nil)), cfg: cfg}

	dir := filepath.Join(host, "home/me/.claude")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "settings.json")
	orig := `{"env":{"ANTHROPIC_BASE_URL":"http://127.0.0.1:20128","ANTHROPIC_AUTH_TOKEN":"secret","ANTHROPIC_MODEL":"auto"},"statusLine":{"type":"command"}}`
	if err := os.WriteFile(path, []byte(orig), 0o600); err != nil {
		t.Fatal(err)
	}

	if err := a.setClaudeModel("deepseek/deepseek-flash"); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Env        map[string]string `json:"env"`
		StatusLine map[string]any    `json:"statusLine"`
	}
	if err := json.Unmarshal(b, &doc); err != nil {
		t.Fatal(err)
	}
	if doc.Env["ANTHROPIC_MODEL"] != "deepseek/deepseek-flash" {
		t.Errorf("model = %q", doc.Env["ANTHROPIC_MODEL"])
	}
	if doc.Env["ANTHROPIC_AUTH_TOKEN"] != "secret" || doc.Env["ANTHROPIC_BASE_URL"] != "http://127.0.0.1:20128" {
		t.Errorf("other env values lost: %v", doc.Env)
	}
	if doc.StatusLine == nil {
		t.Error("statusLine setting lost")
	}
	if fi, err := os.Stat(path); err != nil || fi.Mode().Perm() != 0o600 {
		t.Errorf("mode changed: %v %v", fi.Mode().Perm(), err)
	}
}

func TestRouterUsageAggregates(t *testing.T) {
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
	a := &Agent{opt: Options{HostPrefix: host}, log: slog.New(slog.NewTextHandler(io.Discard, nil)), cfg: cfg}

	day := time.Now().UTC().Format("2006-01-02")
	dir := filepath.Join(host, "home/me/ai-router/omniroute-data/call_logs", day)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	write := func(name, prov, model string, in, out int64) {
		body := `{"summary":{"id":"` + name + `","timestamp":"` + day + `T10:00:00.000Z","status":200,"model":"` + model + `","provider":"` + prov + `","duration":1000,"tokens":{"in":` + itoa(in) + `,"out":` + itoa(out) + `,"cacheRead":5}}}`
		if err := os.WriteFile(filepath.Join(dir, name+".json"), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("a", "deepseek", "deepseek-flash", 100, 10)
	write("b", "deepseek", "deepseek-flash", 50, 5)
	write("c", "claude", "claude-sonnet", 200, 20)

	got := a.routerUsage(1)
	if got["requests"] != 3 {
		t.Errorf("requests = %v, want 3", got["requests"])
	}
	if got["in"] != int64(350) {
		t.Errorf("in = %v, want 350", got["in"])
	}
	rows, _ := got["rows"].([]map[string]any)
	if len(rows) != 2 {
		t.Fatalf("rows = %d, want 2: %v", len(rows), rows)
	}
}

func itoa(n int64) string {
	return strconv.FormatInt(n, 10)
}
