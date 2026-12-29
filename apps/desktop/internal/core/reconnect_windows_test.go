package core

import (
	"context"
	"golang.org/x/sys/windows"
	"net"
	"os"
	"strings"
	"testing"
	"time"
	"unsafe"
)

// Explicitly gated: changes the routes of a disposable hosted VM. No service,
// user configuration, external downloads or test traffic while TUN is active.
func TestHostedReconnectTimings(t *testing.T) {
	path := os.Getenv("AUTOCLASH_TIMING_ENGINE")
	dispatch := os.Getenv("GITHUB_EVENT_NAME") == "workflow_dispatch" && os.Getenv("GITHUB_REF") == "refs/heads/main"
	experiment := os.Getenv("GITHUB_EVENT_NAME") == "push" && os.Getenv("GITHUB_REF") == "refs/heads/ci/tun-timings"
	if path == "" || os.Getenv("GITHUB_ACTIONS") != "true" || os.Getenv("AUTOCLASH_RUNNER") != "github-hosted" ||
		!(dispatch || experiment) || os.Getenv("GITHUB_REPOSITORY") != "aoeng/AutoClash" {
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
	first := os.Getenv("AUTOCLASH_FIRST_RECONNECT")
	devices := []string{a, a, a, a, a, a}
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
			toggle := p.SetTunnel
			defer func() {
				stop := time.Now()
				if i == 0 && strings.HasPrefix(first, "down") && TunnelReady() {
					nic, e := net.InterfaceByName(WindowsTunnelDevice)
					if e != nil || nic.Name != WindowsTunnelDevice || nic.Flags&net.FlagUp == 0 {
						t.Error("adapter missing")
					} else {
						row := windows.MibIfRow{Index: uint32(nic.Index)}
						if windows.GetIfEntry(&row) != nil || row.Type != 53 || row.AdminStatus != 1 {
							t.Errorf("timing cold unsupported_type=%d", row.Type)
						} else {
							set := windows.NewLazySystemDLL("iphlpapi.dll").NewProc("SetIfEntry")
							row.AdminStatus = 2
							code, _, _ := set.Call(uintptr(unsafe.Pointer(&row)))
							t.Logf("timing cold down_code=%d", code)
							if code != 0 {
								t.Error("down failed")
							}
							if first == "downwait_dns" {
								time.Sleep(150 * time.Millisecond)
							}
							if first == "downup_dns" {
								row.AdminStatus = 1
								code, _, _ = set.Call(uintptr(unsafe.Pointer(&row)))
								if code != 0 {
									t.Error("up failed")
								}
							}
						}
					}
				}
				if toggle(ctx, false) != nil {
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
				if TunnelReady() {
					t.Error("prior routes still active")
				}
				t.Logf("timing %s stop_ms=%d", mode, time.Since(stop).Milliseconds())
			}()
			done := make(chan error, 1)
			go func() { done <- toggle(ctx, true) }()
			seen, up, v4, v6set, routed := int64(-1), int64(-1), int64(-1), int64(-1), int64(-1)
			var applied time.Time
			for applied.IsZero() {
				select {
				case err := <-done:
					applied = time.Now()
					if err != nil {
						t.Fatal("enable failed")
					}
				case <-time.After(10 * time.Millisecond):
				}
				elapsed := time.Since(launched).Milliseconds()
				nic, err := net.InterfaceByName(name)
				if err != nil {
					continue
				}
				if seen < 0 {
					seen = elapsed
				}
				if nic.Flags&net.FlagUp != 0 && up < 0 {
					up = elapsed
				}
				addrs, _ := nic.Addrs()
				for _, a := range addrs {
					if ip, _, e := net.ParseCIDR(a.String()); e == nil && ip.IsGlobalUnicast() {
						if ip.To4() != nil && v4 < 0 {
							v4 = elapsed
						}
						if ip.To4() == nil && v6set < 0 {
							v6set = elapsed
						}
					}
				}
				if ip, _ := preferredInterfaces(); ip == uint32(nic.Index) && routed < 0 {
					routed = elapsed
				}
			}
			t.Logf("timing %s seen_ms=%d up_ms=%d v4_ms=%d v6_ms=%d routed_ms=%d", mode, seen, up, v4, v6set, routed)
			for {
				nic, err := net.InterfaceByName(name)
				if err == nil && nic.Flags&net.FlagUp != 0 {
					ip4, ip6 := preferredInterfaces()
					if ip4 == uint32(nic.Index) && (ip6 == ip4 || v6 == 0 && ip6 == 0) {
						break
					}
				}
				select {
				case err := <-p.tunErrors:
					t.Fatal(err)
				default:
				}
				if ctx.Err() != nil {
					t.Fatal("route timeout")
				}
				time.Sleep(10 * time.Millisecond)
			}
			ready := time.Now()
			if i == 0 && strings.HasSuffix(first, "dns") {
				resolver := net.Resolver{PreferGo: true, Dial: func(ctx context.Context, network, _ string) (net.Conn, error) {
					return (&net.Dialer{}).DialContext(ctx, network, "198.18.0.2:53")
				}}
				call, stop := context.WithTimeout(ctx, 3*time.Second)
				_, err := resolver.LookupNetIP(call, "ip4", "example.com")
				stop()
				if err != nil {
					t.Fatal("DNS failed")
				}
				if first != "fast_dns" {
					time.Sleep(160 * time.Millisecond)
				}
				if strings.HasPrefix(first, "hold") {
					time.Sleep(4 * time.Second)
				}
			}
			t.Logf("timing %s launch_ms=%d enable_ms=%d routes_ms=%d total_ms=%d", mode,
				launched.Sub(start).Milliseconds(), applied.Sub(launched).Milliseconds(),
				ready.Sub(applied).Milliseconds(), ready.Sub(start).Milliseconds())
		})
		if t.Failed() {
			break
		}
	}
}
