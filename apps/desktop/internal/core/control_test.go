package core

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestControlClientVersion(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/version" {
			t.Fatalf("path = %s", r.URL.Path)
		}
		_, _ = io.WriteString(w, `{"version":"v1.19.34"}`)
	}))
	defer server.Close()

	client := NewControlClient(server.URL, "")
	version, err := client.Version(context.Background())
	if err != nil {
		t.Fatalf("Version: %v", err)
	}
	if version != "v1.19.34" {
		t.Fatalf("version = %q", version)
	}
}

func TestControlClientSelectProxy(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPut || r.URL.Path != "/proxies/proxy" {
			t.Fatalf("request = %s %s", r.Method, r.URL.Path)
		}
		if auth := r.Header.Get("Authorization"); auth != "Bearer s3cr3t" {
			t.Fatalf("authorization = %q", auth)
		}
		body, _ := io.ReadAll(r.Body)
		if string(body) != `{"name":"东京"}` {
			t.Fatalf("body = %s", body)
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer server.Close()

	client := NewControlClient(server.URL, "s3cr3t")
	if err := client.SelectProxy(context.Background(), "proxy", "东京"); err != nil {
		t.Fatalf("SelectProxy: %v", err)
	}
}

func TestSelectUDPRequiresMatchingCapableOutlet(t *testing.T) {
	for _, sample := range []struct {
		reply string
		want  bool
	}{
		{`{"now":"a","udp":true}`, true},
		{`{"now":"a","udp":false}`, false},
		{`{"now":"a"}`, false},
		{`{"now":"b","udp":true}`, false},
		{`{"now":"DIRECT","udp":true}`, false},
	} {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method == http.MethodPut {
				w.WriteHeader(http.StatusNoContent)
				return
			}
			_, _ = io.WriteString(w, sample.reply)
		}))
		client := NewControlClient(server.URL, "")
		ok := client.SelectUDP(t.Context(), "test", "a")
		server.Close()
		if ok != sample.want {
			t.Errorf("unexpected UDP selection for %s", sample.reply)
		}
	}
}

func TestControlClientDelay(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("url") == "" || r.URL.Query().Get("timeout") == "" {
			t.Fatalf("missing query params: %s", r.URL.RawQuery)
		}
		if r.URL.Path != "/proxies/东京/delay" || r.URL.Query().Get("expected") != "204" {
			t.Errorf("unexpected delay request: %s", r.URL)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		_, _ = io.WriteString(w, `{"delay":120}`)
	}))
	defer server.Close()

	client := NewControlClient(server.URL, "")
	delay, ok, err := client.Delay(
		context.Background(),
		"proxy",
		"东京",
		"https://www.gstatic.com/generate_204",
		5*time.Second,
	)
	if err != nil {
		t.Fatalf("Delay: %v", err)
	}
	if !ok || delay != 120 {
		t.Fatalf("delay = %d ok=%v", delay, ok)
	}
}
