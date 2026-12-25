package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"autoclash/apps/desktop/internal/selection"
	"autoclash/apps/desktop/internal/subscription"
)

func TestStatusDeltaAndReset(t *testing.T) {
	nodes := make([]selection.Candidate, 4096)
	for i := range nodes {
		nodes[i].Name = strings.Repeat("n", 120)
	}
	first := state{State: "running", Grouped: true, Tunnel: true, Groups: []groupState{{Group: "proxy", Nodes: nodes}}, Nodes: nodes, Background: &measurement{Stage: "done", Nodes: []measurementNode{{Name: "fixture"}}}}
	stream := statusStream{enabled: true}
	full, _ := json.Marshal(stream.frame(first))
	if strings.Contains(string(full), "fixture") {
		t.Fatal("measurement details sent to hidden page")
	}
	details := statusStream{enabled: true, details: true}
	if len(details.frame(first).Background.Nodes) != 1 {
		t.Fatal("measurement details not available on demand")
	}
	next := first
	next.RuleAck = &ruleAck{Revision: 3, Applied: true}
	delta, _ := json.Marshal(stream.frame(next))
	if len(delta) > 512 || !strings.Contains(string(delta), "rule_ack") || strings.Contains(string(delta), "\"nodes\"") || len(first.Groups[0].Nodes) != 4096 {
		t.Fatal("delta modified the baseline or lost the ack")
	}
	t.Logf("4096 candidates: full=%d delta=%d", len(full), len(delta))
	next.SourceRevision = 4
	if stream.frame(next).ReuseNodes {
		t.Fatal("reused list across source edit")
	}
	next.Groups = []groupState{{Group: "proxy"}}
	if stream.frame(next).ReuseNodes {
		t.Fatal("empty list did not remove candidates")
	}
	stream.frame(state{State: "stopped"})
	if stream.frame(next).ReuseNodes {
		t.Fatal("reused list from stopped session")
	}
}
func TestWeakSubscriptionRecovery(t *testing.T) {
	var stall atomic.Bool
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if stall.Load() {
			<-r.Context().Done()
			return
		}
		if r.Header.Get("If-None-Match") == `"snapshot"` {
			w.WriteHeader(http.StatusNotModified)
			return
		}
		w.Header().Set("ETag", `"snapshot"`)
		_, _ = w.Write([]byte("trojan://sample@node.example.org:443#fixture"))
	}))
	defer server.Close()
	options := subscription.FetchOptions{
		Transport: server.Client().Transport,
		LookupHost: func(context.Context, string) ([]netip.Addr, error) {
			return []netip.Addr{netip.MustParseAddr("93.184.216.34")}, nil
		},
	}
	src := source{ID: "fixture", URL: server.URL}
	first := fetchInventory(t.Context(), src, sourceInventory{}, options)
	if len(first.nodes) != 1 || first.validators.ETag == "" {
		t.Fatal("missing initial subscription")
	}
	stall.Store(true)
	ctx, cancel := context.WithTimeout(t.Context(), 250*time.Millisecond)
	failed := fetchInventory(ctx, src, first, options)
	cancel()
	if failed.reason != "timeout" || len(failed.nodes) != 1 || failed.validators != first.validators ||
		!failed.updated.Equal(first.updated) || failed.next.Sub(failed.failed) != failedRefreshInterval {
		t.Fatal("timeout failed to preserve the previous subscription or apply backoff")
	}
	stall.Store(false)
	recovered := fetchInventory(t.Context(), src, failed, options)
	if recovered.failures != 0 || recovered.reason != "" || len(recovered.nodes) != 1 ||
		recovered.nodes[0].Node.Fingerprint != first.nodes[0].Node.Fingerprint {
		t.Fatal("subscription did not recover after the stall")
	}
}

func TestSourceBackoffAndQuality(t *testing.T) {
	now := time.Now()
	var item sourceInventory
	for _, want := range []int{3, 6, 12, 24, 45, 45, 45} {
		item.finish(now, context.DeadlineExceeded)
		if item.reason != "timeout" || item.next.Sub(now) != time.Duration(want)*time.Minute {
			t.Fatal("unexpected backoff")
		}
	}
	item.finish(now, nil)
	if item.failures != 0 || item.reason != "" || item.next.Sub(now) != sourceRefreshInterval {
		t.Fatal("successful refresh must reset failures")
	}
	item.nodes = []subscription.RuntimeNode{{Node: subscription.Node{Fingerprint: "a"}}, {Node: subscription.Node{Fingerprint: "b"}}}
	h := map[string]healthSample{"a": {check: &recoveryHTTPS{At: now, Latency: 120}, history: []measurementSample{{Passed: true, Latency: 80}, {Passed: true, Latency: 120}}}}
	q := qualityFor(item, h, now)
	if q.Average != 100 || q.Passed != 1 || q.Score != 60 {
		t.Fatalf("quality %+v", q)
	}
	item.finish(now, subscription.ErrUnsupportedFormat)
	q = qualityFor(item, h, now)
	if q.Score != 50 || q.Reason != "format" {
		t.Fatal("failure not reflected")
	}
	if qualityFor(item, h, now.Add(2*time.Hour)).Passed != 0 {
		t.Fatal("expired nodes counted")
	}
	data, _ := json.Marshal(sourceStatus{sourceQuality: q})
	if !strings.Contains(string(data), "\"score\":50") {
		t.Fatal("missing score")
	}
}
func TestIndependentSourceCancellationAndSharedNodes(t *testing.T) {
	now := time.Now()
	first, second := source{ID: "one"}, source{ID: "two"}
	a := newAdaptive(command{Sources: []source{first, second}}, nil, nil, "network", nil, groupPlan{}, now)
	shared := subscription.RuntimeNode{Node: subscription.Node{Fingerprint: "shared"}}
	only := subscription.RuntimeNode{Node: subscription.Node{Fingerprint: "only"}}
	a.inventory["one"] = sourceInventory{updated: now, nodes: []subscription.RuntimeNode{shared, only}}
	a.inventory["two"] = sourceInventory{updated: now, nodes: []subscription.RuntimeNode{shared}}
	a.health["shared"] = healthSample{}
	a.health["only"] = healthSample{}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	gone := &sourceJob{first, cancel}
	fast := &sourceJob{second, func() {}}
	a.pool = sourcePool{running: map[string]*sourceJob{"one": gone, "two": fast}, ready: make(chan sourceResult, 3)}
	a.changeSources(command{Sources: []source{second}}, now)
	if ctx.Err() == nil || len(a.health) != 1 || a.pool.running["two"] != fast {
		t.Fatal("unrelated source or shared node lost")
	}
	a.pool.running["one"] = &sourceJob{first, func() {}}
	a.pool.ready <- sourceResult{gone, sourceInventory{failures: 5}}
	a.pool.ready <- sourceResult{fast, sourceInventory{failures: 1}}
	if !a.collectSources() || a.inventory["one"].failures != 0 || a.inventory["two"].failures != 1 || len(a.pool.running) != 1 {
		t.Fatal("late result or slow source blocked progress")
	}
}

func TestQualityPriorityAndLightweightLimit(t *testing.T) {
	now := time.Now()
	a := newAdaptive(command{Sources: []source{{ID: "a"}, {ID: "b"}, {ID: "c"}, {ID: "d"}, {ID: "e"}, {ID: "f"}, {ID: "z"}}}, nil, nil, "network", nil, groupPlan{}, now)
	a.inventory["z"] = sourceInventory{updated: now, nodes: []subscription.RuntimeNode{{Node: subscription.Node{Fingerprint: "ok"}}}}
	a.health["ok"] = healthSample{check: &recoveryHTTPS{At: now, Latency: 20}}
	a.inventory["a"] = sourceInventory{next: now.Add(time.Minute)}
	if due := a.dueSources(now); len(due) != 4 || due[0].ID != "z" || due[1].ID != "b" {
		t.Fatal("unexpected priority or concurrency")
	}
	a.request.Light = true
	if due := a.dueSources(now); len(due) != 1 || due[0].ID != "z" {
		t.Fatal("light mode should schedule only one request")
	}
	a.pool.running = map[string]*sourceJob{"z": {}}
	if len(a.dueSources(now)) != 0 {
		t.Fatal("duplicate download")
	}
}
