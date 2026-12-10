package agent

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"vpsdash/internal/wire"
)

// router.last reads the newest call OmniRoute wrote down. Claude Code only
// knows it asked the router for "auto"; the router's call log is where the
// model, provider and timing that were really used are recorded. The statusline
// and the Terminal page use this to show the real model, not "auto".
//
// The log is read-only and small (one summary per request), so it is not
// audited like a file read: this is the same class as the metrics actions.

const routerScanLimit = 200

type routerLog struct {
	Summary struct {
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
	} `json:"summary"`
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
	)
}

func (a *Agent) homeDir() string {
	for _, r := range a.cfg.get().Roots {
		if r.ID == "home" {
			return a.host(r.Path)
		}
	}
	return a.host("/home/tamalanrea")
}

// routerLogFiles lists call-log files newest first. Names start with the UTC
// timestamp, so sorting them descending is enough; no stat per file needed for
// the order.
func (a *Agent) routerLogFiles() []string {
	root := filepath.Join(a.homeDir(), "ai-router", "omniroute-data", "call_logs")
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

func readRouterLog(path string) (*routerLog, error) {
	fi, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if fi.Size() > 4<<20 { // a call this large is not a normal summary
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
		l, err := readRouterLog(path)
		if err != nil {
			continue // still being written, or not a summary: try the next
		}
		if sid != "" && l.sessionID() != sid {
			continue
		}
		s := l.Summary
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
