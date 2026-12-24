package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"

	"autoclash/apps/desktop/internal/core"
	"autoclash/apps/desktop/internal/probe"
	"autoclash/apps/desktop/internal/routing"
	"autoclash/apps/desktop/internal/systemproxy"
)

// This opt-in test briefly changes the current user's Windows proxy.
func TestWindowsSystemProxySmoke(t *testing.T) {
	binary := os.Getenv("AUTOCLASH_SMOKE_ENGINE")
	if binary == "" {
		t.Skip("set AUTOCLASH_SMOKE_ENGINE to the verified Mihomo executable to run the Windows smoke test")
	}
	directory := filepath.Join(os.Getenv("LOCALAPPDATA"), "AutoClash")
	if err := os.MkdirAll(directory, 0o700); err != nil {
		t.Fatal(err)
	}
	lock, err := systemproxy.Lock(directory)
	if err != nil {
		t.Fatal(err)
	}
	defer windows.CloseHandle(lock)
	if err := systemproxy.Recover(directory); err != nil {
		t.Fatal(err)
	}
	before := registryProxy(t)
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()
	commands := make(chan command, 1)
	reader, writer := io.Pipe()
	defer reader.Close()
	done := make(chan struct{})
	go func() {
		defer close(done)
		defer writer.Close()
		serve(ctx, commands, json.NewEncoder(writer), directory, binary, probe.NewHistory(20), nil)
	}()
	defer func() {
		close(commands)
		_ = reader.Close()
		<-done
	}()
	decoder := json.NewDecoder(reader)
	waitFor := func(want string) state {
		t.Helper()
		var next state
		if err := decoder.Decode(&next); err != nil || next.State != want {
			t.Fatalf("expected %q, got %q (%s), decode error: %v", want, next.State, next.Message, err)
		}
		return next
	}
	waitFor("stopped")
	commands <- command{Action: "start"}
	waitFor("connecting")
	active := waitFor("direct")
	reading := registryProxy(t)
	if reading.enabled != 1 || reading.server != active.Proxy {
		t.Fatal("Windows proxy setting did not point to Mihomo")
	}
	proxy := &url.URL{Scheme: "http", Host: active.Proxy}
	target := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer target.Close()
	transport := target.Client().Transport.(*http.Transport).Clone()
	transport.Proxy = http.ProxyURL(proxy)
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport, Timeout: 10 * time.Second}
	response, err := client.Get(target.URL)
	if err != nil {
		t.Fatalf("HTTPS through Mihomo: %v", err)
	}
	_ = response.Body.Close()
	if response.StatusCode != http.StatusOK {
		t.Fatalf("HTTPS returned %d", response.StatusCode)
	}
	_, _ = client.Get("http://autoclash-no-such-host.invalid/")
	failedRequest := waitFor("direct")
	if len(failedRequest.Failures) != 1 || failedRequest.Failures[0].Host != "autoclash-no-such-host.invalid" {
		t.Fatalf("expected a direct-failure suggestion, got %#v", failedRequest.Failures)
	}
	commands <- command{Action: "stop"}
	waitFor("stopped")
	if registryProxy(t) != before {
		t.Fatal("previous Windows proxy settings were not restored")
	}
	commands <- command{Action: "start"}
	waitFor("connecting")
	waitFor("direct")
	killEngineChild(t, filepath.Base(binary))
	waitFor("failed")
	if registryProxy(t) != before {
		t.Fatal("previous Windows proxy settings were not restored after engine exit")
	}
	t.Log("Windows system proxy applied, local HTTPS returned 200, previous settings restored on stop and engine exit")
}

func killEngineChild(t *testing.T, name string) {
	t.Helper()
	processes, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer windows.CloseHandle(processes)
	entry := windows.ProcessEntry32{Size: uint32(unsafe.Sizeof(windows.ProcessEntry32{}))}
	for err := windows.Process32First(processes, &entry); err == nil; err = windows.Process32Next(processes, &entry) {
		if entry.ParentProcessID != uint32(os.Getpid()) || windows.UTF16ToString(entry.ExeFile[:]) != name {
			continue
		}
		process, err := windows.OpenProcess(windows.PROCESS_TERMINATE, false, entry.ProcessID)
		if err != nil {
			t.Fatal(err)
		}
		defer windows.CloseHandle(process)
		if err := windows.TerminateProcess(process, 1); err != nil {
			t.Fatal(err)
		}
		return
	}
	t.Fatal("Mihomo child process not found")
}

func TestMihomoRoutingSmoke(t *testing.T) {
	binary := os.Getenv("AUTOCLASH_SMOKE_ENGINE")
	if binary == "" {
		t.Skip("set AUTOCLASH_SMOKE_ENGINE to the verified Mihomo executable")
	}
	upstream := func(body string) *httptest.Server {
		return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, request *http.Request) {
			if request.Method == http.MethodConnect {
				connection, buffer, err := w.(http.Hijacker).Hijack()
				if err != nil {
					t.Error(err)
					return
				}
				defer connection.Close()
				_ = connection.SetDeadline(time.Now().Add(5 * time.Second))
				_, _ = buffer.WriteString("HTTP/1.1 200 Connection Established\r\n\r\n")
				_ = buffer.Flush()
				tunneled, err := http.ReadRequest(buffer.Reader)
				if err != nil {
					t.Error(err)
					return
				}
				_ = tunneled.Body.Close()
				_, _ = fmt.Fprintf(connection, "HTTP/1.1 200 OK\r\nContent-Length: %d\r\nConnection: close\r\n\r\n%s", len(body), body)
				return
			}
			_, _ = io.WriteString(w, body)
		}))
	}
	first, second, direct := upstream("first"), upstream("second"), upstream("direct")
	defer first.Close()
	defer second.Close()
	defer direct.Close()
	outbound := func(name string, server *httptest.Server) core.Outbound {
		address := server.Listener.Addr().(*net.TCPAddr)
		return core.Outbound{Name: name, Fields: map[string]any{
			"type": "http", "server": address.IP.String(), "port": address.Port,
		}}
	}
	rule, err := routing.Parse("proxy.example.test", routing.KindExact)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	engine, err := core.Launch(ctx, binary, t.TempDir(), core.Config{
		SelectorName: groupName,
		Grouped:      true,
		Outbounds:    []core.Outbound{outbound("first", first), outbound("second", second)},
		Rules: []routing.Rule{
			{Domain: "game.example.test", Kind: routing.KindExact, Group: routing.GroupGame},
			{Domain: "cdn.example.test", Kind: routing.KindExact, Group: routing.GroupDownload},
			rule,
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer engine.Close()
	transport := &http.Transport{Proxy: http.ProxyURL(&url.URL{Scheme: "http", Host: engine.Proxy}), DisableKeepAlives: true}
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport, Timeout: 5 * time.Second}
	check := func(address, want string) {
		t.Helper()
		response, err := client.Get(address)
		if err != nil {
			t.Fatal(err)
		}
		defer response.Body.Close()
		body, err := io.ReadAll(response.Body)
		if err != nil || response.StatusCode != http.StatusOK || string(body) != want {
			t.Fatalf("expected %q, got HTTP %d %q", want, response.StatusCode, body)
		}
	}
	if err := engine.Client.SelectProxy(ctx, groupName, "first"); err != nil {
		t.Fatal(err)
	}
	for _, group := range []string{groupName + "-Game", groupName + "-Download"} {
		if err := engine.Client.SelectProxy(ctx, group, "DIRECT"); err != nil {
			t.Fatalf("selector %s did not accept its direct member: %v", group, err)
		}
		if err := engine.Client.SelectProxy(ctx, group, "first"); err == nil {
			t.Fatalf("selector %s exposed an unverified member", group)
		}
	}
	probeTarget := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	defer probeTarget.Close()
	_, succeeded, err := engine.Client.Delay(ctx, groupName, "DIRECT", probeTarget.URL, 2*time.Second)
	if err != nil || !succeeded {
		t.Fatalf("Mihomo expected-status delay probe did not succeed: %v", err)
	}
	check(direct.URL, "direct")
	check("http://proxy.example.test/", "first")
	if err := engine.Client.SelectProxy(ctx, groupName, "second"); err != nil {
		t.Fatal(err)
	}
	check("http://proxy.example.test/", "second")
	if err := engine.ApplyRules(ctx, nil); err != nil {
		t.Fatal(err)
	}
	check(direct.URL, "direct")
}

type proxyRegistry struct {
	enabled uint64
	server  string
	bypass  string
}

func registryProxy(t *testing.T) proxyRegistry {
	t.Helper()
	key, err := registry.OpenKey(registry.CURRENT_USER,
		`Software\Microsoft\Windows\CurrentVersion\Internet Settings`, registry.QUERY_VALUE)
	if err != nil {
		t.Fatal(err)
	}
	defer key.Close()
	enabled, _, _ := key.GetIntegerValue("ProxyEnable")
	server, _, _ := key.GetStringValue("ProxyServer")
	bypass, _, _ := key.GetStringValue("ProxyOverride")
	return proxyRegistry{enabled, server, bypass}
}
