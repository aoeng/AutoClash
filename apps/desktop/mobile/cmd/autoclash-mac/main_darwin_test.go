//go:build darwin && !ios

package main

import (
	"context"
	"crypto/sha256"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"testing"
	"time"

	"autoclash/apps/desktop/mobile"
)

func TestModeConfirmation(t *testing.T) {
	if ready(`{"state":"direct","tunnel":true}`, false) ||
		ready(`{"state":"running","system_proxy":true}`, true) ||
		ready(`{"state":"direct","tunnel":true,"system_proxy":true}`, true) {
		t.Fatal("accepted a different mode")
	}
}

func TestLoopbackOnly(t *testing.T) {
	for range 2 {
		listener, err := net.Listen("tcp4", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		port := listener.Addr().(*net.TCPAddr).Port
		listener.Close()
		if !ready(mobile.StartProxy(port, t.TempDir(), `{"action":"start"}`), false) {
			t.Fatal("listener did not become ready")
		}
		proxyCheck(t, port)
		mobile.Stop()
		after, err := net.DialTimeout("tcp", fmt.Sprintf("127.0.0.1:%d", port), time.Second)
		if err == nil {
			after.Close()
			t.Fatal("listener survived stop")
		}
	}
}

func proxyCheck(t *testing.T, port int) {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "mac-ok")
	}))
	defer server.Close()
	proxy, _ := url.Parse(fmt.Sprintf("http://127.0.0.1:%d", port))
	client := http.Client{Transport: &http.Transport{Proxy: http.ProxyURL(proxy)}, Timeout: 4 * time.Second}
	defer client.CloseIdleConnections()
	resp, err := client.Get(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if body, _ := io.ReadAll(resp.Body); string(body) != "mac-ok" {
		t.Fatal("HTTP round trip failed")
	}
}

func TestHostedMacNetworking(t *testing.T) {
	if os.Getenv("GITHUB_ACTIONS") != "true" || os.Getenv("RUNNER_ENVIRONMENT") != "github-hosted" ||
		os.Getenv("AUTOCLASH_TEST_NETWORK") != "1" {
		t.Skip("disposable GitHub macOS runners only")
	}
	binary := os.Getenv("AUTOCLASH_TEST_HELPER")
	data, err := os.ReadFile(binary)
	if err != nil {
		t.Fatal(err)
	}
	launch := func(script string) *exec.Cmd {
		c := exec.Command("/usr/bin/sudo", "-n", "/bin/sh", "-c", script)
		c.Stderr = os.Stderr
		return c
	}
	// Compile the exact interactive prompt but never display it in CI.
	prompt := authorize("").Args[2]
	if err := exec.Command("/usr/bin/osacompile", "-o", t.TempDir()+"/test.scpt", "-e", prompt).Run(); err != nil {
		t.Fatal("invalid authorization prompt")
	}
	var untrusted helper
	if untrusted.connect(t.Context(), launch, binary, strings.Repeat("0", 64)) == nil {
		untrusted.close()
		t.Fatal("helper digest mismatch accepted")
	}
	a := agent{home: t.TempDir(), binary: binary, hash: fmt.Sprintf("%x", sha256.Sum256(data)), launch: launch}
	defer a.close()
	defer a.stop()
	before, err := exec.Command("/usr/sbin/scutil", "--proxy").Output()
	if err != nil {
		t.Fatal("proxy baseline")
	}
	// Resolve before activating the tunnel so this test specifically checks
	// TCP forwarding and physical interface binding, independent of upstream DNS.
	ips, err := net.DefaultResolver.LookupIP(t.Context(), "ip4", "github.com")
	if err != nil || len(ips) == 0 {
		t.Fatal("cannot resolve GitHub on the original network")
	}
	address := ips[0].String()
	originalRoute := routeInterface(t, address)
	httpsCheck(t, address)
	for _, tun := range []bool{false, true, false} {
		t.Run(fmt.Sprintf("tun-%t", tun), func(t *testing.T) {
			defer a.stop()
			if err := a.open(t.Context(), `{"action":"start","sources":[],"rules":[]}`, tun); err != nil {
				t.Fatal(err)
			}
			if !ready(mobile.Command(`{"action":"rules","rules":[]}`), tun) {
				t.Fatal("rule update")
			}
			if tun {
				dnsCheck(t)
				if !strings.HasPrefix(routeInterface(t, address), "utun") {
					t.Fatal("HTTPS destination bypassed utun")
				}
				checkUplink(t, originalRoute, address)
				httpsCheck(t, address)
			} else {
				proxyCheck(t, a.port)
			}
			if _, _, err := a.call('H', 0); err != nil {
				t.Fatal("lost session")
			}
			if !tun {
				// Simulate losing the entire unprivileged application.
				a.close()
			}
		})
		until := time.Now().Add(6 * time.Second)
		for {
			after, err := exec.Command("/usr/sbin/scutil", "--proxy").Output()
			dns, _ := exec.Command("/usr/sbin/scutil", "--dns").Output()
			if err == nil && string(before) == string(after) && !strings.Contains(string(dns), "172.19.0.2") &&
				routeInterface(t, address) == originalRoute {
				break
			}
			if time.Now().After(until) {
				t.Fatal("settings did not recover")
			}
			time.Sleep(200 * time.Millisecond)
		}
	}
	httpsCheck(t, address)
}

func routeInterface(t *testing.T, address string) string {
	t.Helper()
	raw, err := exec.Command("/sbin/route", "-n", "get", "-inet", address).Output()
	if err != nil {
		t.Fatal("route lookup failed")
	}
	fields := strings.Fields(string(raw))
	for i, f := range fields {
		if f == "interface:" && i+1 < len(fields) {
			return fields[i+1]
		}
	}
	t.Fatal("route interface missing")
	return ""
}

func checkUplink(t *testing.T, iface, address string) {
	t.Helper()
	nic, err := net.InterfaceByName(iface)
	if err != nil {
		t.Fatal("physical interface missing")
	}
	scope, err := exec.Command("/sbin/route", "-n", "get", "-inet", "-ifscope", iface, address).Output()
	t.Logf("scoped route matches uplink: %t", err == nil && strings.Contains(string(scope), "interface: "+iface+"\n"))
	d := net.Dialer{Timeout: 4 * time.Second}
	d.Control = func(_, _ string, c syscall.RawConn) error {
		var protected bool
		if e := c.Control(func(fd uintptr) {
			protected = physical(nic.Index).Protect(int64(fd))
		}); e != nil {
			return e
		}
		if !protected {
			return errNetwork
		}
		return nil
	}
	c, err := d.Dial("tcp4", net.JoinHostPort(address, "443"))
	if err != nil {
		t.Errorf("physical connection failed: %v", err)
		return
	}
	defer c.Close()
	t.Logf("bound TCP socket uses a physical address: %t", c.LocalAddr().(*net.TCPAddr).IP.String() != "172.19.0.1")
}

func httpsCheck(t *testing.T, address string) {
	t.Helper()
	client := http.Client{
		Timeout: 10 * time.Second,
		Transport: &http.Transport{
			DisableKeepAlives: true,
			DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
				return (&net.Dialer{}).DialContext(ctx, "tcp4", net.JoinHostPort(address, "443"))
			},
		},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	resp, err := client.Head("https://github.com/")
	if err != nil {
		t.Fatalf("GitHub HTTPS failed: %v", err)
	}
	defer resp.Body.Close()
	if resp.TLS == nil || len(resp.TLS.VerifiedChains) == 0 || resp.StatusCode >= 400 {
		t.Fatal("GitHub TLS or response verification failed")
	}
	t.Log("GitHub HTTPS certificate and response verified")
}

func dnsCheck(t *testing.T) {
	t.Helper()
	dns, _ := exec.Command("/usr/sbin/scutil", "--dns").Output()
	if !strings.Contains(string(dns), "172.19.0.2") {
		t.Error("system resolver not active")
	}
	c, err := net.DialTimeout("udp4", "172.19.0.2:53", 2*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	c.SetDeadline(time.Now().Add(4 * time.Second))
	_, err = c.Write([]byte{0x12, 0x34, 1, 0, 0, 1, 0, 0, 0, 0, 0, 0, 7, 'e', 'x', 'a', 'm', 'p', 'l', 'e', 3, 'o', 'r', 'g', 0, 0, 1, 0, 1})
	if err != nil {
		t.Fatal(err)
	}
	var packet [1024]byte
	n, err := c.Read(packet[:])
	if err != nil || n < 29 || packet[0] != 0x12 || packet[1] != 0x34 || packet[n-4] != 198 || packet[n-3] != 18 {
		t.Fatal("expected an in-engine fake IP through the real utun")
	}
}
