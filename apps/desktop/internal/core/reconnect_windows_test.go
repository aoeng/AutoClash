package core

import (
	"bytes"
	"context"
	"crypto/md5"
	"encoding/json"
	"golang.org/x/sys/windows"
	"net"
	"net/http"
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
	dir := t.TempDir()
	if experimentMode == "leases" {
		dll := windows.NewLazyDLL(filepath.Join(filepath.Dir(path), "wintun.dll"))
		n, _ := windows.UTF16PtrFromString(WindowsTunnelDevice)
		kind, _ := windows.UTF16PtrFromString("Meta")
		guid := md5.Sum([]byte("wintun" + WindowsTunnelDevice))
		h, _, _ := dll.NewProc("WintunCreateAdapter").Call(uintptr(unsafe.Pointer(n)), uintptr(unsafe.Pointer(kind)), uintptr(unsafe.Pointer(&guid[0])))
		if h == 0 {
			t.Fatal("create failed")
		}
		defer dll.NewProc("WintunCloseAdapter").Call(h)
		dup, _, e := dll.NewProc("WintunCreateAdapter").Call(uintptr(unsafe.Pointer(n)), uintptr(unsafe.Pointer(kind)), uintptr(unsafe.Pointer(&guid[0])))
		t.Logf("timing cold duplicate_status=%d", e)
		if dup != 0 {
			dll.NewProc("WintunCloseAdapter").Call(dup)
		}
		opened, _, _ := dll.NewProc("WintunOpenAdapter").Call(uintptr(unsafe.Pointer(n)))
		if opened == 0 {
			t.Fatal("open failed")
		}
		dll.NewProc("WintunCloseAdapter").Call(opened)
		return
	}
	for i := 0; i < 5; i++ {
		ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
		defer cancel()
		p, err := Launch(ctx, path, dir, Config{Grouped: true, TunnelDevice: WindowsTunnelDevice})
		if err != nil {
			t.Fatal("launch failed")
		}
		cfg := p.config
		cfg.DisableTUN = false
		data, err := Generate(cfg)
		if err != nil {
			p.Close()
			t.Fatal("config failed")
		}
		if experimentMode != "dns" {
			data = bytes.Replace(data, []byte("tun:\n"), []byte("tun:\n    dns-mode: disabled\n"), 1)
		}
		if experimentMode == "iponly" || experimentMode == "dns" {
			data = bytes.Replace(data, []byte("auto-route: true"), []byte("auto-route: false"), 1)
			data = bytes.Replace(data, []byte("auto-detect-interface: true"), []byte("auto-detect-interface: false"), 1)
		} else if experimentMode == "local" {
			data = bytes.Replace(data, []byte("tun:\n"), []byte("tun:\n    route-address: [\"198.51.100.0/24\"]\n"), 1)
		}
		payload, _ := json.Marshal(map[string]string{"payload": string(data)})
		start := time.Now()
		err = p.Client.request(ctx, http.MethodPut, "/configs", payload, nil)
		duration := time.Since(start)
		nic, e := net.InterfaceByName(WindowsTunnelDevice)
		if err != nil || e != nil || nic.Flags&net.FlagUp == 0 || TunnelReady() != (experimentMode == "routes") {
			p.CloseTunnel()
			t.Fatal("enable failed")
		}
		t.Logf("timing same cycle=%d total_ms=%d", i, duration.Milliseconds())
		time.Sleep(180 * time.Millisecond)
		if p.CloseTunnel() != nil || TunnelReady() {
			t.Fatal("disable failed")
		}
	}

}
