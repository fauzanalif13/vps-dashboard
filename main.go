// vpsdash: one binary, three modes (agent, panel, health).
// Command vpsdash is a small server dashboard in one binary with two modes,
// following the Josjis split: "panel" serves the web UI without privileges and
// "agent" performs a fixed list of named actions on the host.
package main

import (
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"time"
	_ "time/tzdata"

	"vpsdash/internal/agent"
	"vpsdash/internal/panel"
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
		fmt.Fprintln(os.Stderr, "usage: vpsdash panel|agent|health")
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
			Log:          log,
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
