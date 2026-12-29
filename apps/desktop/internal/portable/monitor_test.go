package portable

import (
	"context"
	"strconv"
	"testing"
	"time"

	"autoclash/apps/desktop/internal/probe"
	"autoclash/apps/desktop/internal/selection"
	"autoclash/apps/desktop/internal/session"
	"autoclash/apps/desktop/internal/subscription"
)

type reviewTester map[string]int

func (p reviewTester) Probe(_ context.Context, n subscription.Node) probe.Outcome {
	ms, ok := p[n.Fingerprint]
	return probe.Outcome{Succeeded: ok, LatencyMillis: ms}
}

func reviewFixture(count int) ([]session.SourceNodes, State) {
	g := session.SourceNodes{SourceID: "feed"}
	s := State{State: "direct", Tunnel: true, Version: "v1", Sources: map[string]SourceStatus{"feed": {Count: count}}}
	for i := range count {
		id := strconv.Itoa(i)
		g.Nodes = append(g.Nodes, subscription.Node{Fingerprint: id, Name: id})
		s.Inventory = append(s.Inventory, selection.Candidate{ID: id, ProbeStatus: "deferred"})
	}
	return []session.SourceNodes{g}, s
}

func TestPortableRescueRotatesAndRejectsStale(t *testing.T) {
	groups, s := reviewFixture(100)
	now := time.Now()
	m := NewMonitor("wifi", groups, s, now)
	if m.Prepare(s, now.Add(time.Second)) != nil {
		t.Fatal("immediate rescue")
	}
	h := probe.NewHistory(10)
	r := m.Prepare(s, now.Add(2*time.Second))
	if r == nil || len(r.nodes) != 16 {
		t.Fatal("unbounded or missing rescue")
	}
	canceled, stop := context.WithCancel(t.Context())
	stop()
	if r.Run(canceled, h, reviewTester{"1": 40}) != nil {
		t.Fatal("canceled round escaped")
	}
	partial := r.Run(t.Context(), h, reviewTester{})
	if partial == nil || partial.State.Node != nil || partial.State.Sources["feed"].Tested != 16 || len(h.Snapshot()) > 0 || s.Inventory[0].ProbeStatus != "deferred" {
		t.Fatal("partial probe mutated state or history")
	}
	if r.Current(partial.Monitor, partial.State, "wifi") || r.Current(m, s, "ethernet") || r.Current(NewMonitor("wifi", groups, s, now), s, "wifi") {
		t.Fatal("stale snapshot or network accepted")
	}
	r = partial.Monitor.Prepare(partial.State, partial.Monitor.next)
	if r == nil || r.nodes[0].Fingerprint != "16" {
		t.Fatal("rescue repeated failed sample")
	}
	restored := r.Run(t.Context(), partial.History, reviewTester{"16": 24})
	if restored == nil || restored.State.Node == nil || restored.State.Node.ID != "16" || restored.State.State != "running" || restored.State.Sources["feed"].Passed != 1 || restored.Monitor.attempts != 0 {
		t.Fatal("rescue did not reconnect")
	}
}

func TestPortableReviewsHonorManualAndRequireStandby(t *testing.T) {
	groups, s := reviewFixture(32)
	for i := range 12 {
		n := s.Inventory[i]
		n.ProbeStatus = "passed"
		n.ProbeSucceeded = true
		n.NetworkID, n.RoundID, n.LatencyMillis, n.RecentSuccessRate = "wifi", "old", 77, 1
		s.Nodes = append(s.Nodes, n)
		s.Inventory[i] = n
	}
	s.State, s.Node, s.Manual = "running", &s.Nodes[10], true
	now := time.Now()
	m := NewMonitor("wifi", groups, s, now)
	r := m.Prepare(s, m.next)
	if r == nil || len(r.nodes) != 4 || r.nodes[0].Fingerprint != "10" {
		t.Fatal("manual node left out of review")
	}
	changed := s
	changed.Node = &s.Nodes[7]
	if r.Current(m, changed, "wifi") || !r.Current(m, s, "wifi") {
		t.Fatal("selection guard failed")
	}
	h := probe.NewHistory(10)
	kept := r.Run(t.Context(), h, reviewTester{"10": 1400, "0": 10})
	if kept == nil || !kept.State.Manual || kept.State.Node.ID != "10" || kept.Best.ID != "0" {
		t.Fatal("replaced healthy manual choice")
	}
	moved := r.Run(t.Context(), h, reviewTester{"1": 100})
	if moved == nil || moved.State.Manual || moved.State.Node.ID != "1" || moved.State.Inventory[10].ProbeSucceeded || !moved.State.Tunnel {
		t.Fatal("failed to switch to verified standby")
	}
	first := r.Run(t.Context(), h, reviewTester{})
	if first == nil || first.State.Node == nil || first.State.Node.ID != "10" {
		t.Fatal("transient outage evicted selection")
	}
	r = first.Monitor.Prepare(first.State, first.Monitor.next)
	second := r.Run(t.Context(), first.History, reviewTester{})
	if second == nil || second.State.Node != nil || second.State.State != "direct" || len(second.State.Nodes) > 0 || !second.State.Tunnel {
		t.Fatal("stale candidate selected without verification")
	}
	unseen := second.State.Inventory[9]
	if unseen.ProbeStatus != "queued" || unseen.ProbeSucceeded || unseen.RoundID != "" || unseen.NetworkID != "" || unseen.LatencyMillis != 0 || unseen.RecentSuccessRate != 0 || second.State.Sources["feed"].Tested != 4 {
		t.Fatal("unmeasured old successes counted as failures")
	}
	rescue := second.Monitor.Prepare(second.State, second.Monitor.next)
	if rescue == nil || len(rescue.nodes) == 0 || rescue.nodes[0].Fingerprint != "3" {
		t.Fatal("lost recovery priority for previously healthy nodes")
	}
}

func TestGuardedRefreshRechecksWithoutCountingTwice(t *testing.T) {
	groups, _ := reviewFixture(48)
	tester := reviewTester{"1": 150, "3": 160}
	active := "0"
	switches := 0
	guard := &SweepGuard{
		Probe: reviewTester{"1": 140}, Active: func() string { return active },
		Switch: func(ctx context.Context, old string, n selection.Candidate) {
			if old != "0" || n.ID != "1" || n.RoundID != "live" || n.NetworkID != "wifi" {
				t.Fatal("unverified switch")
			}
			switches++
			active = n.ID
		},
	}
	h := probe.NewHistory(10)
	params := session.Params{NetworkID: "wifi", RoundID: "live", Concurrency: 1}
	result, report, err := Scan(t.Context(), groups, params, h, tester, ScanPlan{Manual: true, Priority: active, Guard: guard})
	status := report.Sources["feed"]
	if err != nil || switches != 1 || status.Passed != 1 || status.Tested != 48 || len(result.Candidates) != 48 || result.Selected.ID != "1" || result.Selected.LatencyMillis != 140 || len(h.Samples("wifi", "1")) != 2 {
		t.Fatal("guarded scan dropped progress or restored an older observation")
	}
	canceled, stop := context.WithCancel(t.Context())
	defer stop()
	active = "0"
	guard.Switch = func(context.Context, string, selection.Candidate) { stop() }
	_, report, err = Scan(canceled, groups, params, probe.NewHistory(10), tester, ScanPlan{Manual: true, Priority: active, Guard: guard})
	if err == nil || report.Sources != nil {
		t.Fatal("interrupted scan committed later data")
	}
}

func TestInitialDiscoveryBoundAndExplicitRefresh(t *testing.T) {
	groups, _ := reviewFixture(1024)
	p := reviewTester{}
	for i := range 1024 {
		p[strconv.Itoa(i)] = 30
	}
	for _, manual := range []bool{false, true} {
		res, report, err := Scan(t.Context(), groups, session.Params{NetworkID: "wifi", RoundID: "r", Concurrency: 6}, probe.NewHistory(10), p, ScanPlan{Manual: manual, Priority: "1023"})
		if err != nil || !res.Found || report.Deferred["1023"] {
			t.Fatal("lost preview selection")
		}
		if manual && len(res.Results) != 1024 || !manual && len(res.Results) > 95 {
			t.Fatal("automatic or manual bounds ignored")
		}
	}
}
