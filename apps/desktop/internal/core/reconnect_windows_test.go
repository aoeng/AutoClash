package core

import (
	"crypto/md5"
	"golang.org/x/sys/windows"
	"net"
	"os"
	"path/filepath"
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
	dll := windows.NewLazyDLL(filepath.Join(filepath.Dir(path), "wintun.dll"))
	api := windows.NewLazySystemDLL("iphlpapi.dll")
	n, _ := windows.UTF16PtrFromString(WindowsTunnelDevice)
	kind, _ := windows.UTF16PtrFromString("Meta")
	guid := md5.Sum([]byte("wintun" + WindowsTunnelDevice))
	before4, before6 := preferredInterfaces()
	for i := 0; i < 5; i++ {
		start := time.Now()
		h, _, _ := dll.NewProc("WintunCreateAdapter").Call(uintptr(unsafe.Pointer(n)), uintptr(unsafe.Pointer(kind)), uintptr(unsafe.Pointer(&guid[0])))
		if h == 0 {
			t.Fatal("create failed")
		}
		created := time.Now()
		session, _, _ := dll.NewProc("WintunStartSession").Call(h, 0x800000)
		if session == 0 {
			t.Fatal("session failed")
		}
		var luid uint64
		dll.NewProc("WintunGetAdapterLUID").Call(h, uintptr(unsafe.Pointer(&luid)))
		if luid == 0 {
			t.Fatal("missing interface")
		}
		var code uintptr
		var row windows.MibUnicastIpAddressRow
		switch experimentMode {
		case "ip", "ipremove":
			api.NewProc("InitializeUnicastIpAddressEntry").Call(uintptr(unsafe.Pointer(&row)))
			row.InterfaceLuid = luid
			row.DadState = 4
			row.OnLinkPrefixLength = 30
			*(*windows.RawSockaddrInet4)(unsafe.Pointer(&row.Address)) = windows.RawSockaddrInet4{Family: windows.AF_INET, Addr: [4]byte{198, 18, 0, 1}}
			code, _, _ = api.NewProc("CreateUnicastIpAddressEntry").Call(uintptr(unsafe.Pointer(&row)))
		case "registration", "dns":
			var actual windows.GUID
			code, _, _ = api.NewProc("ConvertInterfaceLuidToGuid").Call(uintptr(unsafe.Pointer(&luid)), uintptr(unsafe.Pointer(&actual)))
			if code != 0 {
				t.Fatal("GUID lookup")
			}
			var cfg struct {
				Version                         uint32
				Flags                           uint64
				Domain, NameServer, SearchList  *uint16
				Register, Adapter, LLMNR, Query uint32
				Profile                         *uint16
			}
			cfg.Version = 1
			cfg.Flags = 8
			if experimentMode == "dns" {
				cfg.Flags = 2
				cfg.NameServer, _ = windows.UTF16PtrFromString("")
			}
			code, _, _ = api.NewProc("SetInterfaceDnsSettings").Call(uintptr(unsafe.Pointer(&actual)), uintptr(unsafe.Pointer(&cfg)))
		case "interface":
			r := windows.MibIpInterfaceRow{Family: windows.AF_INET, InterfaceLuid: luid}
			if windows.GetIpInterfaceEntry(&r) != nil {
				t.Fatal("no IP options")
			}
			r.ForwardingEnabled = 1
			r.DadTransmits = 0
			r.SitePrefixLength = 0
			r.NlMtu = 9000
			code, _, _ = api.NewProc("SetIpInterfaceEntry").Call(uintptr(unsafe.Pointer(&r)))
		}
		t.Logf("timing same cycle=%d code=%d total_ms=%d", i, code, created.Sub(start).Milliseconds())
		time.Sleep(180 * time.Millisecond)
		if experimentMode == "ipremove" {
			code, _, _ = api.NewProc("DeleteUnicastIpAddressEntry").Call(uintptr(unsafe.Pointer(&row)))
		}
		dll.NewProc("WintunEndSession").Call(session)
		dll.NewProc("WintunCloseAdapter").Call(h)
		x, y := preferredInterfaces()
		if x != before4 || y != before6 || code != 0 {
			t.Fatal("invalid control")
		}
	}
}
