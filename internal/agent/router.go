package agent

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"syscall"
	"time"

	"vpsdash/internal/wire"
)

// The router actions read OmniRoute's own records instead of asking it over
// the network: the agent has no network, but everything it needs is on disk.
//
//   router.last       newest call (model that was really used)
//   router.usage      tokens/requests per provider and model
//   router.creds      Claude Code's router key (panel only; admin)
//   router.model.get  model Claude Code is currently told to use
//   router.model.set  write ANTHROPIC_MODEL in ~/.claude/settings.json
//
// The call log is read-only and small, so these are not audited like a file
// read; the model write is, because it changes how every new Claude Code
// session talks to the router.

const routerScanLimit = 200

// routerSummary mirrors the summary block OmniRoute writes at the top of each
// call log. It is also what the usage totals are built from.
type routerSummary struct {
	ID             string `json:"id"`
	Timestamp      string `json:"timestamp"`
	Model          string `json:"model"`
	RequestedModel string `json:"requestedModel"`
	Provider       string `json:"provider"`
	Account        string `json:"account"`
	Status         int    `json:"status"`
	Duration       int64  `json:"duration"`
	ComboName      string `json:"comboName"`
	APIKeyName     string `json:"apiKeyName"`
	Tokens         struct {
		In        int64 `json:"in"`
		Out       int64 `json:"out"`
		CacheRead int64 `json:"cacheRead"`
	} `json:"tokens"`
}

type routerLog struct {
	Summary     routerSummary `json:"summary"`
	RequestBody struct {
		Metadata struct {
			UserID string `json:"user_id"`
		} `json:"metadata"`
	} `json:"requestBody"`
}

func (a *Agent) registerRouter() {
	a.register(
		&Action{Name: "router.last", Min: wire.RoleOperator, Audit: auditNone, Timeout: 15 * time.Second,
			Run: func(c *Call, p json.RawMessage) (any, error) {
				var q struct {
					Session string `json:"session"`
				}
				_ = json.Unmarshal(p, &q)
				return a.lastRouterCall(q.Session), nil
			}},
		&Action{Name: "router.usage", Min: wire.RoleOperator, Audit: auditNone, Timeout: 60 * time.Second,
			Run: func(c *Call, p json.RawMessage) (any, error) {
				var q struct {
					Days int `json:"days"`
				}
				_ = json.Unmarshal(p, &q)
				return a.routerUsage(q.Days), nil
			}},
		&Action{Name: "router.creds", Min: wire.RoleAdmin, Audit: auditSensitive, Timeout: 15 * time.Second,
			Run: func(c *Call, p json.RawMessage) (any, error) {
				return a.claudeSettings()
			}},
		&Action{Name: "router.model.get", Min: wire.RoleOperator, Audit: auditNone, Timeout: 10 * time.Second,
			Run: func(c *Call, p json.RawMessage) (any, error) {
				s, err := a.claudeSettings()
				if err != nil {
					return nil, err
				}
				return map[string]any{"model": s["model"], "baseURL": s["baseURL"]}, nil
			}},
		&Action{Name: "router.model.set", Min: wire.RoleAdmin, Audit: auditChange, Timeout: 10 * time.Second,
			Target: func(p json.RawMessage) string {
				var q struct {
					Model string `json:"model"`
				}
				_ = json.Unmarshal(p, &q)
				return q.Model
			},
			Run: func(c *Call, p json.RawMessage) (any, error) {
				var q struct {
					Model string `json:"model"`
				}
				if err := json.Unmarshal(p, &q); err != nil {
					return nil, bad("data tidak valid")
				}
				model := strings.TrimSpace(q.Model)
				if !modelRe.MatchString(model) {
					return nil, bad("nama model tidak valid")
				}
				if err := a.setClaudeModel(model); err != nil {
					return nil, err
				}
				return map[string]any{"model": model}, nil
			}},
	)
}

var modelRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:/-]{0,119}$`)

// routerSubdir is the AI Router folder relative to the home root
// (VD_ROUTER_DIR, default "ai-router").
func routerSubdir() string {
	if d := strings.Trim(os.Getenv("VD_ROUTER_DIR"), "/"); d != "" {
		return d
	}
	return "ai-router"
}

func (a *Agent) homeDir() string {
	for _, r := range a.cfg.get().Roots {
		if r.ID == "home" {
			return a.host(r.Path)
		}
	}
	home := strings.TrimRight(os.Getenv("VD_HOME_DIR"), "/")
	if home == "" {
		home = "/home"
	}
	return a.host(home)
}

// ---------- call logs ----------

func (a *Agent) routerLogFiles() []string {
	root := filepath.Join(a.homeDir(), routerSubdir(), "omniroute-data", "call_logs")
	days, err := os.ReadDir(root)
	if err != nil {
		return nil
	}
	var out []string
	for i := len(days) - 1; i >= 0; i-- { // newest date first
		if !days[i].IsDir() {
			continue
		}
		dir := filepath.Join(root, days[i].Name())
		entries, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		names := make([]string, 0, len(entries))
		for _, e := range entries {
			if !e.IsDir() && strings.HasSuffix(e.Name(), ".json") {
				names = append(names, e.Name())
			}
		}
		sort.Sort(sort.Reverse(sort.StringSlice(names)))
		for _, n := range names {
			out = append(out, filepath.Join(dir, n))
		}
	}
	return out
}

// readRouterSummary reads only the beginning of a call log and decodes its
// summary object. Usage scans touch hundreds of files; reading just the first
// 64 KiB of each instead of the whole request/response keeps that cheap.
func readRouterSummary(path string) (*routerSummary, error) {
	fi, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if fi.Size() > 16<<20 {
		return nil, os.ErrInvalid
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	buf := make([]byte, 64<<10)
	n, err := io.ReadFull(f, buf)
	if err != nil && err != io.ErrUnexpectedEOF && err != io.EOF {
		return nil, err
	}
	b := buf[:n]
	const key = `"summary":`
	i := bytes.Index(b, []byte(key))
	if i < 0 {
		return nil, os.ErrInvalid
	}
	j := i + len(key)
	for j < len(b) && (b[j] == ' ' || b[j] == '\t' || b[j] == '\n' || b[j] == '\r') {
		j++
	}
	if j >= len(b) || b[j] != '{' {
		return nil, os.ErrInvalid
	}
	depth := 0
	inStr, esc := false, false
	for k := j; k < len(b); k++ {
		c := b[k]
		if inStr {
			switch {
			case esc:
				esc = false
			case c == '\\':
				esc = true
			case c == '"':
				inStr = false
			}
			continue
		}
		switch c {
		case '"':
			inStr = true
		case '{':
			depth++
		case '}':
			depth--
			if depth == 0 {
				var s routerSummary
				if err := json.Unmarshal(b[j:k+1], &s); err != nil {
					return nil, err
				}
				return &s, nil
			}
		}
	}
	return nil, os.ErrInvalid
}

func readRouterLog(path string) (*routerLog, error) {
	fi, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if fi.Size() > 16<<20 {
		return nil, os.ErrInvalid
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var l routerLog
	if err := json.Unmarshal(b, &l); err != nil {
		return nil, err
	}
	return &l, nil
}

func (l *routerLog) sessionID() string {
	var u struct {
		SessionID string `json:"session_id"`
	}
	if err := json.Unmarshal([]byte(l.RequestBody.Metadata.UserID), &u); err != nil {
		return ""
	}
	return u.SessionID
}

func (a *Agent) lastRouterCall(session string) map[string]any {
	files := a.routerLogFiles()
	sid := strings.TrimSpace(session)
	// Without a session, look at a couple of the newest files: the very newest
	// may still be in the middle of being written.
	limit := 3
	if sid != "" {
		limit = routerScanLimit
	}
	if len(files) > limit {
		files = files[:limit]
	}
	for _, path := range files {
		var s *routerSummary
		if sid == "" {
			sum, err := readRouterSummary(path)
			if err != nil {
				continue // still being written: try the next
			}
			s = sum
		} else {
			l, err := readRouterLog(path)
			if err != nil || l.sessionID() != sid {
				continue
			}
			s = &l.Summary
		}
		out := map[string]any{
			"found":          true,
			"router":         "OmniRoute",
			"id":             s.ID,
			"timestamp":      s.Timestamp,
			"model":          s.Model,
			"requestedModel": s.RequestedModel,
			"provider":       s.Provider,
			"account":        s.Account,
			"combo":          s.ComboName,
			"status":         s.Status,
			"durationMs":     s.Duration,
			"apiKey":         s.APIKeyName,
			"tokens":         map[string]int64{"in": s.Tokens.In, "out": s.Tokens.Out, "cacheRead": s.Tokens.CacheRead},
		}
		if t, err := time.Parse(time.RFC3339Nano, s.Timestamp); err == nil {
			out["at"] = t.UnixMilli()
			out["ageMs"] = time.Since(t).Milliseconds()
		}
		if sid != "" {
			out["session"] = sid
		}
		return out
	}
	return map[string]any{"found": false, "router": "OmniRoute"}
}

// ---------- usage ----------

type usageAgg struct {
	Requests   int
	Errors     int
	In         int64
	Out        int64
	Cache      int64
	DurSum     int64
	Last       string
	LastStatus int
}

func (u *usageAgg) add(s *routerSummary) {
	u.Requests++
	if s.Status != 0 && s.Status != 200 {
		u.Errors++
	}
	u.In += s.Tokens.In
	u.Out += s.Tokens.Out
	u.Cache += s.Tokens.CacheRead
	u.DurSum += s.Duration
	if s.Timestamp > u.Last {
		u.Last = s.Timestamp
		u.LastStatus = s.Status
	}
}

func (u *usageAgg) row() map[string]any {
	avg := int64(0)
	if u.Requests > 0 {
		avg = u.DurSum / int64(u.Requests)
	}
	return map[string]any{"requests": u.Requests, "errors": u.Errors, "in": u.In, "out": u.Out,
		"cacheRead": u.Cache, "avgMs": avg, "last": u.Last, "lastStatus": u.LastStatus}
}

func (a *Agent) routerUsage(days int) map[string]any {
	if days < 1 {
		days = 1
	}
	if days > 30 {
		days = 30
	}
	root := filepath.Join(a.homeDir(), routerSubdir(), "omniroute-data", "call_logs")
	byModel := map[string]*usageAgg{}
	byProv := map[string]*usageAgg{}
	total := &usageAgg{}
	// Date folders are UTC, matching the log timestamps.
	cutoff := time.Now().UTC().AddDate(0, 0, -(days - 1)).Format("2006-01-02")

	if dirs, err := os.ReadDir(root); err == nil {
		for _, d := range dirs {
			if !d.IsDir() || d.Name() < cutoff {
				continue
			}
			dir := filepath.Join(root, d.Name())
			files, err := os.ReadDir(dir)
			if err != nil {
				continue
			}
			for _, f := range files {
				if f.IsDir() || !strings.HasSuffix(f.Name(), ".json") {
					continue
				}
				s, err := readRouterSummary(filepath.Join(dir, f.Name()))
				if err != nil || s == nil {
					continue
				}
				prov := s.Provider
				if prov == "" {
					prov = "lain"
				}
				model := s.Model
				if model == "" {
					model = s.RequestedModel
				}
				if model == "" {
					model = "-"
				}
				k := prov + "\x00" + model
				if byModel[k] == nil {
					byModel[k] = &usageAgg{}
				}
				byModel[k].add(s)
				if byProv[prov] == nil {
					byProv[prov] = &usageAgg{}
				}
				byProv[prov].add(s)
				total.add(s)
			}
		}
	}

	models := make([]map[string]any, 0, len(byModel))
	for k, v := range byModel {
		prov, model, _ := strings.Cut(k, "\x00")
		row := v.row()
		row["provider"] = prov
		row["model"] = model
		models = append(models, row)
	}
	sort.Slice(models, func(i, j int) bool {
		pi, pj := models[i]["provider"].(string), models[j]["provider"].(string)
		if pi != pj {
			return pi < pj
		}
		return models[i]["requests"].(int) > models[j]["requests"].(int)
	})

	providers := make([]map[string]any, 0, len(byProv))
	for p, v := range byProv {
		row := v.row()
		row["provider"] = p
		providers = append(providers, row)
	}
	sort.Slice(providers, func(i, j int) bool {
		return providers[i]["requests"].(int) > providers[j]["requests"].(int)
	})

	out := map[string]any{"days": days, "rows": models, "providers": providers}
	for k, v := range total.row() {
		out[k] = v
	}
	return out
}

// ---------- Claude Code settings ----------

func (a *Agent) claudeSettingsPath() string {
	return filepath.Join(a.homeDir(), ".claude", "settings.json")
}

func readClaudeEnv(b []byte) (map[string]any, error) {
	var doc map[string]any
	if err := json.Unmarshal(b, &doc); err != nil {
		return nil, err
	}
	env, _ := doc["env"].(map[string]any)
	if env == nil {
		env = map[string]any{}
	}
	return env, nil
}

func (a *Agent) claudeSettings() (map[string]any, error) {
	b, err := os.ReadFile(a.claudeSettingsPath())
	if err != nil {
		return nil, fmt.Errorf("settings.json Claude Code tidak terbaca")
	}
	env, err := readClaudeEnv(b)
	if err != nil {
		return nil, fmt.Errorf("settings.json Claude Code tidak valid")
	}
	str := func(k string) string { v, _ := env[k].(string); return v }
	return map[string]any{
		"model":   str("ANTHROPIC_MODEL"),
		"baseURL": str("ANTHROPIC_BASE_URL"),
		"key":     str("ANTHROPIC_AUTH_TOKEN"),
	}, nil
}

// readClaudeDoc reads and parses ~/.claude/settings.json, returning the file's
// stat so a later write can keep its owner and mode.
func (a *Agent) readClaudeDoc() (map[string]any, os.FileInfo, error) {
	path := a.claudeSettingsPath()
	fi, err := os.Lstat(path)
	if err != nil {
		return nil, nil, fmt.Errorf("settings.json Claude Code tidak ditemukan")
	}
	if !fi.Mode().IsRegular() {
		return nil, nil, fmt.Errorf("settings.json Claude Code bukan file biasa")
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, nil, fmt.Errorf("settings.json Claude Code tidak terbaca")
	}
	var doc map[string]any
	if err := json.Unmarshal(b, &doc); err != nil {
		return nil, nil, fmt.Errorf("settings.json Claude Code tidak valid")
	}
	return doc, fi, nil
}

// writeClaudeDoc atomically writes settings.json back, preserving owner/mode.
func (a *Agent) writeClaudeDoc(path string, fi os.FileInfo, doc map[string]any) error {
	out, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return err
	}
	out = append(out, '\n')

	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, ".settings-*.json")
	if err != nil {
		return fmt.Errorf("tidak bisa menulis settings.json: %v", err)
	}
	tmpName := tmp.Name()
	ok := false
	defer func() {
		if !ok {
			tmp.Close()
			os.Remove(tmpName)
		}
	}()
	if st, yes := fi.Sys().(*syscall.Stat_t); yes {
		_ = tmp.Chown(int(st.Uid), int(st.Gid))
	}
	if err := tmp.Chmod(fi.Mode().Perm()); err != nil {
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

// setClaudeModel rewrites only env.ANTHROPIC_MODEL, keeping every other
// setting (and the file's owner/mode) as it was.
func (a *Agent) setClaudeModel(model string) error {
	path := a.claudeSettingsPath()
	doc, fi, err := a.readClaudeDoc()
	if err != nil {
		return err
	}
	env, _ := doc["env"].(map[string]any)
	if env == nil {
		env = map[string]any{}
	}
	env["ANTHROPIC_MODEL"] = model
	doc["env"] = env
	return a.writeClaudeDoc(path, fi, doc)
}

// setClaudeEnv applies env changes to settings.json; an empty value removes the
// key so Claude Code falls back to its own default.
func (a *Agent) setClaudeEnv(set map[string]string) error {
	path := a.claudeSettingsPath()
	doc, fi, err := a.readClaudeDoc()
	if err != nil {
		return err
	}
	env, _ := doc["env"].(map[string]any)
	if env == nil {
		env = map[string]any{}
	}
	for k, v := range set {
		if v == "" {
			delete(env, k)
		} else {
			env[k] = v
		}
	}
	doc["env"] = env
	return a.writeClaudeDoc(path, fi, doc)
}
