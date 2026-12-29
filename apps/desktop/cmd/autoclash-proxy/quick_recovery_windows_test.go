package main

import (
	"context"
	"testing"
	"time"

	"autoclash/apps/desktop/internal/routing"
	"autoclash/apps/desktop/internal/selection"
	"autoclash/apps/desktop/internal/subscription"
)

func quickRecoveryFixture(t *testing.T, now time.Time) (command, []string) {
	t.Helper()
	sources := []source{{ID: "feed", URL: "https://example.invalid/feed"}}
	cache := &recoverySnapshot{
		Version: recoveryVersion, Network: "wifi", SourceKey: recoverySourceKey(sources), FetchedAt: now,
		Sources: map[string]sourceSchedule{"feed": {Updated: now}},
	}
	var ids []string
	for i := range 12 {
		row := recoveryNode{
			Name: "test", SourceIDs: []string{"feed"},
			Fields: map[string]any{"type": "trojan", "server": "1.1.1.1", "port": 400 + i, "password": newRequestID()},
			HTTPS:  &recoveryHTTPS{At: now, Latency: 8 + i, SuccessRate: 1},
		}
		if i >= 3 && i < 6 {
			row.HTTPS.UDPAt = now
			row.HTTPS.UDP = &udpMeasurement{Received: 3, Latency: 17}
		}
		if i >= 6 && i < 9 {
			row.HTTPS.DownloadAt, row.HTTPS.DownloadBPS = now, 2000
		}
		id, ok := recoveryFingerprint(row)
		if !ok {
			t.Fatal("invalid recovery fixture")
		}
		ids = append(ids, id)
		cache.Nodes = append(cache.Nodes, row)
	}
	cache.LastSelected = map[routing.Group]string{
		routing.GroupProxy: ids[11], routing.GroupGame: ids[5], routing.GroupDownload: ids[8],
	}
	return command{QuickStart: true, Sources: sources, Recovery: cache, round: "new"}, ids
}

func TestQuickRecoveryKeepsFullInventoryAndRespectsPolicy(t *testing.T) {
	now := time.Now()
	request, ids := quickRecoveryFixture(t, now)
	rules := []routing.Rule{{Group: routing.GroupGame, Network: "udp"}}
	plan := quickRecoveryPlan(t.Context(), request, rules, "wifi", now)
	if len(plan.states) != 3 || len(plan.outbounds) != 9 {
		t.Fatalf("expected a bounded hot set for all groups, got %d outlets", len(plan.outbounds))
	}
	for _, group := range plan.states {
		if nodeChoice(group) != request.Recovery.LastSelected[group.Group] || group.Node.RoundID != request.round || group.Manual {
			t.Fatal("did not recover eligible automatic choice in new round")
		}
	}
	for _, item := range plan.outbounds {
		if item.Fields["sni"] != "1.1.1.1" {
			t.Fatal("unresolved placeholder reached launch plan")
		}
	}
	a := newAdaptive(request, rules, nil, "wifi", plan.outbounds, plan, now)
	if len(a.health) != len(ids) || len(a.inventory["feed"].nodes) != len(ids) {
		t.Fatal("hot set replaced full inventory")
	}
	if _, exists := request.Recovery.Nodes[11].Fields["sni"]; exists {
		t.Fatal("pinning mutated the protected snapshot")
	}
	request.proxyOnly = true
	request.Policy.Favorites = map[string]bool{ids[9]: true}
	request.Policy.Blocked = map[string]bool{ids[0]: true}
	plan = quickRecoveryPlan(t.Context(), request, nil, "wifi", now)
	if len(plan.outbounds) != 3 || len(plan.states) != 1 || nodeChoice(plan.states[0]) != ids[9] {
		t.Fatal("new user preference did not supersede the cached selection")
	}
	for _, item := range plan.outbounds {
		if item.Name == ids[0] {
			t.Fatal("blocked node restored")
		}
	}
}

func TestQuickRecoveryRejectsStaleOrInvalidSelections(t *testing.T) {
	now := time.Now()
	request, ids := quickRecoveryFixture(t, now)
	rules := []routing.Rule{{Group: routing.GroupGame, Network: "udp"}}
	request.Recovery.Nodes[11].Schedule = &probeSchedule{At: now, Tries: 1}
	request.Recovery.Nodes[5].HTTPS.UDPAt = now.Add(-2 * time.Hour)
	request.Recovery.Nodes[8].HTTPS.DownloadAt = now.Add(-2 * time.Hour)
	plan := quickRecoveryPlan(t.Context(), request, rules, "wifi", now)
	for _, group := range plan.states {
		if group.Node == nil || group.Node.ID == request.Recovery.LastSelected[group.Group] {
			t.Fatal("failed to replace a failing or expired cached selection")
		}
	}
	plan.states[0].Manual = true
	health := map[string]healthSample{}
	for i, id := range ids {
		health[id] = healthSample{check: request.Recovery.Nodes[i].HTTPS}
	}
	restored := lastAutomaticSelections(plan.states, health, now)
	if len(restored) != 2 || restored[routing.GroupProxy] != "" {
		t.Fatal("manual choice persisted across sessions")
	}
	if plan := quickRecoveryPlan(t.Context(), request, rules, "other", now); len(plan.outbounds) != 0 {
		t.Fatal("cached selection crossed networks")
	}
	request.Recovery.Nodes[11].SourceIDs = []string{"disabled"}
	if plan := quickRecoveryPlan(t.Context(), request, rules, "wifi", now); len(plan.outbounds) != 0 {
		t.Fatal("invalid tail of the snapshot bypassed validation")
	}
}

func TestOfflineRefreshPreservesOnlyHealthyLiveChoices(t *testing.T) {
	now := time.Now()
	request, ids := quickRecoveryFixture(t, now)
	request.QuickStart = false
	a := newAdaptive(request, nil, nil, "wifi", nil, groupPlan{}, now)
	a.request.Policy.Blocked = map[string]bool{ids[5]: true}
	a.health[ids[8]] = recordProbeFailure(ids[8], a.health[ids[8]], "timeout", now)
	cache, _, _ := a.snapshot(now)
	if len(cache.LastSelected) != 1 || cache.LastSelected[routing.GroupProxy] != ids[11] {
		t.Fatal("offline refresh lost a valid selection or retained a blocked/failing one")
	}
	delete(a.inventory, "feed")
	if cache, _, _ := a.snapshot(now); len(cache.LastSelected) != 0 {
		t.Fatal("selection survived source removal")
	}
}

func TestQuickRecoveryUsesPinnedBackupWhenPrimaryStalls(t *testing.T) {
	nodes := []selection.Candidate{{ID: "main"}, {ID: "backup"}, {ID: "game"}}
	plan := groupPlan{states: []groupState{
		{Node: &nodes[0], Nodes: nodes[:2]},
		{Node: &nodes[2], Nodes: nodes[2:]},
	}}
	rows := make(map[string]recoveryCandidate)
	for _, node := range nodes {
		rows[node.ID] = recoveryCandidate{node: subscription.RuntimeNode{Node: subscription.Node{Fingerprint: node.ID}}}
	}
	canceled := make(chan error, 1)
	pinned := pinQuickCandidates(t.Context(), plan, rows, func(ctx context.Context, node subscription.RuntimeNode) bool {
		switch node.Node.Fingerprint {
		case "main":
			<-ctx.Done()
			canceled <- ctx.Err()
			return false
		case "game":
			// A ready ordinary backup cannot cancel the last game candidate.
			select {
			case <-ctx.Done():
				return false
			case <-time.After(200 * time.Millisecond):
			}
		}
		return true
	})
	if len(pinned) != 2 || <-canceled != context.Canceled {
		t.Fatal("stalled primary blocked recovery or canceled an uncovered group")
	}
}

func TestQuickRecoveryCancelsSlowBackups(t *testing.T) {
	nodes := []selection.Candidate{{ID: "main"}, {ID: "slow"}, {ID: "fast"}}
	plan := groupPlan{states: []groupState{{Node: &nodes[0], Nodes: nodes}}}
	rows := make(map[string]recoveryCandidate)
	for _, node := range nodes {
		rows[node.ID] = recoveryCandidate{node: subscription.RuntimeNode{Node: subscription.Node{Fingerprint: node.ID}}}
	}
	canceled := make(chan error, 1)
	pinned := pinQuickCandidates(t.Context(), plan, rows, func(ctx context.Context, node subscription.RuntimeNode) bool {
		if node.Node.Fingerprint == "slow" {
			<-ctx.Done()
			canceled <- ctx.Err()
			return false
		}
		return true
	})
	if len(pinned) != 2 || <-canceled != context.Canceled {
		t.Fatal("slow backup held up the primary until the full DNS deadline")
	}
}
