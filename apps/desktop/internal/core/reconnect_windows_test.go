package core

import (
	"context"
	"net"
	"os"
	"testing"
	"time"
)

// Explicitly gated: changes the routes of a disposable hosted VM. No service,
// user configuration, external downloads or test traffic while TUN is active.
func TestHostedReconnectTimings(t *testing.T) {
	path := os.Getenv("AUTOCLASH_TIMING_ENGINE")
	if path == "" || os.Getenv("GITHUB_ACTIONS") != "true" || os.Getenv("AUTOCLASH_RUNNER") != "github-hosted" ||
		os.Getenv("GITHUB_EVENT_NAME") != "workflow_dispatch" || os.Getenv("GITHUB_REPOSITORY") != "aoeng/AutoClash" {
		t.Skip("requires a clean GitHub-hosted timing machine")
	}
	const a, b = WindowsTunnelDevice, WindowsTunnelDevice + " B"
	for _, name := range []string{a, b} {
		if _, err := net.InterfaceByName(name); err == nil {
			t.Fatal("refusing existing interface")
		}
	}
	dir := t.TempDir()
	// Windows' first ever reconnect can differ from later reconnects.
	// Compare it on fresh machines, not against a warmed up third request.
	devices := []string{a, a, b, a, b, b, a, a}
	first := os.Getenv("AUTOCLASH_FIRST_RECONNECT")
	if first == "alternate" {
		devices[1] = b
	}
	var previous string
	for i, name := range devices {
		mode := "cold"
		if i != 0 {
			mode = "same"
			if previous != name {
				mode = "alternate"
			}
		}
		previous = name
		if i == 1 && first == "settle" {
			time.Sleep(300 * time.Millisecond)
		}
		t.Run(mode, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 18*time.Second)
			defer cancel()
			_, v6 := preferredInterfaces()
			start := time.Now()
			p, err := Launch(ctx, path, dir, Config{Grouped: true, TunnelDevice: name})
			if err != nil {
				t.Fatal("launch failed")
			}
			launched := time.Now()
			defer func() {
				stop := time.Now()
				if p.SetTunnel(ctx, false) != nil {
					t.Error("disable failed")
				}
				p.Close()
				for {
					nic, err := net.InterfaceByName(name)
					if err != nil || nic.Flags&net.FlagUp == 0 {
						break
					}
					if ctx.Err() != nil {
						t.Fatal("interface still up")
					}
					time.Sleep(10 * time.Millisecond)
				}
				t.Logf("timing %s stop_ms=%d", mode, time.Since(stop).Milliseconds())
			}()
			if p.SetTunnel(ctx, true) != nil {
				t.Fatal("enable failed")
			}
			applied := time.Now()
			for {
				nic, err := net.InterfaceByName(name)
				if err == nil && nic.Flags&net.FlagUp != 0 {
					ip4, ip6 := preferredInterfaces()
					if ip4 == uint32(nic.Index) && (ip6 == ip4 || v6 == 0 && ip6 == 0) {
						break
					}
				}
				if ctx.Err() != nil {
					t.Fatal("route timeout")
				}
				time.Sleep(10 * time.Millisecond)
			}
			ready := time.Now()
			t.Logf("timing %s launch_ms=%d enable_ms=%d routes_ms=%d total_ms=%d", mode,
				launched.Sub(start).Milliseconds(), applied.Sub(launched).Milliseconds(),
				ready.Sub(applied).Milliseconds(), ready.Sub(start).Milliseconds())
		})
		if t.Failed() {
			break
		}
	}
}
