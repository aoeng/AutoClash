package core

import (
	"context"
	"net"
	"net/netip"
	"os"
	"slices"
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
	scenario := os.Getenv("AUTOCLASH_TIMING_CASE")
	network := "isolated"
	var generation uint64
	serviceCtx, release := WithTunnelStandby(t.Context(), func() (string, uint64) { return network, generation })
	defer release()
	owner := serviceCtx.Value(standbyKey{}).(*tunnelStandby)
	dir := t.TempDir()
	resolver := net.Resolver{PreferGo: true, Dial: func(ctx context.Context, network, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, network, "198.18.0.2:53")
	}}
	instances := make(map[*adapterLease]string)
	capture := func(a *adapterLease) {
		t.Helper()
		set, err := presentNetworkDevices()
		if err != nil {
			t.Fatal("cannot query PnP")
		}
		defer set.Close()
		_, instance := a.findDevice(set)
		if instance == "" {
			t.Fatal("cannot identify PnP device")
		}
		instances[a] = instance
	}
	removed := func(a *adapterLease) {
		t.Helper()
		until := time.Now().Add(4 * time.Second)
		for time.Now().Before(until) {
			v4, v6 := preferredInterfaces()
			if a.checkInterface(false) == "missing" && v4 == a.ipv4 && v6 == a.ipv6 && !TunnelReady() && deviceRemoved(instances[a]) {
				return
			}
			time.Sleep(50 * time.Millisecond)
		}
		v4, v6 := preferredInterfaces()
		a.diagTable("residue")
		t.Logf("timing idle nic=%s exit_gone=%t v4=%t v6=%t route=%t", a.checkInterface(false), deviceRemoved(instances[a]), v4 == a.ipv4, v6 == a.ipv6, TunnelReady())
		t.Fatal("adapter not removed")
	}
	checkIdle := func(a *adapterLease) {
		t.Helper()
		owner.mu.Lock()
		defer owner.mu.Unlock()
		if reason := a.clean(); a != owner.idle || reason != "" || TunnelReady() {
			t.Fatalf("timing same refused=%s after=%s baseline=%t", a.refusal, reason, a.reusable)
		}
	}

	// Include scheduling time but record any preparation that happened
	// before the connect request separately. Every cycle starts a new engine.
	cycle := func(mode string, i int, want *adapterLease, hold time.Duration) (*adapterLease, int64) {
		t.Helper()
		ctx, cancel := context.WithTimeout(serviceCtx, 25*time.Second)
		defer cancel()
		start := time.Now()
		var finish func()
		if mode != "cold" && mode != "same" {
			finish = PrepareTunnel(ctx, path)
		}
		p, err := Launch(ctx, path, dir, Config{Grouped: true, TunnelDevice: WindowsTunnelDevice})
		if finish != nil {
			finish()
		}
		if err != nil {
			t.Fatal("launch failed")
		}
		a := p.adapter
		closed := false
		defer func() {
			if !closed {
				_ = p.CloseTunnel()
			}
		}()
		if a == nil || want != nil && a != want {
			t.Fatal("missing lease or unexpected replacement")
		}
		if p.StartTunnel(ctx) != nil || !p.TunnelHealthy() {
			t.Fatal("enable failed")
		}
		total := time.Since(start).Milliseconds()
		timing := p.StartupTiming()
		if mode != "rapid" || i == 1 || i%20 == 0 {
			t.Logf("timing %s cycle=%d launch_ms=%d enable_ms=%d routes_ms=%d total_ms=%d", mode, i, timing.ControlMS, timing.EnableMS, timing.RouteMS, total)
		}
		call, stop := context.WithTimeout(ctx, 3*time.Second)
		ips, err := resolver.LookupNetIP(call, "ip4", "cycle-"+strconv.Itoa(i)+".example.test")
		stop()
		if err != nil || len(ips) == 0 || !netip.MustParsePrefix("198.18.0.0/16").Contains(ips[0]) {
			t.Fatal("DNS failed")
		}
		if instances[a] == "" {
			capture(a)
		}
		time.Sleep(hold)
		stopping := time.Now()
		if mode == "parallel" {
			err = p.CloseTunnel()
		} else {
			err = p.StopTunnel()
		}
		closed = true
		if err != nil || TunnelReady() {
			t.Fatal("disable failed")
		}
		select {
		case <-p.Done:
		default:
			t.Fatal("process retained")
		}
		if mode == "parallel" {
			removed(a)
		} else {
			checkIdle(a)
		}
		if mode != "rapid" || i == 1 || i%20 == 0 {
			t.Logf("timing %s cycle=%d stop_ms=%d", mode, i, time.Since(stopping).Milliseconds())
		}
		return a, total
	}

	switch scenario {
	case "fresh":
		// Ten fresh adapter creations on one machine, not ten VM boots.
		var samples []int64
		for i := 1; i <= 10; i++ {
			_, elapsed := cycle("parallel", i, nil, 0)
			samples = append(samples, elapsed)
		}
		timingSummary(t, scenario, samples)
		return
	case "rapid", "idle1", "idle5", "idle10", "idle30":
		clientCtx, exit := context.WithCancel(serviceCtx)
		done := make(chan struct{})
		warming := time.Now()
		go func() {
			defer close(done)
			MaintainTunnelStandby(clientCtx, path)
		}()
		defer exit()
		var initial *adapterLease
		for initial == nil {
			owner.mu.Lock()
			initial = owner.idle
			owner.mu.Unlock()
			if initial != nil {
				break
			}
			if time.Since(warming) > 20*time.Second {
				t.Fatal("preparation timed out")
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Logf("timing prepared warmup_ms=%d", time.Since(warming).Milliseconds())
		checkIdle(initial)
		if os.Getenv("AUTOCLASH_VARIANT") != "idle_bare" {
			cycle("prepared", 0, initial, 0)
		} else {
			capture(initial)
		}
		if scenario == "rapid" {
			var samples []int64
			for i := 1; i <= 100; i++ {
				_, elapsed := cycle("rapid", i, initial, 0)
				samples = append(samples, elapsed)
			}
			timingSummary(t, scenario, samples)
		} else {
			minutes, _ := strconv.Atoi(scenario[len("idle"):])
			started := time.Now()
			until := started.Add(time.Duration(minutes) * time.Minute)
			for time.Now().Before(until) {
				time.Sleep(min(10*time.Second, time.Until(until)))
				checkIdle(initial)
			}
			t.Logf("timing idle wait_ms=%d", time.Since(started).Milliseconds())
			if s := os.Getenv("AUTOCLASH_VARIANT"); s != "idle_nocycle" && s != "idle_bare" {
				cycle("idle", 1, initial, 0)
			}
		}
		exit()
		select {
		case <-done:
		case <-time.After(8 * time.Second):
			t.Fatal("resident cleanup timed out")
		}
		if !deviceRemoved(instances[initial]) || TunnelReady() {
			t.Fatal("not removed")
		}
		initial.diagTable("complete")
		v4, v6 := preferredInterfaces()
		if v4 != initial.ipv4 || v6 != initial.ipv6 {
			t.Fatal("uplink")
		}
		if initial.checkInterface(false) != "missing" {
			id := windows.MibIfRow2{InterfaceLuid: initial.luid}
			if windows.GetIfEntry2Ex(0, &id) != nil || id.InterfaceGuid != initial.guid || id.AdminStatus != 2 || id.OperStatus != windows.IfOperStatusDown || initial.detached() != "" {
				t.Fatal("bad residual identity")
			}
			isolatedIndex = int(id.InterfaceIndex)
			t.Logf("timing idle checking_stale=1")
		}
		again, _ := cycle("parallel", 2, nil, 0)
		t.Logf("timing idle repeated=1 fresh_luid=%t original_status=%s", again.luid != initial.luid, initial.checkInterface(false))
		removed(initial)
		t.Log("timing prepared exit_clean=1")
		return
	}

	// Original non-resident comparisons: expiry, network change, wake
	// generation change and crash cleanup under real Wintun sessions.
	hold, err := strconv.Atoi(scenario)
	if err != nil || (hold != 0 && hold != 160 && hold != 4000) {
		t.Fatal("unknown first use duration")
	}
	first, _ := cycle("cold", 0, nil, time.Duration(hold)*time.Millisecond)
	for i := 1; i <= 5; i++ {
		cycle("same", i, first, 0)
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
	capture(last)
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

func timingSummary(t *testing.T, scenario string, samples []int64) {
	t.Helper()
	slices.Sort(samples)
	n := len(samples)
	median := (samples[(n-1)/2] + samples[n/2]) / 2
	t.Logf("timing summary case=%s count=%d median_ms=%d p95_ms=%d max_ms=%d", scenario, n, median, samples[(95*n-1)/100], samples[n-1])
}
