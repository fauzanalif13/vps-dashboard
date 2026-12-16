package panel

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"sort"
	"strings"
	"time"

	"vpsdash/internal/wire"
)

// The AI Router page shows the providers and models OmniRoute knows about, so
// the dashboard does not need the OmniRoute UI just to pick a model. The list
// comes from the router's own /v1/models (the same list Claude Code sees); the
// router key is fetched from the agent and never sent to the browser.

type routerModel struct {
	ID            string `json:"id"`
	Owner         string `json:"owned_by"`
	ContextLength int64  `json:"context_length"`
}

type routerProvider struct {
	ID     string   `json:"id"`
	Models []string `json:"models"`
}

type routerCred struct {
	Key   string
	Model string
}

// routerCredentials reads Claude Code's router key through the agent. It is
// cached for a few minutes so opening the page repeatedly does not keep
// reading (and auditing) the settings file.
func (s *Server) routerCredentials(r *http.Request) (*routerCred, error) {
	s.routerMu.Lock()
	defer s.routerMu.Unlock()
	if s.routerC != nil && time.Since(s.routerAt) < 5*time.Minute {
		return s.routerC, nil
	}
	data, err := s.agentAction(r, "router.creds", nil)
	if err != nil {
		return nil, err
	}
	var v struct {
		Key   string `json:"key"`
		Model string `json:"model"`
	}
	if err := json.Unmarshal(data, &v); err != nil {
		return nil, err
	}
	s.routerC = &routerCred{Key: v.Key, Model: v.Model}
	s.routerAt = time.Now()
	return s.routerC, nil
}

// routerCredentialsCtx is the background variant used by the WhatsApp bot,
// where there is no browser request to inherit an identity from.
func (s *Server) routerCredentialsCtx(ctx context.Context) (*routerCred, error) {
	s.routerMu.Lock()
	if s.routerC != nil && time.Since(s.routerAt) < 5*time.Minute {
		c := s.routerC
		s.routerMu.Unlock()
		return c, nil
	}
	s.routerMu.Unlock()
	var v struct {
		Key   string `json:"key"`
		Model string `json:"model"`
	}
	if err := s.agentCall(ctx, "router.creds", nil, &v); err != nil {
		return nil, err
	}
	c := &routerCred{Key: v.Key, Model: v.Model}
	s.routerMu.Lock()
	s.routerC = c
	s.routerAt = time.Now()
	s.routerMu.Unlock()
	return c, nil
}

// agentAction calls one agent action as the caller, the same way handleAgent
// does, and unwraps the {"data": ...} envelope.
func (s *Server) agentAction(r *http.Request, action string, in any) (json.RawMessage, error) {
	var body io.Reader = http.NoBody
	if in != nil {
		b, err := json.Marshal(in)
		if err != nil {
			return nil, err
		}
		body = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(r.Context(), http.MethodPost, wire.AgentBase+action, body)
	if err != nil {
		return nil, err
	}
	u := userOf(r)
	req.Header.Set(wire.HActor, u.Username)
	req.Header.Set(wire.HRole, u.Role)
	req.Header.Set(wire.HIP, clientIP(r))
	req.Header.Set("Content-Type", "application/json")
	resp, err := s.agent.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if err != nil {
		return nil, err
	}
	var env struct {
		Data  json.RawMessage `json:"data"`
		Error string          `json:"error"`
	}
	if err := json.Unmarshal(b, &env); err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		if env.Error != "" {
			return nil, fmt.Errorf("%s", env.Error)
		}
		return nil, fmt.Errorf("agent HTTP %d", resp.StatusCode)
	}
	return env.Data, nil
}

// routerBases: the panel joins the ai-router network, so the router is reached
// by container name. Only one of the two is usually running.
func routerBases() []string {
	if v := strings.TrimSpace(os.Getenv("VD_ROUTER_URLS")); v != "" {
		var out []string
		for _, p := range strings.Split(v, ",") {
			if p = strings.TrimSpace(p); p != "" {
				out = append(out, strings.TrimRight(p, "/"))
			}
		}
		if len(out) > 0 {
			return out
		}
	}
	return []string{"http://omniroute:20128"}
}

// routerHTTP keeps connections to the router alive between page loads; the
// model catalog is the largest response the panel asks for.
var routerHTTP = &http.Client{Timeout: 12 * time.Second, Transport: &http.Transport{
	MaxIdleConns:    4,
	IdleConnTimeout: 90 * time.Second,
}}

func routerGet(key, path string) ([]byte, error) {
	var last error
	for _, base := range routerBases() {
		req, err := http.NewRequest(http.MethodGet, base+path, nil)
		if err != nil {
			last = err
			continue
		}
		req.Header.Set("Authorization", "Bearer "+key)
		resp, err := routerHTTP.Do(req)
		if err != nil {
			last = err
			continue
		}
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
		resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			last = fmt.Errorf("router %s menjawab HTTP %d", base, resp.StatusCode)
			continue
		}
		return b, nil
	}
	if last == nil {
		last = fmt.Errorf("router tidak terjangkau")
	}
	return nil, last
}

func fetchRouterModels(key string) ([]routerModel, error) {
	b, err := routerGet(key, "/v1/models")
	if err != nil {
		return nil, err
	}
	var d struct {
		Data []routerModel `json:"data"`
	}
	if err := json.Unmarshal(b, &d); err != nil {
		return nil, err
	}
	return d.Data, nil
}

// fetchRouterHealth lists the models of providers that actually have a
// connection (API key / login) in the router. /v1/models is the whole catalog
// (hundreds of models the user has not configured); the health list is what
// can really be used, so the picker shows only that.
func fetchRouterHealth(key string) (map[string]bool, error) {
	b, err := routerGet(key, "/api/v1/models/health")
	if err != nil {
		return nil, err
	}
	var d struct {
		Data []struct {
			ID    string `json:"id"`
			State string `json:"state"`
		} `json:"data"`
	}
	if err := json.Unmarshal(b, &d); err != nil {
		return nil, err
	}
	out := map[string]bool{}
	for _, m := range d.Data {
		if m.ID != "" {
			out[m.ID] = true
		}
	}
	return out, nil
}

func prefixOf(id string) string {
	if i := strings.IndexByte(id, '/'); i > 0 {
		return id[:i]
	}
	return ""
}

// groupRouterModels builds one entry per provider, with each model listed once
// even when OmniRoute exposes it under more than one prefix (e.g. cc/ and
// claude/). The canonical prefix, when present, is the id kept.
func groupRouterModels(ms []routerModel) []routerProvider {
	byProv := map[string]map[string]string{} // provider -> bare model -> id
	for _, m := range ms {
		prov := m.Owner
		if prov == "" {
			prov = prefixOf(m.ID)
		}
		if prov == "" {
			prov = "lain"
		}
		if prov == "combo" {
			prov = "auto"
		}
		bare := m.ID
		if i := strings.IndexByte(m.ID, '/'); i >= 0 {
			bare = m.ID[i+1:]
		}
		if byProv[prov] == nil {
			byProv[prov] = map[string]string{}
		}
		canonical := prov + "/" + bare
		if cur, ok := byProv[prov][bare]; !ok || (m.ID == canonical && cur != canonical) {
			byProv[prov][bare] = m.ID
		}
	}
	out := make([]routerProvider, 0, len(byProv))
	for p, models := range byProv {
		ids := make([]string, 0, len(models))
		for _, id := range models {
			ids = append(ids, id)
		}
		sort.Strings(ids)
		out = append(out, routerProvider{ID: p, Models: ids})
	}
	sort.Slice(out, func(i, j int) bool {
		if (out[i].ID == "auto") != (out[j].ID == "auto") {
			return out[i].ID == "auto"
		}
		return out[i].ID < out[j].ID
	})
	return out
}

func (s *Server) handleRouterModels(w http.ResponseWriter, r *http.Request) error {
	force := r.URL.Query().Get("refresh") == "1"
	if force {
		// The Reload button on the Terminal page asks for fresh data.
		s.routerMu.Lock()
		s.routerC = nil
		s.routerMu.Unlock()
	}
	cred, err := s.routerCredentials(r)
	if err != nil {
		return errf(502, "agent: "+err.Error())
	}
	if cred.Key == "" {
		return errf(502, "API key Claude Code tidak ditemukan di settings.json")
	}

	// The catalog is ~260 KB and can take a second to build; cache the filtered
	// answer briefly so opening the page again is instant. The current model is
	// read fresh each time so a just-saved choice shows up on reload.
	s.modelsMu.Lock()
	cached := s.modelsVal
	hit := !force && cached != nil && s.modelsKey == cred.Key && time.Since(s.modelsAt) < time.Minute
	s.modelsMu.Unlock()

	var resp map[string]any
	if hit {
		if err := json.Unmarshal(cached, &resp); err != nil {
			resp = nil
		}
	}
	if resp == nil {
		type modelRes struct {
			ms  []routerModel
			err error
		}
		type healthRes struct {
			hs  map[string]bool
			err error
		}
		mc, hc := make(chan modelRes, 1), make(chan healthRes, 1)
		go func() { ms, err := fetchRouterModels(cred.Key); mc <- modelRes{ms, err} }()
		go func() { hs, err := fetchRouterHealth(cred.Key); hc <- healthRes{hs, err} }()
		m, h := <-mc, <-hc
		if m.err != nil {
			return errf(502, m.err.Error())
		}
		models := m.ms
		filtered := false
		if h.err == nil && len(h.hs) > 0 {
			kept := models[:0]
			for _, x := range models {
				if h.hs[x.ID] {
					kept = append(kept, x)
				}
			}
			models = kept
			filtered = true
		}
		// Context lengths let the Terminal pass CLAUDE_CODE_MAX_CONTEXT_TOKENS for
		// custom model ids; Claude Code then does not assume a 1m window.
		contexts := map[string]int64{}
		for _, x := range models {
			if x.ContextLength > 0 {
				contexts[x.ID] = x.ContextLength
			}
		}
		resp = map[string]any{"providers": groupRouterModels(models), "contexts": contexts,
			"current": cred.Model, "count": len(models), "filtered": filtered}
		if b, err := json.Marshal(resp); err == nil {
			s.modelsMu.Lock()
			s.modelsVal = b
			s.modelsAt = time.Now()
			s.modelsKey = cred.Key
			s.modelsMu.Unlock()
		}
	}
	resp["current"] = s.currentClaudeModel(r, cred.Model)
	b, err := json.Marshal(resp)
	if err != nil {
		return err
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	_, _ = w.Write(b)
	return nil
}

// currentClaudeModel reads the setting from disk (via the agent) instead of
// trusting the cached credential, so saving a model is visible immediately.
func (s *Server) currentClaudeModel(r *http.Request, fallback string) string {
	data, err := s.agentAction(r, "router.model.get", nil)
	if err != nil {
		return fallback
	}
	var v struct {
		Model string `json:"model"`
	}
	if json.Unmarshal(data, &v) != nil || v.Model == "" {
		return fallback
	}
	return v.Model
}
