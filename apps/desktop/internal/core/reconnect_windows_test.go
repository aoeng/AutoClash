package core

import (
	"context"
	"crypto/md5"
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
	experimentMode := os.Getenv("AUTOCLASH_TEST_MODE")
	var retained *Process
	defer func() {
		if retained != nil {
			retained.Close()
		}
	}()
	if experimentMode == "raw" || experimentMode == "session" {
		driverCycles(t, path, experimentMode == "session")
		return
	}
	hold := 160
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
			ctx, cancel := context.WithTimeout(t.Context(), 25*time.Second)
			defer cancel()
			start := time.Now()
			p := retained
			if p == nil {
				var err error
				p, err = Launch(ctx, path, dir, Config{Grouped: true, TunnelDevice: WindowsTunnelDevice})
				if err != nil {
					t.Fatal("launch failed")
				}
				if experimentMode == "reuse" {
					retained = p
				}
			}
			defer func() {
				stop := time.Now()
				var err error
				if retained != nil {
					err = p.SetTunnel(ctx, false)
				} else {
					err = p.CloseTunnel()
				}
				if err != nil || TunnelReady() {
					t.Error("disable failed")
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
		if experimentMode == "after" {
			driverCycles(t, path, true)
			return
		}
	}
}

func driverCycles(t *testing.T, path string, activate bool) {
	dll := windows.NewLazyDLL(filepath.Join(filepath.Dir(path), "wintun.dll"))
	n, _ := windows.UTF16PtrFromString(WindowsTunnelDevice)
	kind, _ := windows.UTF16PtrFromString("Meta")
	guid := md5.Sum([]byte("wintun" + WindowsTunnelDevice))
	before4, before6 := preferredInterfaces()
	for i := 0; i < 6; i++ {
		start := time.Now()
		h, _, e := dll.NewProc("WintunCreateAdapter").Call(uintptr(unsafe.Pointer(n)), uintptr(unsafe.Pointer(kind)), uintptr(unsafe.Pointer(&guid[0])))
		if h == 0 {
			t.Fatal("create failed", e)
		}
		created := time.Now()
		var session uintptr
		if activate {
			session, _, _ = dll.NewProc("WintunStartSession").Call(h, 0x800000)
		}
		enabled := time.Now()
		time.Sleep(160 * time.Millisecond)
		stop := time.Now()
		if session != 0 {
			dll.NewProc("WintunEndSession").Call(session)
		}
		ended := time.Now()
		dll.NewProc("WintunCloseAdapter").Call(h)
		t.Logf("timing same cycle=%d create_ms=%d session_ms=%d end_ms=%d close_ms=%d total_ms=%d", i, created.Sub(start).Milliseconds(), enabled.Sub(created).Milliseconds(), ended.Sub(stop).Milliseconds(), time.Since(ended).Milliseconds(), enabled.Sub(start).Milliseconds())
		x, y := preferredInterfaces()
		if x != before4 || y != before6 || activate && session == 0 {
			t.Fatal("invalid control")
		}
	}
}
