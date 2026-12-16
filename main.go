// vpsdash: one binary, six modes (agent, panel, term, hostwatch, forward, health).
// Command vpsdash is a small server dashboard in one binary with two modes,
// following the Josjis split: "panel" serves the web UI without privileges and
// "agent" performs a fixed list of named actions on the host.
package main

import (
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"time"
	_ "time/tzdata"

	"vpsdash/internal/agent"
	"vpsdash/internal/fwd"
	"vpsdash/internal/hostwatch"
	"vpsdash/internal/panel"
	"vpsdash/internal/term"
	"vpsdash/internal/wire"
)

func env(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}

func main() {
	log := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelInfo}))
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, "usage: vpsdash panel|agent|term|forward|health")
		os.Exit(2)
	}
	sock := env("VD_SOCKET", "/run/vpsdash/agent.sock")
	var err error
	switch os.Args[1] {
	case "agent":
		err = agent.Run(agent.Options{
			Socket:     sock,
			DataDir:    env("VD_AGENT_DATA", "/var/lib/vpsdash-agent"),
			HostPrefix: os.Getenv("VD_HOST_PREFIX"),
			DockerSock: env("VD_DOCKER_SOCK", "/var/run/docker.sock"),
			PanelUID:   env("VD_PANEL_UID", "65532"),
			SocketGID:  env("VD_SOCKET_GID", "10001"),
			Self:       env("VD_SELF", "vpsdash_agent,vpsdash_panel"),
			Log:        log,
		})
	case "panel":
		err = panel.Run(panel.Options{
			Listen:       env("VD_LISTEN", "0.0.0.0:8080"),
			Socket:       sock,
			DataDir:      env("VD_PANEL_DATA", "/var/lib/vpsdash-panel"),
			ExtraHosts:   os.Getenv("VD_HOSTS"),
			CookieSecure: os.Getenv("VD_COOKIE_SECURE") == "true",
			TrustedProxy: os.Getenv("VD_TRUSTED_PROXY"),
			TermSocket:   env("VD_TERM_SOCKET", "/run/vpsdash-term/term.sock"),
			Features:     os.Getenv("VD_FEATURES"),
			Log:          log,
		})
	case "term":
		// Runs on the host as the login user (systemd user service), not in
		// a container: see deploy/term.
		home, _ := os.UserHomeDir()
		err = term.Run(term.Options{
			Socket:    env("VD_TERM_SOCKET", home+"/.local/state/vpsdash-term/term.sock"),
			AllowUIDs: env("VD_TERM_ALLOW_UIDS", "65532"),
			UploadDir: os.Getenv("VD_UPLOAD_DIR"),
			Log:       log,
		})
	case "hostwatch":
		// Runs on the host as the login user (a systemd user service) next to
		// vpsdash-term; watches terminal/Claude Code progress for notifications.
		home, _ := os.UserHomeDir()
		dir := filepath.Join(home, ".local", "state", "vpsdash-term")
		err = hostwatch.Run(hostwatch.Options{
			Socket:    env("VD_HOSTWATCH_SOCKET", filepath.Join(dir, "notify.sock")),
			StateDir:  env("VD_HOSTWATCH_STATE", filepath.Join(home, ".local", "state", "vpsdash-notify")),
			AllowUIDs: env("VD_HOSTWATCH_ALLOW_UIDS", "65532"),
			Log:       log,
		})
	case "forward":
		port, _ := strconv.Atoi(env("VD_FWD_PORT", "24817"))
		err = fwd.Run(fwd.Options{
			Iface: env("VD_FWD_IFACE", "tailscale0"),
			Port:  port,
			To:    env("VD_FWD_TO", "127.0.0.1:24817"),
			Log:   log,
		})
	case "health":
		// Container health checks: "health" asks the panel, "health agent"
		// asks the agent over its socket.
		c := &http.Client{Timeout: 3 * time.Second}
		url := "http://127.0.0.1:8080/healthz"
		if len(os.Args) > 2 && os.Args[2] == "agent" {
			c = wire.Client(sock)
			c.Timeout = 3 * time.Second
			url = wire.AgentBase + "agent.ping"
		}
		resp, e := c.Get(url)
		if e != nil || resp.StatusCode != 200 {
			os.Exit(1)
		}
		return
	default:
		err = fmt.Errorf("unknown mode %q", os.Args[1])
	}
	if err != nil {
		log.Error("exit", "err", err)
		os.Exit(1)
	}
}
