package core

import (
	"context"
	"golang.org/x/sys/windows"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"
	"unsafe"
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
	dir := t.TempDir()
	if hold != 0 {
		dll := windows.NewLazyDLL(filepath.Join(filepath.Dir(path), "wintun.dll"))
		n, _ := windows.UTF16PtrFromString(WindowsTunnelDevice)
		kind, _ := windows.UTF16PtrFromString("AutoClash")
		h, _, _ := dll.NewProc("WintunCreateAdapter").Call(uintptr(unsafe.Pointer(n)), uintptr(unsafe.Pointer(kind)), 0)
		if h == 0 {
			t.Fatal("create failed")
		}
		defer dll.NewProc("WintunCloseAdapter").Call(h)
		var luid uint64
		dll.NewProc("WintunGetAdapterLUID").Call(h, uintptr(unsafe.Pointer(&luid)))
		t.Setenv("AUTOCLASH_WINTUN_LUID", strconv.FormatUint(luid, 10))
	}
	resolver := net.Resolver{PreferGo: true, Dial: func(ctx context.Context, network, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, network, "198.18.0.2:53")
	}}
	for i := 0; i <= 5; i++ {
		mode := "same"
		if i == 0 {
			mode = "cold"
		}
		if !t.Run(mode, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 25*time.Second)
			defer cancel()
			start := time.Now()
			p, err := Launch(ctx, path, dir, Config{Grouped: true, TunnelDevice: WindowsTunnelDevice})
			if err != nil {
				t.Fatal("launch failed")
			}
			defer func() {
				stop := time.Now()
				if p.CloseTunnel() != nil || TunnelReady() {
					t.Error("disable failed")
				}
				if hold != 0 {
					a, err := net.InterfaceByName(WindowsTunnelDevice)
					if err != nil {
						t.Fatal("missing adapter")
					}
					ips, _ := a.Addrs()
					t.Logf("timing %s ips=%d flags=%d", mode, len(ips), a.Flags)
				}
				t.Logf("timing %s cycle=%d stop_ms=%d", mode, i, time.Since(stop).Milliseconds())
			}()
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
			break
		}
	}
}
