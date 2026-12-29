package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/netip"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"
	"unsafe"

	"autoclash/apps/desktop/internal/core"

	"golang.org/x/sys/windows"
)

func idleCloudDuration(t *testing.T) time.Duration {
	t.Helper()
	if os.Getenv("GITHUB_ACTIONS") != "true" || os.Getenv("AUTOCLASH_RUNNER") != "github-hosted" ||
		os.Getenv("GITHUB_EVENT_NAME") != "workflow_dispatch" || os.Getenv("GITHUB_REF") != "refs/heads/main" ||
		os.Getenv("GITHUB_REPOSITORY") != "aoeng/AutoClash" || os.Getenv("AUTOCLASH_IDLE_MINUTES") == "" {
		t.Skip("requires the isolated Windows standby workflow")
	}
	switch os.Getenv("AUTOCLASH_IDLE_MINUTES") {
	case "1":
		return time.Minute
	case "180":
		return 3 * time.Hour
	default:
		t.Fatal("invalid standby duration")
		return 0
	}
}

// Both the local ID and the adapter GUID must survive. Neither identifier,
// the network fingerprint nor any address is logged or written to disk.
type idleDevice struct {
	luid uint64
	guid string
}

func (id idleDevice) unbound() bool {
	guid, err := windows.GUIDFromString(id.guid)
	return err == nil && core.UnboundWindowsTunnel(id.luid, guid)
}

func readIdleDevice(t *testing.T, idle bool) idleDevice {
	t.Helper()
	size := uint32(16 << 10)
	for range 3 {
		buf := make([]byte, size)
		first := (*windows.IpAdapterAddresses)(unsafe.Pointer(&buf[0]))
		err := windows.GetAdaptersAddresses(windows.AF_UNSPEC, windows.GAA_FLAG_INCLUDE_ALL_INTERFACES, 0, first, &size)
		if err == windows.ERROR_BUFFER_OVERFLOW {
			continue
		}
		if err != nil {
			t.Fatal("adapter enumeration failed")
		}
		var result idleDevice
		for nic := first; nic != nil; nic = nic.Next {
			if windows.UTF16PtrToString(nic.FriendlyName) != core.WindowsTunnelDevice {
				continue
			}
			id := idleDevice{nic.Luid, windows.BytePtrToString(nic.AdapterName)}
			if nic.IfType != 53 || id.luid == 0 || id.guid == "" {
				t.Fatal("invalid standby identity")
			}
			if idle {
				if nic.OperStatus != windows.IfOperStatusDown {
					t.Fatal("standby adapter is active")
				}
				for dns := nic.FirstDnsServerAddress; dns != nil; dns = dns.Next {
					ip, ok := netip.AddrFromSlice(dns.Address.IP())
					if !ok || !netip.MustParsePrefix("fec0::/10").Contains(ip) {
						t.Fatal("standby retained configured DNS")
					}
				}
			}
			if result.luid != 0 {
				t.Fatal("multiple interface records")
			}
			result = id
		}
		return result
	}
	t.Fatal("adapter enumeration unstable")
	return idleDevice{}
}

func (id idleDevice) check(t *testing.T, network string) {
	t.Helper()
	if networkID() != network || readIdleDevice(t, true) != id || core.TunnelReady() {
		t.Fatal("network or standby adapter changed")
	}
	var ips *windows.MibUnicastIpAddressTable
	if windows.GetUnicastIpAddressTable(windows.AF_UNSPEC, &ips) != nil {
		t.Fatal("cannot read address table")
	}
	defer windows.FreeMibTable(unsafe.Pointer(ips))
	for _, row := range unsafe.Slice(&ips.Table[0], ips.NumEntries) {
		if row.InterfaceLuid != id.luid {
			continue
		}
		if row.PrefixOrigin != windows.IpPrefixOriginWellKnown || row.SuffixOrigin != windows.IpSuffixOriginLinkLayerAddress {
			t.Fatal("standby retained a configured address")
		}
		switch row.Address.Family {
		case windows.AF_INET:
			v4 := (*windows.RawSockaddrInet4)(unsafe.Pointer(&row.Address))
			if v4.Addr[0] != 169 || v4.Addr[1] != 254 || row.OnLinkPrefixLength != 16 {
				t.Fatal("unexpected standby IPv4 address")
			}
		case windows.AF_INET6:
			if !netip.AddrFrom16(row.Address.Addr).IsLinkLocalUnicast() {
				t.Fatal("unexpected standby IPv6 address")
			}
		default:
			t.Fatal("unexpected standby address family")
		}
	}
	var routes *windows.MibIpForwardTable2
	if windows.GetIpForwardTable2(windows.AF_UNSPEC, &routes) != nil {
		t.Fatal("cannot read route table")
	}
	defer windows.FreeMibTable(unsafe.Pointer(routes))
	for _, row := range routes.Rows() {
		if row.InterfaceLuid == id.luid && row.Protocol != windows.MIB_IPPROTO_LOCAL {
			t.Fatal("standby retained a nonlocal route")
		}
	}
}

// Open a new command connection for each activation. The UI owns the only
// standby signal; the test closes every service command pipe while idle.
func (id idleDevice) cycle(t *testing.T, label string) {
	t.Helper()
	conn, _ := serviceConnection()
	if conn == nil {
		t.Fatal("cannot connect to the installed service")
	}
	defer conn.Close()
	if conn.SetDeadline(time.Now().Add(40*time.Second)) != nil {
		t.Fatal("cannot set service deadline")
	}
	in, out := json.NewDecoder(conn), json.NewEncoder(conn)
	read := func(want string) state {
		t.Helper()
		for {
			var s state
			if in.Decode(&s) != nil || s.State == "failed" || s.State == "stopped" && want != "stopped" {
				t.Fatal("unexpected tunnel state")
			}
			if s.State == want {
				return s
			}
		}
	}
	start := time.Now()
	if out.Encode(command{Action: "start", QuickStart: true}) != nil {
		t.Fatal("cannot start tunnel")
	}
	read("connecting")
	s := read("direct")
	if !s.Tunnel || !s.Grouped || !core.TunnelReady() {
		t.Fatal("missing tunnel routes")
	}
	fmt.Printf("metric %s_ms %d\n", label, time.Since(start).Milliseconds())
	if readIdleDevice(t, false) != id {
		t.Fatal("activation replaced the standby adapter")
	}
	r := net.Resolver{PreferGo: true, Dial: func(ctx context.Context, network, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, network, "198.18.0.2:53")
	}}
	ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second)
	defer cancel()
	ips, err := r.LookupNetIP(ctx, "ip4", "idle-"+strconv.FormatInt(time.Now().UnixNano(), 10)+".example.test")
	if err != nil || len(ips) == 0 || !netip.MustParsePrefix("198.18.0.0/16").Contains(ips[0]) {
		t.Fatal("DNS through the tunnel failed")
	}
	start = time.Now()
	if out.Encode(command{Action: "stop"}) != nil || read("stopped").Tunnel || core.TunnelReady() {
		t.Fatal("tunnel stop failed")
	}
	fmt.Printf("metric %s_stop_ms %d\n", label, time.Since(start).Milliseconds())
}

func awaitPrewarm(t *testing.T) (idleDevice, string) {
	t.Helper()
	deadline := time.Now().Add(45 * time.Second)
	for time.Now().Before(deadline) {
		id := readIdleDevice(t, false)
		if id.luid != 0 && !id.unbound() && hostedWintunPresent(t) {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	id, network := readIdleDevice(t, true), networkID()
	if id.luid == 0 || id.unbound() || network == "" || !hostedWintunPresent(t) {
		t.Fatal("client did not prewarm Wintun")
	}
	id.check(t, network)
	return id, network
}

func TestHostedIdleStandby(t *testing.T) {
	duration := idleCloudDuration(t)
	id, network := awaitPrewarm(t)
	id.cycle(t, "prewarmed")
	start := time.Now()
	previous := start
	for {
		id.check(t, network)
		now := time.Now()
		if now.Sub(previous) > 40*time.Second {
			t.Fatal("idle sample gap")
		}
		previous = now
		elapsed := now.Sub(start)
		if elapsed >= duration {
			fmt.Printf("metric idle_ms %d\n", elapsed.Milliseconds())
			break
		}
		// Leave time for the external sampler before the engine restarts.
		if duration-elapsed > time.Second {
			fmt.Printf("idle_sample %d\n", elapsed.Milliseconds())
		}
		time.Sleep(min(10*time.Second, duration-elapsed))
	}
	id.cycle(t, "reconnect")
	id.check(t, network)
}

// The isolated VM must start and end without even a disabled SWD Wintun
// device. A disabled adapter can disappear from the IP tables first.
func hostedWintunPresent(t *testing.T) bool {
	t.Helper()
	class, err := windows.GUIDFromString("{4d36e972-e325-11ce-bfc1-08002be10318}")
	if err != nil {
		t.Fatal("invalid network class")
	}
	set, err := windows.SetupDiGetClassDevsEx(&class, "", 0, windows.DIGCF_PRESENT, 0, "")
	if err != nil {
		t.Fatal("cannot query network devices")
	}
	defer set.Close()
	for i := 0; ; i++ {
		d, err := set.EnumDeviceInfo(i)
		if err == windows.ERROR_NO_MORE_ITEMS {
			return false
		}
		if err != nil {
			t.Fatal("cannot enumerate network devices")
		}
		instance, err := set.DeviceInstanceID(d)
		if err != nil {
			t.Fatal("cannot query device instance")
		}
		if strings.HasPrefix(strings.ToLower(instance), "swd\\wintun\\") {
			return true
		}
	}
}

// After the long interval, prove device removal independently of a
// potentially cached, disabled NDIS row. Then reopen the actual UI and
// verify that another full activation and exit cannot accumulate records.
func verifyIdleExit(t *testing.T, label string) {
	t.Helper()
	idleCloudDuration(t)
	deadline := time.Now().Add(8 * time.Second)
	for time.Now().Before(deadline) {
		if !hostedWintunPresent(t) && !core.TunnelReady() {
			id := readIdleDevice(t, true)
			if id.luid == 0 {
				fmt.Printf("metric %s 0\n", label)
				return
			}
			if id.unbound() {
				fmt.Printf("metric %s 1\n", label)
				return
			}
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatal("device or network state remains after owner exit")
}

func TestHostedIdleOwnerExit(t *testing.T)  { verifyIdleExit(t, "unbound_record") }
func TestHostedIdleReopenExit(t *testing.T) { verifyIdleExit(t, "unbound_after_reopen") }

func TestHostedIdleReopen(t *testing.T) {
	idleCloudDuration(t)
	id, network := awaitPrewarm(t)
	id.cycle(t, "reopened")
	id.check(t, network)
}

// The original VM must have no preexisting adapter or inactive record.
func TestHostedIdleReleased(t *testing.T) {
	idleCloudDuration(t)
	deadline := time.Now().Add(8 * time.Second)
	for readIdleDevice(t, false).luid != 0 || hostedWintunPresent(t) {
		if time.Now().After(deadline) {
			t.Fatal("standby adapter remains without a client")
		}
		time.Sleep(100 * time.Millisecond)
	}
	if core.TunnelReady() {
		t.Fatal("orphaned tunnel route")
	}
}
