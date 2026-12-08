// Package fwd publishes the panel on the host's own Tailscale address.
//
// It runs in the host's network namespace, waits until the Tailscale
// interface has an address (it may come up after Docker at boot), listens on
// that address only, and forwards each connection to the panel's loopback
// port. The panel is then reachable from your tailnet as
// http://<host-name>:<port> without a second Tailscale login.
package fwd

import (
	"context"
	"io"
	"log/slog"
	"net"
	"net/netip"
	"os/signal"
	"strconv"
	"sync"
	"syscall"
	"time"
)

type Options struct {
	Iface string // e.g. tailscale0
	Port  int
	To    string // e.g. 127.0.0.1:24817
	Log   *slog.Logger
}

var (
	tsV4 = netip.MustParsePrefix("100.64.0.0/10")
	tsV6 = netip.MustParsePrefix("fd7a:115c:a1e0::/48")
)

func Run(opt Options) error {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
	defer stop()
	var mu sync.Mutex
	active := map[string]net.Listener{}
	waiting := false
	for {
		for _, ip := range addrs(opt.Iface) {
			addr := net.JoinHostPort(ip, strconv.Itoa(opt.Port))
			mu.Lock()
			_, ok := active[addr]
			mu.Unlock()
			if ok {
				continue
			}
			ln, err := net.Listen("tcp", addr)
			if err != nil {
				opt.Log.Warn("listen", "addr", addr, "err", err)
				continue
			}
			opt.Log.Info("forwarding", "from", addr, "to", opt.To)
			waiting = false
			mu.Lock()
			active[addr] = ln
			mu.Unlock()
			go func() {
				serve(ln, opt.To)
				mu.Lock()
				delete(active, addr)
				mu.Unlock()
			}()
		}
		mu.Lock()
		n := len(active)
		mu.Unlock()
		if n == 0 && !waiting {
			opt.Log.Info("waiting for a Tailscale address", "iface", opt.Iface)
			waiting = true
		}
		select {
		case <-ctx.Done():
			mu.Lock()
			for _, ln := range active {
				ln.Close()
			}
			mu.Unlock()
			return nil
		case <-time.After(5 * time.Second):
		}
	}
}

// addrs returns the interface's Tailscale addresses (none if it is down).
func addrs(iface string) []string {
	ifc, err := net.InterfaceByName(iface)
	if err != nil || ifc.Flags&net.FlagUp == 0 {
		return nil
	}
	as, err := ifc.Addrs()
	if err != nil {
		return nil
	}
	var out []string
	for _, a := range as {
		pfx, err := netip.ParsePrefix(a.String())
		if err != nil {
			continue
		}
		if ip := pfx.Addr(); tsV4.Contains(ip) || tsV6.Contains(ip) {
			out = append(out, ip.String())
		}
	}
	return out
}

func serve(ln net.Listener, to string) {
	for {
		c, err := ln.Accept()
		if err != nil {
			ln.Close()
			return
		}
		go pipe(c, to)
	}
}

func pipe(c net.Conn, to string) {
	defer c.Close()
	u, err := net.DialTimeout("tcp", to, 5*time.Second)
	if err != nil {
		return
	}
	defer u.Close()
	done := make(chan struct{}, 2)
	cp := func(dst, src net.Conn) {
		_, _ = io.Copy(dst, src)
		if tc, ok := dst.(*net.TCPConn); ok {
			_ = tc.CloseWrite()
		}
		done <- struct{}{}
	}
	go cp(u, c)
	go cp(c, u)
	<-done
	<-done
}
