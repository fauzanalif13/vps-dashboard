package agent

import (
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"testing"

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
}
