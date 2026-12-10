package panel

import (
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestGroupRouterModels(t *testing.T) {
	got := groupRouterModels([]routerModel{
		{ID: "cc/claude-sonnet-5", Owner: "claude"},
		{ID: "claude/claude-sonnet-5", Owner: "claude"},
		{ID: "deepseek/deepseek-flash", Owner: "deepseek"},
		{ID: "auto/best-coding", Owner: "combo"},
		{ID: "auto/best-fast", Owner: "combo"},
	})
	if len(got) != 3 {
		t.Fatalf("providers = %d, want 3: %+v", len(got), got)
	}
	if got[0].ID != "auto" {
		t.Errorf("first provider = %q, want auto", got[0].ID)
	}
	var claude []string
	for _, p := range got {
		if p.ID == "claude" {
			claude = p.Models
		}
	}
	if len(claude) != 1 || claude[0] != "claude/claude-sonnet-5" {
		t.Errorf("claude models = %v, want the canonical id once", claude)
	}
}

func TestFetchRouterHealth(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/models/health" {
			http.NotFound(w, r)
			return
		}
		io.WriteString(w, `{"data":[{"id":"claude/claude-sonnet","state":"ok"},{"id":"deepseek/deepseek-flash","state":"ok"}]}`)
	}))
	defer srv.Close()
	t.Setenv("VD_ROUTER_URLS", srv.URL)

	h, err := fetchRouterHealth("k")
	if err != nil {
		t.Fatal(err)
	}
	if !h["claude/claude-sonnet"] || !h["deepseek/deepseek-flash"] || len(h) != 2 {
		t.Fatalf("health = %v", h)
	}
}

func TestFetchRouterModels(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer test-key" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		io.WriteString(w, `{"data":[{"id":"deepseek/deepseek-flash","owned_by":"deepseek"}]}`)
	}))
	defer srv.Close()
	t.Setenv("VD_ROUTER_URLS", srv.URL)

	ms, err := fetchRouterModels("test-key")
	if err != nil {
		t.Fatal(err)
	}
	if len(ms) != 1 || ms[0].ID != "deepseek/deepseek-flash" || ms[0].Owner != "deepseek" {
		t.Fatalf("models = %+v", ms)
	}

	if _, err := fetchRouterModels("wrong"); err == nil {
		t.Error("wrong key was accepted")
	}
}
