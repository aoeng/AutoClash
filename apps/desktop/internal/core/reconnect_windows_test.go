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
	var borrowed uintptr
	defer func() {
		if borrowed != 0 {
			dll.NewProc("WintunCloseAdapter").Call(borrowed)
		}
	}()
	for i := 0; i < 5; i++ {
		start := time.Now()
		h := borrowed
		if h == 0 {
			h, _, _ = dll.NewProc("WintunCreateAdapter").Call(uintptr(unsafe.Pointer(n)), uintptr(unsafe.Pointer(kind)), uintptr(unsafe.Pointer(&guid[0])))
			if experimentMode == "lease" {
				borrowed = h
			}
		}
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
		api.NewProc("InitializeUnicastIpAddressEntry").Call(uintptr(unsafe.Pointer(&row)))
		row.InterfaceLuid = luid
		row.DadState = 4
		row.OnLinkPrefixLength = 30
		ip := [4]byte{198, 18, 0, 1}
		switch experimentMode {
		case "host":
			row.OnLinkPrefixLength = 32
		case "skip":
			row.SkipAsSource = 1
		case "private":
			ip = [4]byte{10, 252, 253, 1}
		case "link":
			ip = [4]byte{169, 254, 254, 1}
		}
		*(*windows.RawSockaddrInet4)(unsafe.Pointer(&row.Address)) = windows.RawSockaddrInet4{Family: windows.AF_INET, Addr: ip}
		code, _, _ = api.NewProc("CreateUnicastIpAddressEntry").Call(uintptr(unsafe.Pointer(&row)))
		if code != 0 {
			t.Fatal("address failed")
		}
		t.Logf("timing same cycle=%d code=%d total_ms=%d", i, code, created.Sub(start).Milliseconds())
		time.Sleep(180 * time.Millisecond)
		if experimentMode == "lease" {
			code, _, _ = api.NewProc("DeleteUnicastIpAddressEntry").Call(uintptr(unsafe.Pointer(&row)))
		}
		dll.NewProc("WintunEndSession").Call(session)
		if borrowed == 0 {
			dll.NewProc("WintunCloseAdapter").Call(h)
		}
		x, y := preferredInterfaces()
		if x != before4 || y != before6 || code != 0 {
			t.Fatal("invalid control")
		}
	}
}
