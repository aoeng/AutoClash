package main

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
	"unsafe"

	"autoclash/apps/desktop/internal/catalog"
	"autoclash/apps/desktop/internal/core"
	"autoclash/apps/desktop/internal/routing"

	"golang.org/x/sys/windows"
)

// This opt-in test enables the installed service and changes Windows routes.
func TestInstalledTunServiceSmoke(t *testing.T) {
	if os.Getenv("AUTOCLASH_SMOKE_TUN") != "1" {
		t.Skip("set AUTOCLASH_SMOKE_TUN=1 to exercise the installed Windows service")
	}
	soak := time.Duration(0)
	if raw := os.Getenv("AUTOCLASH_SOAK_MINUTES"); raw != "" {
		minutes, err := strconv.Atoi(raw)
		if err != nil || minutes < 10 || minutes > 180 || os.Getenv("GITHUB_ACTIONS") != "true" {
			t.Fatal("invalid cloud soak duration")
		}
		soak = time.Duration(minutes) * time.Minute
	}
	ctx, cancel := context.WithTimeout(context.Background(), 85*time.Second+soak)
	defer cancel()
	connection, err := connectService(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer connection.Close()
	_ = connection.SetDeadline(time.Now().Add(85*time.Second + soak))
	encoder, decoder := json.NewEncoder(connection), json.NewDecoder(connection)
	frames := make(chan state, 4)
	go func() {
		defer close(frames)
		for {
			var next state
			if decoder.Decode(&next) != nil {
				return
			}
			select {
			case frames <- next:
			case <-ctx.Done():
				return
			}
		}
	}()
	recovering := false
	send := func(action string) {
		t.Helper()
		request := command{Action: action, QuickStart: action == "start"}
		if request.QuickStart {
			request.Recovering = recovering
			request.GroupRules = []domainRule{{
				Process: "autoclash-fixture.exe", Domain: "example.com", Kind: "subtree",
				Network: "udp", Port: 27015, Group: routing.GroupGame,
			}}
		}
		if err := encoder.Encode(request); err != nil {
			t.Fatal(err)
		}
	}
	read := func(wanted string) state {
		t.Helper()
		for {
			snapshot, ok := <-frames
			if !ok {
				t.Fatal("service disconnected before expected state")
			}
			if snapshot.State == wanted {
				return snapshot
			}
			if snapshot.State == "failed" || snapshot.State == "stopped" {
				t.Fatalf("expected %s, got %s: %s", wanted, snapshot.State, snapshot.Message)
			}
		}
	}
	read("stopped")
	readReady := func(label string) state {
		t.Helper()
		s := read("direct")
		timing := s.TunnelStartup
		if timing == nil || timing.ControlMS < 0 || timing.EnableMS < 0 || timing.RouteMS < 0 {
			t.Fatal("invalid service startup timing")
		}
		t.Logf("metric %s_control_ms %d", label, timing.ControlMS)
		t.Logf("metric %s_enable_ms %d", label, timing.EnableMS)
		t.Logf("metric %s_routes_ms %d", label, timing.RouteMS)
		return s
	}
	originalNetwork := networkID()
	started := time.Now()
	send("start")
	read("connecting")
	if snapshot := readReady("tun_ready"); !snapshot.Tunnel || !snapshot.Grouped || !core.TunnelReady() {
		t.Fatal("Windows must route traffic through the grouped TUN interface")
	}
	t.Log("Windows selected AutoClash TUN with a compound application rule loaded")
	recordTunnelTiming(t, "tun_ready", started)
	device, err := net.InterfaceByName(core.WindowsTunnelDevice)
	if err != nil {
		t.Fatal("missing active interface")
	}
	checkIdle := func() {
		t.Helper()
		if os.Getenv("AUTOCLASH_RUNNER") != "github-hosted" {
			return
		}
		idle, err := net.InterfaceByName(core.WindowsTunnelDevice)
		if err != nil || idle.Index != device.Index || idle.Flags&net.FlagUp != 0 || originalNetwork == "" || networkID() != originalNetwork {
			t.Fatal("expected a down adapter and unchanged physical uplink")
		}
		addresses, err := idle.Addrs()
		if err != nil {
			t.Fatal("cannot inspect idle adapter")
		}
		for _, addr := range addresses {
			ip, _, err := net.ParseCIDR(addr.String())
			if err != nil || ip.To4() != nil || !ip.IsLinkLocalUnicast() {
				t.Fatal("tunnel address retained")
			}
		}
	}
	resolver := net.Resolver{
		PreferGo: true,
		Dial: func(ctx context.Context, network, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, network, "198.18.0.2:53")
		},
	}
	dnsContext, stopDNS := context.WithTimeout(ctx, 4*time.Second)
	addresses, err := resolver.LookupNetIP(dnsContext, "ip4", "example.com")
	stopDNS()
	if err != nil || len(addresses) == 0 || !netip.MustParsePrefix("198.18.0.0/16").Contains(addresses[0]) {
		t.Errorf("DNS via the TUN did not return a fake address: %v", err)
	} else {
		t.Log("DNS query returned a Mihomo fake IP through the TUN adapter")
	}
	if first := os.Getenv("AUTOCLASH_SMOKE_TUN_URL"); first != "" {
		transport := &http.Transport{DialContext: (&net.Dialer{Timeout: 5 * time.Second}).DialContext}
		client := &http.Client{Transport: transport, Timeout: 9 * time.Second}
		requested := time.Now()
		response, err := client.Get(first)
		if err != nil {
			t.Errorf("HTTPS through active system routes: %v", err)
		} else {
			_ = response.Body.Close()
			if response.StatusCode < 200 || response.StatusCode >= 300 {
				t.Errorf("HTTPS through active routes returned HTTP %d", response.StatusCode)
			} else {
				t.Logf("metric tun_https_headers_ms %d", time.Since(requested).Milliseconds())
			}
		}
		transport.CloseIdleConnections()
	}
	if soak > 0 {
		// Drain state frames continuously. A stalled reader must not look like
		// a service failure. Keep using this decoder for the final stop.
		soakTunnel(t, ctx, &resolver, frames, soak)
	}
	stopping := time.Now()
	send("stop")
	if snapshot := read("stopped"); snapshot.Tunnel || core.TunnelReady() {
		t.Fatal("Windows still prefers the TUN after stop")
	}
	t.Log("TUN stopped and system routes released")
	t.Logf("metric tun_stop_ms %d", time.Since(stopping).Milliseconds())
	checkIdle()
	started = time.Now()
	send("start")
	read("connecting")
	if snapshot := readReady("tun_reconnect"); !snapshot.Tunnel || !snapshot.Grouped || !core.TunnelReady() {
		t.Fatal("warm reconnect did not activate TUN")
	}
	recordTunnelTiming(t, "tun_reconnect", started)
	checkDNS := func(i int) {
		t.Helper()
		probe, stop := context.WithTimeout(ctx, 3*time.Second)
		defer stop()
		ips, err := resolver.LookupNetIP(probe, "ip4", "cycle-"+strconv.Itoa(i)+".example.test")
		if err != nil || len(ips) == 0 || !netip.MustParsePrefix("198.18.0.0/16").Contains(ips[0]) {
			t.Fatal("DNS failed after reconnect")
		}
	}
	checkDNS(1)
	// Separate the first reconnect from steady-state toggles. Finish with
	// the service's recovery path, including its stable uplink check.
	if os.Getenv("GITHUB_ACTIONS") == "true" {
		for i := 2; i <= 6; i++ {
			send("stop")
			if snapshot := read("stopped"); snapshot.Tunnel || core.TunnelReady() {
				t.Fatal("TUN still active between cycles")
			}
			checkIdle()
			recovering = i == 6
			label := "tun_reconnect_" + strconv.Itoa(i)
			if recovering {
				label = "tun_recovery_service"
			}
			started = time.Now()
			send("start")
			read("connecting")
			if snapshot := readReady(label); !snapshot.Tunnel || !snapshot.Grouped || !core.TunnelReady() {
				t.Fatal("repeated reconnect did not activate TUN")
			}
			recordTunnelTiming(t, label, started)
			checkDNS(i)
		}
	}
	if err := connection.Close(); err != nil {
		t.Fatal(err)
	}
	tick := time.NewTicker(100 * time.Millisecond)
	defer tick.Stop()
	for {
		interfaces, err := net.Interfaces()
		found := false
		for _, nic := range interfaces {
			if nic.Name == core.WindowsTunnelDevice {
				found = true
				break
			}
		}
		if err == nil && !found && !core.TunnelReady() {
			break
		}
		select {
		case <-ctx.Done():
			t.Fatal("TUN route still active after the client disconnected")
		case <-tick.C:
		}
	}
	t.Log("client disconnect released the TUN routes")
}

// Take one snapshot after the timed section. On hosted VMs, process creation
// separates service preparation from engine startup and route activation.
// Never infer a duration if Windows denies access or the wall clock moved.
func recordTunnelTiming(t *testing.T, label string, start time.Time) {
	t.Helper()
	ready := time.Now()
	t.Logf("metric %s_ms %d", label, ready.Sub(start).Milliseconds())
	if os.Getenv("GITHUB_ACTIONS") != "true" {
		return
	}
	parent, err := runningServicePID()
	if err != nil {
		return
	}
	snapshot, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return
	}
	defer windows.CloseHandle(snapshot)
	entry := windows.ProcessEntry32{Size: uint32(unsafe.Sizeof(windows.ProcessEntry32{}))}
	for err := windows.Process32First(snapshot, &entry); err == nil; err = windows.Process32Next(snapshot, &entry) {
		if entry.ParentProcessID != parent || !strings.EqualFold(windows.UTF16ToString(entry.ExeFile[:]), "mihomo.exe") {
			continue
		}
		process, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, entry.ProcessID)
		if err != nil {
			continue
		}
		var created, exit, kernel, user windows.Filetime
		err = windows.GetProcessTimes(process, &created, &exit, &kernel, &user)
		windows.CloseHandle(process)
		launched := time.Unix(0, created.Nanoseconds())
		if err != nil || launched.Before(start) || launched.After(ready) {
			continue
		}
		t.Logf("metric %s_before_process_ms %d", label, launched.Sub(start).Milliseconds())
		t.Logf("metric %s_process_to_routes_ms %d", label, ready.Sub(launched).Milliseconds())
		return
	}
}

func soakTunnel(t *testing.T, ctx context.Context, resolver *net.Resolver, frames <-chan state, duration time.Duration) {
	t.Helper()
	started := time.Now()
	tick := time.NewTicker(10 * time.Second)
	defer tick.Stop()
	prefix := netip.MustParsePrefix("198.18.0.0/16")
	checks := 0
	for checks < int(duration/(10*time.Second)) {
		select {
		case <-ctx.Done():
			t.Fatal("endurance timeout")
		case frame, ok := <-frames:
			if !ok || frame.State == "failed" || frame.State == "stopped" {
				t.Fatal("service session ended during endurance test")
			}
			continue
		case <-tick.C:
		}
		if !core.TunnelReady() {
			t.Fatal("tunnel route lost during endurance test")
		}
		probe, cancel := context.WithTimeout(ctx, 3*time.Second)
		answers, err := resolver.LookupNetIP(probe, "ip4", "tick-"+strconv.Itoa(checks)+".example.test")
		cancel()
		if err != nil || len(answers) == 0 || !prefix.Contains(answers[0]) {
			t.Fatal("endurance DNS check failed")
		}
		checks++
	}
	t.Logf("metric soak_seconds %d", int(time.Since(started).Seconds()))
	t.Logf("metric soak_dns_checks %d", checks)
}

// This opt-in test offers all bundled sources to the installed TUN service.
func TestInstalledTunCatalogSmoke(t *testing.T) {
	if os.Getenv("AUTOCLASH_SMOKE_CATALOG") != "1" {
		t.Skip("set AUTOCLASH_SMOKE_CATALOG=1 to test public subscription nodes over TUN")
	}
	file, err := os.Open(filepath.Join("..", "..", "..", "..", "data", "sources", "catalog.json"))
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	seed, err := catalog.Read(file)
	if err != nil {
		t.Fatal(err)
	}
	request := command{Action: "start", Rules: []domainRule{{Domain: "google.com", Kind: "subtree"}}}
	for _, item := range seed.Sources {
		request.Sources = append(request.Sources, source{ID: item.ID, URL: item.SubscriptionURL})
	}
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Minute)
	defer cancel()
	connection, err := connectService(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer connection.Close()
	deadline, _ := ctx.Deadline()
	if err := connection.SetDeadline(deadline); err != nil {
		t.Fatal(err)
	}
	encoder, decoder := json.NewEncoder(connection), json.NewDecoder(connection)
	if err := encoder.Encode(request); err != nil {
		t.Fatal(err)
	}
	var snapshot state
	lastProgress := time.Now()
	for {
		snapshot = state{}
		if err := decoder.Decode(&snapshot); err != nil {
			t.Fatal(err)
		}
		if snapshot.State == "running" || snapshot.State == "direct" || snapshot.State == "failed" {
			break
		}
		if snapshot.Message != "" && time.Since(lastProgress) >= 15*time.Second {
			t.Log(snapshot.Message)
			lastProgress = time.Now()
		}
	}
	t.Logf("%s，%d 个节点通过测速", snapshot.Message, len(snapshot.Nodes))
	if snapshot.State != "running" || !snapshot.Tunnel || snapshot.Node == nil || !core.TunnelReady() {
		t.Fatalf("cannot verify proxy egress in state %q", snapshot.State)
	}
	t.Logf("automatic selection: %s %s, %d ms", snapshot.Node.Country, snapshot.Node.City, snapshot.Node.LatencyMillis)
	resolver := &net.Resolver{
		PreferGo: true,
		Dial: func(ctx context.Context, network, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, network, "198.18.0.2:53")
		},
	}
	dialer := &net.Dialer{Timeout: 5 * time.Second}
	transport := &http.Transport{DialContext: func(ctx context.Context, _, address string) (net.Conn, error) {
		host, port, err := net.SplitHostPort(address)
		if err != nil {
			return nil, err
		}
		addresses, err := resolver.LookupNetIP(ctx, "ip4", host)
		if err != nil {
			return nil, err
		}
		if len(addresses) != 1 || !netip.MustParsePrefix("198.18.0.0/16").Contains(addresses[0]) {
			return nil, &net.DNSError{Err: "expected a Mihomo Fake-IP mapping", Name: host}
		}
		return dialer.DialContext(ctx, "tcp4", net.JoinHostPort(addresses[0].String(), port))
	}}
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport, Timeout: 15 * time.Second}
	for _, target := range []struct {
		url    string
		status int
	}{
		{"https://www.google.com/generate_204", http.StatusNoContent},
		{"https://www.iana.org/", http.StatusOK},
	} {
		response, err := client.Get(target.url)
		if err != nil {
			t.Error(err)
			continue
		}
		_ = response.Body.Close()
		if response.StatusCode != target.status {
			t.Errorf("%s returned %s, want %d", target.url, response.Status, target.status)
		} else {
			t.Logf("%s returned %s through the TUN Fake-IP mapping", target.url, response.Status)
		}
	}
}
