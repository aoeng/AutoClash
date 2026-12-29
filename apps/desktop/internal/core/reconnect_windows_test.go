package core

import (
	"context"
	"net"
	"net/netip"
	"os"
	"strconv"
	"testing"
	"time"
	"unsafe"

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
	diagnose := func(stage string, a *adapterLease) {
		if a == nil {
			return
		}
		t.Logf("timing same stage=%s refusal=%s nic=%s", stage, a.clean(), a.checkInterface())
		var ips *windows.MibUnicastIpAddressTable
		if windows.GetUnicastIpAddressTable(windows.AF_UNSPEC, &ips) == nil {
			defer windows.FreeMibTable(unsafe.Pointer(ips))
			for _, r := range unsafe.Slice(&ips.Table[0], ips.NumEntries) {
				if r.InterfaceLuid == a.luid {
					t.Logf("timing same address_family=%d autolink=%t origin=%d suffix=%d", r.Address.Family, net.IP(r.Address.Addr[:]).IsLinkLocalUnicast(), r.PrefixOrigin, r.SuffixOrigin)
				}
			}
		}
		b := make([]byte, 65536)
		size := uint32(len(b))
		first := (*windows.IpAdapterAddresses)(unsafe.Pointer(&b[0]))
		if windows.GetAdaptersAddresses(windows.AF_UNSPEC, windows.GAA_FLAG_INCLUDE_ALL_INTERFACES, 0, first, &size) == nil {
			for d := first; d != nil; d = d.Next {
				if d.Luid != a.luid {
					continue
				}
				t.Logf("timing same type=%d oper=%d", d.IfType, d.OperStatus)
				for n := d.FirstDnsServerAddress; n != nil; n = n.Next {
					ip := n.Address.IP()
					t.Logf("timing same dns_is_v4=%t site_local=%t", ip.To4() != nil, len(ip) == 16 && ip[0] == 0xfe && ip[1] == 0xc0)
				}
			}
		}
		var routes *windows.MibIpForwardTable2
		if windows.GetIpForwardTable2(windows.AF_UNSPEC, &routes) == nil {
			defer windows.FreeMibTable(unsafe.Pointer(routes))
			for _, r := range routes.Rows() {
				if r.InterfaceLuid == a.luid {
					t.Logf("timing same prefix=%d protocol=%d", r.DestinationPrefix.PrefixLength, r.Protocol)
				}
			}
		}
	}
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
				if i == 0 {
					if p.SetTunnel(ctx, false) != nil {
						t.Error("disable failed")
					}
					diagnose("stopped", a)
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
				if a != owner.idle || reason != "" {
					t.Errorf("timing same refused=%s", reason)
				}
				t.Logf("timing %s cycle=%d stop_ms=%d", mode, i, time.Since(stop).Milliseconds())
			}()
			if i == 0 {
				first = p.adapter
				diagnose("created", first)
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
	removed := func() {
		t.Helper()
		until := time.Now().Add(4 * time.Second)
		for time.Now().Before(until) {
			if _, err := net.InterfaceByName(WindowsTunnelDevice); err != nil && !TunnelReady() {
				return
			}
			time.Sleep(50 * time.Millisecond)
		}
		t.Fatal("adapter not removed")
	}
	if hold == 0 {
		time.Sleep(standbyLifetime + 100*time.Millisecond)
		removed()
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
	if windows.TerminateJobObject(p.job, 1) != nil {
		t.Fatal("termination failed")
	}
	<-p.Done
	if p.StopTunnel() != nil {
		t.Fatal("disable failed")
	}
	p = nil
	removed()
	t.Log("timing same invalidated=1 crash=1")
}
