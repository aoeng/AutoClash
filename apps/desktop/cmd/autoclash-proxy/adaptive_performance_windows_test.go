package main

import (
	"context"
	"net/netip"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"autoclash/apps/desktop/internal/core"
	"autoclash/apps/desktop/internal/probe"
	"autoclash/apps/desktop/internal/routing"
	"autoclash/apps/desktop/internal/selection"
	"autoclash/apps/desktop/internal/session"
	"autoclash/apps/desktop/internal/subscription"
)

func TestPinCacheConcurrentAndScoped(t *testing.T) {
	var first, second pinCache
	var calls atomic.Int32
	lookup := func(ctx context.Context, host string) ([]netip.Addr, error) {
		calls.Add(1)
		return []netip.Addr{netip.MustParseAddr("1.1.1.1")}, nil
	}
	var workers sync.WaitGroup
	for range 16 {
		workers.Go(func() {
			addresses, err := first.resolve(t.Context(), "fixture.example", lookup)
			if err != nil || len(addresses) != 1 {
				t.Error("expected a verified public address")
			}
		})
	}
	workers.Wait()
	if calls.Load() != 1 {
		t.Fatal("duplicate lookups")
	}
	_, _ = second.resolve(t.Context(), "fixture.example", lookup)
	if calls.Load() != 2 {
		t.Fatal("shared an address across network paths")
	}
	first.entries["fixture.example"].until = time.Now().Add(-time.Second)
	_, _ = first.resolve(t.Context(), "fixture.example", lookup)
	if calls.Load() != 3 {
		t.Fatal("expired result reused")
	}
	blocked := func(context.Context, string) ([]netip.Addr, error) {
		return []netip.Addr{netip.MustParseAddr("127.0.0.1")}, nil
	}
	if _, err := first.resolve(t.Context(), "blocked.example", blocked); err == nil {
		t.Fatal("loopback cached")
	}
	if _, ok := first.entries["blocked.example"]; ok {
		t.Fatal("failure poisoned cache")
	}
	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := first.resolve(canceled, "fixture.example", lookup); err == nil {
		t.Fatal("served cache after cancellation")
	}
}

func TestFirstSourceDoesNotWaitForSlowFeeds(t *testing.T) {
	now := time.Now()
	a := newAdaptive(command{Sources: []source{{ID: "slow"}, {ID: "fast"}}}, nil, nil, "wifi", nil, groupPlan{}, now)
	ready := make(chan refreshedSource, 2)
	stream := sourceStream{results: ready, remaining: 2, total: 2}
	ready <- refreshedSource{"fast", sourceInventory{updated: now, nodes: []subscription.RuntimeNode{{Node: subscription.Node{Fingerprint: "a"}}}}}
	if !stream.receive(t.Context(), a.inventory, nil) || stream.remaining != 1 || !a.hasDueNodes(now) {
		t.Fatal("first usable response unavailable")
	}
	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	ready <- refreshedSource{"slow", sourceInventory{updated: now}}
	if stream.receive(canceled, a.inventory, nil) || len(a.inventory) != 1 {
		t.Fatal("late source committed after cancellation")
	}
}

func TestPoolsPrioritizePrimaryEvenWhenManuallySelected(t *testing.T) {
	nodes := make([]selection.Candidate, 40)
	var due []session.AggregatedNode
	for i := range nodes {
		id := string(rune('A' + i))
		nodes[i] = selection.Candidate{ID: id}
		due = append(due, session.AggregatedNode{Node: subscription.Node{Fingerprint: id}})
	}
	group := groupState{Group: routing.GroupProxy, Node: &nodes[35], Nodes: nodes, Manual: true}
	p := poolFor(group)
	if p.primary != nodes[35].ID || len(p.hot) != 3 || len(p.candidates) != 16 || slices.Contains(p.hot, p.primary) {
		t.Fatal("invalid standby tiers")
	}
	options := probeOptions{ranks: poolRanks([]groupState{group}), reduced: true}
	history := probe.NewHistory(20)
	orderProbes(due, options, "net", history, nil, time.Now())
	if due[0].Node.Fingerprint != p.primary || due[1].Node.Fingerprint != "A" || options.batchLimit() != 8 || options.params("n", "r").Concurrency != 2 {
		t.Fatal("busy schedule lost primary priority")
	}
	if options.ranks[due[6].Node.Fingerprint] != 0 {
		t.Fatal("no slot reserved for discovery")
	}
	now := time.Now()
	history.Record("net", "Z", true, 23, now)
	history.Record("elsewhere", "B", true, 1, now)
	orderProbes(due, probeOptions{first: true}, "net", history, nil, now)
	if due[0].Node.Fingerprint != "Z" {
		t.Fatal("historical order crossed networks or was ignored")
	}
}

func TestTrafficOnlyPostponesRegularHealthyChecks(t *testing.T) {
	now := time.Now()
	a := newAdaptive(command{}, nil, nil, "wifi", nil, groupPlan{}, now)
	a.health["a"] = healthSample{at: now.Add(-healthyProbeInterval), next: now, check: &recoveryHTTPS{At: now}}
	a.health["b"] = healthSample{at: now, next: now, tries: 1}
	a.observeTraffic(map[string]int64{"a": 10, "b": 20}, now)
	if !a.health["a"].next.After(now) || !a.health["b"].next.Equal(now) {
		t.Fatal("invalid passive probe schedule")
	}
	a.observeTraffic(map[string]int64{"a": 10}, now.Add(time.Second))
	if !a.traffic["a"].lastData.Equal(now) {
		t.Fatal("unchanged counter treated as live traffic")
	}
	var signal trafficSignal
	if signal.suspect(now) || !signal.suspect(now.Add(time.Second)) || signal.suspect(now.Add(2*time.Second)) {
		t.Fatal("failure confirmation or cooldown broken")
	}
}

func TestFastRecoveryRequiresVerifiedAlternative(t *testing.T) {
	now := time.Now()
	group := groupState{Group: routing.GroupProxy, Manual: true, Nodes: []selection.Candidate{{ID: "slow"}, {ID: "dead"}, {ID: "ok"}}}
	group.Node = &group.Nodes[0]
	a := newAdaptive(command{round: "r"}, nil, nil, "net", nil, groupPlan{states: []groupState{group}}, now)
	for _, n := range group.Nodes {
		a.health[n.ID] = healthSample{check: &recoveryHTTPS{At: now, SuccessRate: 1}}
	}
	result := checkResult{group: group.Group, primary: "slow", round: "r", started: now}
	var hits atomic.Int32
	checked := verifyPool(t.Context(), result, poolFor(group), func(ctx context.Context, id string) bool {
		_, ok, _ := verifyTargets(ctx, time.Second, func(context.Context, string, time.Duration) (int, bool, error) {
			if id == "slow" {
				hits.Add(1)
			}
			return 10, id == "ok", nil
		})
		return ok
	})
	if hits.Load() != 2 || checked.replacement != "ok" {
		t.Fatal("must confirm failure and standby")
	}
	healthy := verifyPool(t.Context(), result, poolFor(group), func(context.Context, string) bool { return true })
	if a.acceptReview(healthy, now) {
		t.Fatal("healthy manual selection overridden")
	}
	stale := checked
	stale.round = "old"
	if a.acceptReview(stale, now) {
		t.Fatal("late check applied")
	}
	a.traffic["slow"] = trafficSignal{lastData: now.Add(time.Millisecond)}
	if a.acceptReview(checked, now.Add(time.Second)) {
		t.Fatal("traffic recovery ignored")
	}
	clear(a.traffic)
	if !a.acceptReview(checked, now.Add(time.Second)) || a.health["slow"].check != nil {
		t.Fatal("did not invalidate confirmed failure")
	}
	plan := groupPlan{states: []groupState{{Group: group.Group, Node: &group.Nodes[1], Nodes: group.Nodes[1:]}}}
	moved, invalid := a.choose(plan, a.plan.states, false, nil, now)
	if !invalid || moved.states[0].Node.ID != "ok" || moved.states[0].Manual {
		t.Fatal("failed to choose the confirmed standby")
	}
}

func TestProgressDeltaPreservesSelectionBaseline(t *testing.T) {
	now := time.Now()
	s := statusStream{enabled: true}
	snap := state{State: "running", SourceRevision: 7, Grouped: true, Tunnel: true, Groups: []groupState{{Group: routing.GroupProxy, Nodes: []selection.Candidate{{ID: "a"}}}}}
	s.frame(snap)
	update := measurement{Stage: "https", Completed: 1, Total: 32}
	if !s.allowProgress(update, false, now) || s.allowProgress(update, false, now.Add(time.Millisecond)) {
		t.Fatal("unbounded progress")
	}
	snap.Background = &update
	delta := s.progress(snap)
	if !delta.ProgressOnly || !delta.Tunnel || len(delta.Groups) > 0 || delta.SourceRevision != 7 || !s.frame(snap).ReuseNodes {
		t.Fatal("progress disturbed baseline")
	}
	if s.allowProgress(update, true, now.Add(time.Second)) {
		t.Fatal("tray received counters")
	}
	update.Stage = "udp"
	if !s.allowProgress(update, true, now.Add(time.Second)) {
		t.Fatal("stage change lost")
	}
}

func TestProbePoolOnlyOneLease(t *testing.T) {
	pool := &probePool{}
	lease := &probeEngine{process: &core.Process{}}
	pool.release(lease, 0, true)
	taken, token := pool.take()
	if taken != lease || token == 0 {
		t.Fatal("warm process not retained")
	}
	if other, _ := pool.take(); other != nil {
		t.Fatal("concurrent lease")
	}
	pool.reset()
	if _, next := pool.take(); next == token {
		t.Fatal("source changes must invalidate ongoing leases")
	}
}
