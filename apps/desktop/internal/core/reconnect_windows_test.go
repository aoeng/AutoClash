package core

import (
	"context"
	"fmt"
	"golang.org/x/sys/windows/registry"
	"net"
	"net/netip"
	"os"
	"slices"
	"strconv"
	"strings"
	"syscall"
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
	removed := func(a *adapterLease) {
		t.Helper()
		end := time.Now().Add(20 * time.Second)
		start := time.Now()
		last := ""
		for time.Now().Before(end) {
			v4, v6 := preferredInterfaces()
			reason := a.checkInterface(false)
			status := fmt.Sprintf("nic=%s v4=%t v6=%t ready=%t handle_zero=%t", reason, v4 == a.ipv4, v6 == a.ipv6, TunnelReady(), a.handle == 0)
			if status != last {
				t.Logf("timing idle checked_ms=%d %s", time.Since(start).Milliseconds(), status)
				last = status
			}
			if reason == "missing" && v4 == a.ipv4 && v6 == a.ipv6 && !TunnelReady() {
				return
			}
			time.Sleep(100 * time.Millisecond)
		}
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
	case "rapid", "idle1", "idle3", "idle5", "idle10", "idle12", "idle30":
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
		cycle("prepared", 0, initial, 0)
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
			cycle("idle", 1, initial, 0)
		}
		kind := os.Getenv("AUTOCLASH_VARIANT")
		owner.driver.NewProc("WintunSetLogger").Call(windows.NewCallback(func(level, stamp uintptr, msg *uint16) uintptr {
			var n uint32
			raw := windows.UTF16PtrToString(msg)
			if idx := strings.LastIndex(raw, "0x"); idx >= 0 {
				fmt.Sscanf(raw[idx:], "0x%x", &n)
			}
			fmt.Printf("timing idle loglevel=%d remove=%t code=%x\n", level, strings.Contains(strings.ToLower(raw), "remove"), n)
			return 0
		}))
		owner.mu.Lock()
		hostedDevice(initial, kind == "idle_disable", false)
		owner.mu.Unlock()
		dispose := time.Now()
		exit()
		select {
		case <-done:
		case <-time.After(30 * time.Second):
			t.Fatal("resident cleanup timed out")
		}
		t.Logf("timing idle disposal_ms=%d", time.Since(dispose).Milliseconds())
		hostedDevice(initial, false, kind == "idle_retry")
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

func hostedDevice(a *adapterLease, disable, remove bool) {
	guid, err := windows.GUIDFromString("{4d36e972-e325-11ce-bfc1-08002be10318}")
	if err != nil {
		return
	}
	set, err := windows.SetupDiGetClassDevsEx(&guid, "", 0, windows.DIGCF_PRESENT, 0, "")
	if err != nil {
		fmt.Println("timing idle devices_error=1")
		return
	}
	defer set.Close()
	count := 0
	for i := 0; ; i++ {
		d, err := set.EnumDeviceInfo(i)
		if err != nil {
			break
		}
		id, _ := set.DeviceInstanceID(d)
		if !strings.HasPrefix(strings.ToLower(id), "swd\\wintun\\") {
			continue
		}
		count++
		key, err := set.OpenDevRegKey(d, windows.DICS_FLAG_GLOBAL, 0, windows.DIREG_DRV, registry.QUERY_VALUE)
		if err != nil {
			fmt.Println("timing idle key_error=1")
			continue
		}
		s, _, err := registry.Key(key).GetStringValue("NetCfgInstanceId")
		registry.Key(key).Close()
		if err != nil || s == "" || !strings.EqualFold(a.trialID, s) {
			fmt.Println("timing idle guid_match=0")
			continue
		}
		var state, problem uint32
		err = windows.CM_Get_DevNode_Status(&state, &problem, d.DevInst, 0)
		fmt.Printf("timing idle status=%x problem=%d ok=%t\n", state, problem, err == nil)
		if !disable && !remove || a.clean() != "" {
			continue
		}
		if disable {
			p := windows.PropChangeParams{ClassInstallHeader: *windows.MakeClassInstallHeader(windows.DIF_PROPERTYCHANGE), StateChange: windows.DICS_DISABLE, Scope: windows.DICS_FLAG_GLOBAL}
			err = set.SetClassInstallParams(d, &p.ClassInstallHeader, uint32(unsafe.Sizeof(p)))
			if err == nil {
				err = set.CallClassInstaller(windows.DIF_PROPERTYCHANGE, d)
			}
		} else {
			p := windows.RemoveDeviceParams{ClassInstallHeader: *windows.MakeClassInstallHeader(windows.DIF_REMOVE), Scope: windows.DI_REMOVEDEVICE_GLOBAL}
			err = set.SetClassInstallParams(d, &p.ClassInstallHeader, uint32(unsafe.Sizeof(p)))
			if err == nil {
				err = set.CallClassInstaller(windows.DIF_REMOVE, d)
			}
		}
		flags := uint32(0)
		if o, _ := set.DeviceInstallParams(d); o != nil {
			flags = uint32(o.Flags)
		}
		errno, _ := err.(syscall.Errno)
		fmt.Printf("timing idle disable=%t remove=%t ok=%t err=%x flags=%x\n", disable, remove, err == nil, uint32(errno), flags)
	}
	fmt.Printf("timing idle wintun_count=%d\n", count)
}
