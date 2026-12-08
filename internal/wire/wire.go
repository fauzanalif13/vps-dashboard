// Package wire holds what the panel and the agent share: roles, the headers
// that carry the caller, and an HTTP client that talks over the agent's unix
// socket.
package wire

import (
	"context"
	"net"
	"net/http"
	"time"
)

// Headers the panel sets on every call to the agent. The agent trusts them
// because only the panel's user may connect to its socket (checked with
// SO_PEERCRED).
const (
	HActor = "X-VD-Actor"
	HRole  = "X-VD-Role"
	HIP    = "X-VD-IP"
)

// Role is a user's permission level. Higher includes lower.
type Role int

const (
	RoleNone Role = iota
	RoleViewer
	RoleOperator
	RoleAdmin
)

func ParseRole(s string) Role {
	switch s {
	case "viewer":
		return RoleViewer
	case "operator":
		return RoleOperator
	case "admin":
		return RoleAdmin
	}
	return RoleNone
}

func (r Role) String() string {
	switch r {
	case RoleViewer:
		return "viewer"
	case RoleOperator:
		return "operator"
	case RoleAdmin:
		return "admin"
	}
	return "none"
}

// AgentBase is the URL prefix used with Client; the host part is ignored.
const AgentBase = "http://agent/v1/"

// Client returns an HTTP client whose every connection goes to the unix
// socket at sock. Timeouts are per action, set by the caller's context.
func Client(sock string) *http.Client {
	d := net.Dialer{Timeout: 3 * time.Second}
	return &http.Client{
		Transport: &http.Transport{
			DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
				return d.DialContext(ctx, "unix", sock)
			},
			MaxIdleConns:          8,
			IdleConnTimeout:       60 * time.Second,
			ResponseHeaderTimeout: 10 * time.Minute,
			DisableCompression:    true,
		},
	}
}
