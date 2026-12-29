package main

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"sync/atomic"
	"testing"
	"time"

	"autoclash/apps/desktop/internal/core"
	"autoclash/apps/desktop/internal/session"
	"autoclash/apps/desktop/internal/subscription"
)

func TestVerifyHTTPSFallbackKeepsNamedOutbound(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		q := r.URL.Query()
		if r.URL.Path != "/proxies/fixture/delay" || q.Get("expected") != "204" || q.Get("timeout") == "" {
			t.Error("wrong route or status condition")
		}
		switch q.Get("url") {
		case primaryCheckURL:
			http.Error(w, "unavailable", http.StatusBadGateway)
		case alternateCheckURL:
			_, _ = w.Write([]byte(`{"delay":134}`))
		default:
			t.Error("unexpected target")
		}
	}))
	defer server.Close()
	client := core.NewControlClient(server.URL, "")
	ms, ok, err := verifyHTTPS(t.Context(), client, "fixture", 160, true)
	if err != nil || !ok || ms != 134 || calls.Load() != 2 {
		t.Fatalf("fallback: %d %v %v calls %d", ms, ok, err, calls.Load())
	}
	_, ok, _ = verifyHTTPS(t.Context(), client, "", 0, true)
	if ok || calls.Load() != 2 {
		t.Fatal("empty route reached engine")
	}
}

func TestVerifyTargetsOneBudgetAndCancellation(t *testing.T) {
	if verificationBudget(120, false) >= verificationBudget(1800, false) || verificationBudget(8000, false) >= 5*time.Second || verificationBudget(0, true) >= firstProbeTimeout {
		t.Fatal("probe budgets not bounded or adaptive")
	}
	var calls atomic.Int32
	fast := func(ctx context.Context, target string, d time.Duration) (int, bool, error) {
		calls.Add(1)
		return 8, true, nil
	}
	if ms, ok, err := verifyTargets(t.Context(), time.Second, fast); !ok || err != nil || ms != 8 || calls.Load() != 1 {
		t.Fatal("healthy route probed twice")
	}
	cancelled, stop := context.WithCancel(t.Context())
	stop()
	if _, ok, err := verifyTargets(cancelled, time.Second, fast); ok || !errors.Is(err, context.Canceled) || calls.Load() != 1 {
		t.Fatal("cancellation ignored")
	}
	done := make(chan struct{})
	ms, ok, err := verifyTargets(t.Context(), 900*time.Millisecond, func(ctx context.Context, target string, d time.Duration) (int, bool, error) {
		if target == primaryCheckURL {
			<-ctx.Done()
			close(done)
			return 0, false, ctx.Err()
		}
		if d >= 900*time.Millisecond {
			t.Error("second target got a fresh deadline")
		}
		return 27, true, nil
	})
	if !ok || ms != 27 || err != nil {
		t.Fatal("slow target blocked working endpoint")
	}
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("losing check was not canceled")
	}
	if _, ok, _ := verifyTargets(t.Context(), time.Second, func(context.Context, string, time.Duration) (int, bool, error) { return 0, false, nil }); ok {
		t.Fatal("double failure credited")
	}
}

func TestFirstWaveDefersUnresolvedWithoutFailure(t *testing.T) {
	path := &physicalPath{}
	ready := make(chan struct{})
	close(ready)
	path.pins.entries = map[string]*pinEntry{
		"fast.example": {ready: ready, addresses: []netip.Addr{netip.MustParseAddr("1.1.1.1")}},
		"slow.example": {ready: make(chan struct{})},
	}
	ctx := context.WithValue(t.Context(), physicalKey{}, path)
	originals := map[string]subscription.RuntimeNode{}
	health := map[string]healthSample{}
	var due []session.AggregatedNode
	for _, host := range []string{"slow.example", "fast.example"} {
		node, ok := subscription.RestoreRuntimeNode("fixture", map[string]any{"type": "trojan", "server": host, "port": 443, "password": newRequestID()})
		if !ok {
			t.Fatal("invalid fixture")
		}
		originals[node.Node.Fingerprint] = node
		due = append(due, session.AggregatedNode{Node: node.Node})
	}
	got := prepareBackgroundOutbounds(ctx, due, originals, health, probeOptions{first: true}, func(measurement) {})
	if len(got) != 1 || got[0].Name != due[1].Node.Fingerprint || len(health) != 0 {
		t.Fatal("unresolved DNS tail blocked or penalized the first wave")
	}
}
