package core

import (
	"context"
	"net"
	"net/netip"
	"os"
	"strconv"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

// Exercise the production path only on disposable, hosted Windows VMs.
// DNS lookups use the tunnel's synthetic range, with no user configuration.
func TestHostedReconnectTimings(t *testing.T) {
	path := os.Getenv("AUTOCLASH_TIMING_ENGINE")
	dispatch := os.Getenv("GITHUB_EVENT_NAME") == "workflow_dispatch" && os.Getenv("GITHUB_REF") == "refs/heads/main"
	experiment := os.Getenv("GITHUB_EVENT_NAME") == "push" && os.Getenv("GITHUB_REF") == "refs/heads/ci/tun-timings"
	if path == "" || os.Getenv("GITHUB_ACTIONS") != "true" || os.Getenv("AUTOCLASH_RUNNER") != "github-hosted" ||
		!(dispatch || experiment) || os.Getenv("GITHUB_REPOSITORY") != "aoeng/AutoClash" {
		t.Skip("requires a clean GitHub-hosted timing machine")
	}
	if _, err := net.InterfaceByName(WindowsTunnelDevice); err == nil {
		t.Fatal("refusing existing interface")
	}
	hold, err := strconv.Atoi(os.Getenv("AUTOCLASH_FIRST_USE_MS"))
	if err != nil || (hold != 0 && hold != 160 && hold != 4000) {
		t.Fatal("unknown first use duration")
	}
	network := "isolated"
	var generation uint64
	serviceCtx, release := WithTunnelStandby(t.Context(), func() (string, uint64) { return network, generation })
	defer release()
	owner := serviceCtx.Value(standbyKey{}).(*tunnelStandby)
	var first *adapterLease
	dir := t.TempDir()
	resolver := net.Resolver{PreferGo: true, Dial: func(ctx context.Context, network, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, network, "198.18.0.2:53")
	}}
	for i := 0; i <= 5; i++ {
		mode := "same"
		if i == 0 {
			mode = "cold"
		}
		if !t.Run(mode, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(serviceCtx, 25*time.Second)
			defer cancel()
			start := time.Now()
			p, err := Launch(ctx, path, dir, Config{Grouped: true, TunnelDevice: WindowsTunnelDevice})
			if err != nil {
				t.Fatal("launch failed")
			}
			defer func() {
				stop := time.Now()
				a := p.adapter
				if t.Failed() {
					_ = p.CloseTunnel()
					return
				}
				if p.StopTunnel() != nil || TunnelReady() {
					t.Error("disable failed")
				}
				select {
				case <-p.Done:
				default:
					t.Error("process retained")
				}
				owner.mu.Lock()
				defer owner.mu.Unlock()
				if a == nil {
					t.Fatal("no lease")
				}
				reason := a.clean()
				if a.renewed {
					t.Log("timing same renewed=1")
				}
				if a != owner.idle || reason != "" {
					t.Errorf("timing same refused=%s after=%s baseline=%t", a.refusal, reason, a.reusable)
				}
				t.Logf("timing %s cycle=%d stop_ms=%d", mode, i, time.Since(stop).Milliseconds())
			}()
			if i == 0 {
				first = p.adapter
			} else if p.adapter != first {
				t.Fatal("unexpected adapter replacement")
			}
			if p.StartTunnel(ctx) != nil || !p.TunnelHealthy() {
				t.Fatal("enable failed")
			}
			total := time.Since(start).Milliseconds()
			timing := p.StartupTiming()
			t.Logf("timing %s cycle=%d launch_ms=%d enable_ms=%d routes_ms=%d total_ms=%d", mode, i, timing.ControlMS, timing.EnableMS, timing.RouteMS, total)
			call, stop := context.WithTimeout(ctx, 3*time.Second)
			ips, err := resolver.LookupNetIP(call, "ip4", "cycle-"+strconv.Itoa(i)+".example.test")
			stop()
			if err != nil || len(ips) == 0 || !netip.MustParsePrefix("198.18.0.0/16").Contains(ips[0]) {
				t.Fatal("DNS failed")
			}
			if i == 0 {
				time.Sleep(time.Duration(hold) * time.Millisecond)
			}
		}) {
			return
		}
	}

	// Invalidate a healthy lease, stop a running engine unexpectedly and
	// check expiration separately. Always wait for actual device removal.
	removed := func(a *adapterLease) {
		t.Helper()
		until := time.Now().Add(4 * time.Second)
		for time.Now().Before(until) {
			v4, v6 := preferredInterfaces()
			if a.checkInterface(false) == "missing" && v4 == a.ipv4 && v6 == a.ipv6 && !TunnelReady() {
				return
			}
			time.Sleep(50 * time.Millisecond)
		}
		t.Fatal("adapter not removed")
	}
	if hold == 0 {
		time.Sleep(standbyLifetime + 100*time.Millisecond)
		removed(first)
		t.Log("timing same expired=1")
		return
	}
	if hold == 160 {
		network = "changed"
	} else {
		generation++
	}
	p, err := Launch(serviceCtx, path, dir, Config{Grouped: true, TunnelDevice: WindowsTunnelDevice})
	if err != nil {
		t.Fatal("launch failed")
	}
	defer func() {
		if p != nil {
			_ = p.CloseTunnel()
		}
	}()
	if p.adapter == nil || p.adapter == first || first.handle != 0 || p.StartTunnel(serviceCtx) != nil || !p.TunnelHealthy() {
		t.Fatal("stale lease")
	}
	last := p.adapter
	if windows.TerminateJobObject(p.job, 1) != nil {
		t.Fatal("termination failed")
	}
	<-p.Done
	if p.StopTunnel() != nil {
		t.Fatal("disable failed")
	}
	p = nil
	removed(last)
	t.Log("timing same invalidated=1 crash=1")
}
