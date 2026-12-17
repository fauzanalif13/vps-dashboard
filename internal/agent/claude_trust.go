package agent

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"vpsdash/internal/wire"
)

// claude.trust memastikan folder home (cwd sesi Claude Code yang dibuat dari
// WhatsApp/dashboard) sudah dipercaya di ~/.claude.json, sehingga Claude Code
// tidak menanyakan "Trust this folder" saat sesi baru dimulai.
//
// File tidak ditulis ulang bila nilainya sudah true agar tidak mengganggu
// sesi Claude Code lain yang sedang menulis ~/.claude.json.
func (a *Agent) registerClaudeTrust() {
	a.register(
		&Action{Name: "claude.trust", Min: wire.RoleOperator, Audit: auditChange, Timeout: 10 * time.Second,
			Run: func(c *Call, p json.RawMessage) (any, error) {
				return a.ensureClaudeTrust()
			}},
	)
}

func (a *Agent) claudeTrustPath() string {
	return filepath.Join(a.homeDir(), ".claude.json")
}

// claudeTrustProjectKey is the host path of the login user's home directory
// (the cwd used for Claude Code sessions), e.g. "/home/tamalanrea".
func (a *Agent) claudeTrustProjectKey() string {
	home := a.homeDir()
	prefix := strings.TrimRight(a.opt.HostPrefix, "/")
	if prefix != "" && strings.HasPrefix(home, prefix+"/") {
		return strings.TrimPrefix(home, prefix)
	}
	return home
}

func (a *Agent) ensureClaudeTrust() (any, error) {
	path := a.claudeTrustPath()
	project := a.claudeTrustProjectKey()
	if project == "" {
		return nil, fmt.Errorf("folder home tidak ditemukan")
	}
	fi, err := os.Lstat(path)
	if err != nil {
		if !os.IsNotExist(err) {
			return nil, fmt.Errorf("~/.claude.json tidak terbaca: %v", err)
		}
		// File belum ada: buat baru dengan kepemilikan folder home.
		doc := map[string]any{"projects": map[string]any{
			project: map[string]any{"hasTrustDialogAccepted": true},
		}}
		dir := filepath.Dir(path)
		tmp, terr := os.CreateTemp(dir, ".claude-trust-*.json")
		if terr != nil {
			return nil, fmt.Errorf("tidak bisa menulis ~/.claude.json: %v", terr)
		}
		name := tmp.Name()
		ok := false
		defer func() {
			if !ok {
				_ = tmp.Close()
				_ = os.Remove(name)
			}
		}()
		if hfi, herr := os.Stat(a.homeDir()); herr == nil {
			if st, yes := hfi.Sys().(*syscall.Stat_t); yes {
				_ = tmp.Chown(int(st.Uid), int(st.Gid))
			}
		}
		_ = tmp.Chmod(0o600)
		b, _ := json.MarshalIndent(doc, "", "  ")
		b = append(b, '\n')
		if _, werr := tmp.Write(b); werr != nil {
			return nil, werr
		}
		if cerr := tmp.Close(); cerr != nil {
			return nil, cerr
		}
		if rerr := os.Rename(name, path); rerr != nil {
			return nil, rerr
		}
		ok = true
		return map[string]any{"ok": true, "project": project, "changed": true}, nil
	}
	if !fi.Mode().IsRegular() {
		return nil, fmt.Errorf("~/.claude.json bukan file biasa")
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("~/.claude.json tidak terbaca: %v", err)
	}
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		return nil, fmt.Errorf("~/.claude.json tidak valid: %v", err)
	}
	projects, _ := doc["projects"].(map[string]any)
	if projects == nil {
		projects = map[string]any{}
		doc["projects"] = projects
	}
	entry, _ := projects[project].(map[string]any)
	if entry == nil {
		entry = map[string]any{}
		projects[project] = entry
	}
	if accepted, _ := entry["hasTrustDialogAccepted"].(bool); accepted {
		return map[string]any{"ok": true, "project": project, "changed": false}, nil
	}
	entry["hasTrustDialogAccepted"] = true
	if err := a.writeClaudeDoc(path, fi, doc); err != nil {
		return nil, err
	}
	return map[string]any{"ok": true, "project": project, "changed": true}, nil
}
