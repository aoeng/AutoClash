package main

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"autoclash/apps/desktop/internal/core"
	"autoclash/apps/desktop/internal/probe"
	"autoclash/apps/desktop/internal/routing"
	"autoclash/apps/desktop/internal/selection"
	"autoclash/apps/desktop/internal/session"
	"autoclash/apps/desktop/internal/subscription"
)

func TestLaunchFlagsLocalOnly(t *testing.T) {
	input := strings.Replace(backupFixture, "{", `{"auto_connect":true,"silent_start":true,"system_proxy":true,`, 1)
	var local preferences
	if json.Unmarshal([]byte(input), &local) != nil || !local.AutoConnect || !local.SilentStart || !local.SystemProxy {
		t.Fatal("cannot load startup settings")
	}
	data, err := portablePreferences([]byte(input))
	var restored preferences
	if err != nil || json.Unmarshal(data, &restored) != nil || restored.AutoConnect || restored.SilentStart || restored.SystemProxy {
		t.Fatal("portable settings changed startup behavior")
	}
}

func TestLaunchWarmupBoundedByFreshness(t *testing.T) {
	now := time.Now()
	options := probeOptions{first: true, refresh: true, idle: true}
	if options.batchLimit() != 8 || options.params("wifi", "warmup").Concurrency != 8 {
		t.Fatal("launch should use a lightweight sample")
	}
	check := &recoveryHTTPS{At: now, SuccessRate: 1, Latency: 23}
	a := adaptiveSession{health: map[string]healthSample{"node": {check: check}}}
	if !a.hasFreshProxy(now) || a.hasFreshProxy(now.Add(recoveryMaxAge+time.Second)) {
		t.Fatal("launch should only reuse a valid recent sample")
	}
	check.SuccessRate = 0
	if a.hasFreshProxy(now) {
		t.Fatal("failed probe prevented warmup")
	}
}

func TestFirstScanBudgetAndCachedBypass(t *testing.T) {
	now := time.Now()
	req := command{QuickStart: true, Light: true, Sources: []source{{ID: "a"}, {ID: "b"}, {ID: "c"}, {ID: "d"}, {ID: "e"}}}
	a := newAdaptive(req, nil, nil, "wifi", nil, groupPlan{}, now)
	if !a.firstScan(now) || len(a.dueSources(now)) != 4 || a.firstScan(now.Add(time.Minute)) {
		t.Fatal("cold start should use a bounded burst without waiting for idle")
	}
	a.plan.states = []groupState{{Node: &selection.Candidate{ID: "chosen"}}}
	if a.firstScan(now) || len(a.dueSources(now)) != 1 {
		t.Fatal("cache hit should skip burst")
	}
	a.plan.states = nil
	a.force = true
	if a.firstScan(now) {
		t.Fatal("explicit initialization must keep its own schedule")
	}
	a.changeSources(command{}, now)
	if a.firstScan(now) || len(a.dueSources(now)) != 0 {
		t.Fatal("disabled sources must not run")
	}
}

type firstProbeStub struct{}

func (firstProbeStub) Probe(ctx context.Context, n subscription.Node) probe.Outcome {
	switch n.Fingerprint {
	case "fast":
		return probe.Outcome{Succeeded: true, LatencyMillis: 23}
	case "faster":
		return probe.Outcome{Succeeded: true, LatencyMillis: 18}
	case "slow":
		<-ctx.Done()
		return probe.Outcome{Succeeded: true, LatencyMillis: 1}
	default:
		return probe.Outcome{Err: "timeout"}
	}
}

func TestFirstScanDropsUnfinishedProbes(t *testing.T) {
	sources := []session.SourceNodes{{SourceID: "a", Nodes: []subscription.Node{{Fingerprint: "fast"}, {Fingerprint: "faster"}, {Fingerprint: "slow"}, {Fingerprint: "failed"}}}}
	opts := probeOptions{first: true}
	params := opts.params("testnet", "round")
	if params.Concurrency < backgroundBatch || params.Timeout > 3*time.Second || params.FirstSuccessWindow <= 0 {
		t.Fatal("first round is not bounded")
	}
	history := probe.NewHistory(20)
	started := time.Now()
	result, err := session.Run(context.Background(), sources, params, history, firstProbeStub{})
	if err != nil || !result.Found || result.Selected.ID != "faster" || len(result.Results) != 3 || len(result.Aggregated) != 3 || len(history.Snapshot()) != 3 {
		t.Fatalf("unexpected first pass: %v (%d results)", err, len(result.Results))
	}
	if elapsed := time.Since(started); elapsed >= params.Timeout {
		t.Fatal("waited for a stalled node")
	} else {
		t.Logf("first pass completed in %s", elapsed)
		t.Logf("metric synthetic_first_scan_ms %d", elapsed.Milliseconds())
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	history = probe.NewHistory(20)
	if _, err = session.Run(ctx, sources, params, history, firstProbeStub{}); err == nil || len(history.Snapshot()) != 0 {
		t.Fatal("canceled round wrote history")
	}
	params.FirstSuccessWindow = 0
	params.Timeout = 20 * time.Millisecond
	if _, err = session.Run(context.Background(), sources, params, history, firstProbeStub{}); err != nil || len(history.Snapshot()) != 4 {
		t.Fatal("normal rounds must keep all probes")
	}
}

func TestLatencyFirstOnlyVerifiedGroups(t *testing.T) {
	now := time.Now()
	fields := map[string]any{"type": "trojan", "server": "node.example.org", "port": 443, "password": newRequestID()}
	node, ok := subscription.RestoreRuntimeNode("fixture", fields)
	if !ok {
		t.Fatal("invalid fixture")
	}
	id := node.Node.Fingerprint
	snapshot := &recoverySnapshot{Network: "wifi", Nodes: []recoveryNode{{Name: "fixture", Fields: fields, SourceIDs: []string{"a"}, HTTPS: &recoveryHTTPS{At: now, Latency: 32, SuccessRate: 1}}}}
	sources := []session.SourceNodes{{SourceID: "a", Nodes: []subscription.Node{node.Node}}}
	out := []core.Outbound{{Name: id, Fields: fields}}
	rules := []routing.Rule{{Group: routing.GroupGame, Network: "udp"}}
	plan := planGroups(snapshot, sources, out, rules, "round", "", now, false)
	if len(plan.states) != 3 || plan.states[0].Node == nil || plan.states[1].Node != nil || plan.states[2].Node != nil {
		t.Fatal("HTTPS latency cannot stand in for UDP or download checks")
	}
	if p := planGroups(snapshot, sources, out, nil, "round", "", now, true); len(p.states) != 1 || p.states[0].Group != routing.GroupProxy {
		t.Fatal("system proxy must keep ordinary routing only")
	}
	snapshot.Nodes[0].HTTPS = nil
	if p := planGroups(snapshot, sources, out, rules, "round", "", now, false); p.states[0].Node != nil {
		t.Fatal("unverified node selected")
	}
}

func TestGameGroupRequiresRecentStableUDP(t *testing.T) {
	now := time.Now()
	snapshot := &recoverySnapshot{Network: "wifi"}
	source := session.SourceNodes{SourceID: "fixture"}
	var out []core.Outbound
	for i, sample := range []udpMeasurement{
		{Received: 1, Latency: 5},
		{Received: 2, Latency: 10},
		{Received: 3, Latency: 15, Jitter: 50},
		{Received: 3, Latency: 30, Jitter: 2},
	} {
		fields := map[string]any{"type": "trojan", "server": "node.example.org", "port": 440 + i, "password": newRequestID()}
		node, ok := subscription.RestoreRuntimeNode("fixture", fields)
		if !ok {
			t.Fatal("invalid fixture")
		}
		source.Nodes = append(source.Nodes, node.Node)
		out = append(out, core.Outbound{Name: node.Node.Fingerprint, Fields: fields})
		snapshot.Nodes = append(snapshot.Nodes, recoveryNode{
			Name: "fixture", SourceIDs: []string{source.SourceID}, Fields: fields,
			HTTPS: &recoveryHTTPS{At: now, Latency: 5 + i, SuccessRate: 1, UDP: &sample, UDPAt: now},
		})
	}
	rules := []routing.Rule{{Group: routing.GroupGame, Network: "udp"}}
	choose := func() groupState {
		return planGroups(snapshot, []session.SourceNodes{source}, out, rules, "round", "", now, false).states[1]
	}
	if game := choose(); len(game.Nodes) != 3 || nodeChoice(game) != out[3].Name {
		t.Fatal("game group ignored loss, latency or jitter")
	}
	snapshot.Nodes[3].HTTPS.UDPAt = now.Add(-2 * time.Hour)
	if game := choose(); len(game.Nodes) != 2 || nodeChoice(game) != out[2].Name {
		t.Fatal("stale UDP sample retained priority")
	}
	for i := range snapshot.Nodes {
		snapshot.Nodes[i].HTTPS.UDP.Received = 1
	}
	if nodeChoice(choose()) != "DIRECT" {
		t.Fatal("unusable UDP group did not revert to direct")
	}
}

func TestBackgroundChallengerRespectsManualSelectionAndHold(t *testing.T) {
	now := time.Now()
	a := newAdaptive(command{}, nil, nil, "wifi", nil, groupPlan{}, now)
	incumbent := selection.Candidate{ID: "a", LatencyMillis: 120, RecentSuccessRate: 1}
	candidate := selection.Candidate{ID: "b", LatencyMillis: 40, RecentSuccessRate: 1}
	for _, n := range []selection.Candidate{incumbent, candidate} {
		a.health[n.ID] = healthSample{check: &recoveryHTTPS{At: now, Latency: n.LatencyMillis, SuccessRate: 1}, next: now.Add(healthyProbeInterval)}
	}
	choose := func(at time.Time, manual bool, seen map[string]capabilities) groupState {
		plan := groupPlan{states: []groupState{{Group: routing.GroupProxy, Node: &candidate, Nodes: []selection.Candidate{candidate, incumbent}}}}
		result, _ := a.choose(plan, []groupState{{Group: routing.GroupProxy, Node: &incumbent, Manual: manual}}, false, seen, at)
		return result.states[0]
	}
	hit := map[string]capabilities{"b": {}}
	if choose(now, false, hit).Node.ID != "a" || a.health["b"].next.After(now.Add(minimumHold)) {
		t.Fatal("expected confirmation to be scheduled")
	}
	if choose(now.Add(minimumHold), false, nil).Node.ID != "a" {
		t.Fatal("old observation counted twice")
	}
	if choose(now.Add(minimumHold), false, hit).Node.ID != "b" {
		t.Fatal("confirmed improvement should switch")
	}
	if picked := choose(now.Add(3*minimumHold), true, hit); !picked.Manual || picked.Node.ID != "a" {
		t.Fatal("manual selection was overridden")
	}
}
