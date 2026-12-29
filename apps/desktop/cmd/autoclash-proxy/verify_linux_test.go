package main

import (
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"autoclash/apps/desktop/internal/core"
	"autoclash/apps/desktop/internal/subscription"
)

func TestLinuxProbeBindsBothChecksToOneNode(t *testing.T) {
	var count atomic.Int32
	service := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		query := r.URL.Query()
		if r.URL.Path != "/proxies/verified/delay" || query.Get("expected") != "204" || query.Get("timeout") == "" {
			t.Error("missing route, timeout or HTTP status")
		}
		count.Add(1)
		switch query.Get("url") {
		case "https://www.gstatic.com/generate_204":
			w.WriteHeader(http.StatusBadGateway)
		case "https://cp.cloudflare.com/generate_204":
			_, _ = w.Write([]byte(`{"delay":85}`))
		default:
			t.Error("wrong endpoint")
		}
	}))
	defer service.Close()
	p := &engineProbe{client: core.NewControlClient(service.URL, "")}
	got := p.Probe(t.Context(), subscription.Node{Fingerprint: "verified"})
	if !got.Succeeded || got.LatencyMillis != 85 || count.Load() != 2 {
		t.Fatal("second endpoint did not recover failed route")
	}
	if p.Probe(t.Context(), subscription.Node{}).Succeeded || count.Load() != 2 {
		t.Fatal("empty route reached controller")
	}
}
