package main

import (
	"testing"
	"time"

	"autoclash/apps/desktop/internal/core"
	"autoclash/apps/desktop/internal/routing"
	"autoclash/apps/desktop/internal/selection"
	"autoclash/apps/desktop/internal/session"
	"autoclash/apps/desktop/internal/subscription"
)

func TestStabilityScoreUsesOnlyRecentEvidence(t *testing.T) {
	now := time.Unix(1700000000, 0)
	check := &recoveryHTTPS{At: now, Latency: 350, SuccessRate: 1}
	first := measurementSample{At: now, Passed: true, Latency: 350}
	old := measurementSample{At: now.Add(-stableWindow), Passed: true, Latency: 350}
	cold, known := stabilityScore(check, []measurementSample{
		first, {At: now.Add(time.Second), ConfirmedFailure: true},
		{At: now.Add(-2 * recoveryMaxAge), Passed: true},
	}, now)
	if known || cold != 72.5 {
		t.Fatalf("invalid or duplicate samples changed cold score: %v %v", cold, known)
	}
	stable, known := stabilityScore(check, []measurementSample{first, old}, now)
	if !known || stable != 90 {
		t.Fatalf("expected a full stability bonus and half latency credit: %v", stable)
	}
	old.Latency = 450
	if score, _ := stabilityScore(check, []measurementSample{first, old}, now); score != stable-7.5 {
		t.Fatal("100 ms variation should cost half the jitter budget")
	}
	failed := measurementSample{At: now.Add(-time.Minute), Failure: "timeout"}
	ordinary, _ := stabilityScore(check, []measurementSample{first, failed, old}, now)
	failed.ConfirmedFailure = true
	outage, _ := stabilityScore(check, []measurementSample{first, failed, old}, now)
	if ordinary != stable-7.5-10 || outage != ordinary-14.5 {
		t.Fatal("a routine probe should break a streak but only a confirmed outage should incur the extra penalty")
	}
	failed.At = now.Add(-faultWindow)
	if _, known := stabilityScore(check, []measurementSample{first, failed}, now); known {
		t.Fatal("expired outage penalty persisted")
	}
	check.SuccessRate = 0.8
	if score, _ := stabilityScore(check, nil, now.Add(recoveryMaxAge/2)); score != cold-7-2.5 {
		t.Fatal("success history or verification age ignored")
	}
}

func TestStabilityRankingUsesLiveHistoryWithoutOverridingGroupPolicy(t *testing.T) {
	now := time.Now()
	snapshot := &recoverySnapshot{Network: "net"}
	feed := session.SourceNodes{SourceID: "fixture"}
	var out []core.Outbound
	health := make(map[string]healthSample)
	for i, latency := range []int{30, 110} {
		fields := map[string]any{"type": "trojan", "server": "node.example.org", "port": 443 + i, "password": newRequestID()}
		n, ok := subscription.RestoreRuntimeNode("fixture", fields)
		if !ok {
			t.Fatal("invalid fixture")
		}
		id := n.Node.Fingerprint
		feed.Nodes = append(feed.Nodes, n.Node)
		out = append(out, core.Outbound{Name: id, Fields: fields})
		check := &recoveryHTTPS{At: now, Latency: latency, SuccessRate: 1,
			DownloadAt: now, DownloadBPS: int64(9000 - i*6000),
			UDPAt: now, UDP: &udpMeasurement{Received: 3, Latency: int64(latency)}}
		previous := latency
		if i == 0 {
			previous = 950
		}
		history := []measurementSample{
			{Passed: true, Latency: latency, At: now},
			{Passed: true, Latency: previous, At: now.Add(-stableWindow)},
		}
		health[id] = healthSample{check: check, history: history}
		snapshot.Nodes = append(snapshot.Nodes, recoveryNode{
			Name: "fixture", Fields: fields, SourceIDs: []string{feed.SourceID}, HTTPS: check,
			Schedule: &probeSchedule{At: now, History: history[:1]},
		})
	}
	rules := []routing.Rule{{Group: routing.GroupGame, Network: "udp"}}
	selectPlan := func(h map[string]healthSample, policy nodePolicy) groupPlan {
		return planGroupsWithHealth(h, snapshot, []session.SourceNodes{feed}, out, rules, "r", "", now, false, policy)
	}
	fast, steady := out[0].Name, out[1].Name
	if cold := selectPlan(nil, nodePolicy{}); cold.scores != nil || nodeChoice(cold.states[0]) != fast {
		t.Fatal("a single observation should preserve original ordering")
	}
	p := selectPlan(health, nodePolicy{})
	if nodeChoice(p.states[0]) != steady || nodeChoice(p.states[1]) != fast || nodeChoice(p.states[2]) != fast {
		t.Fatal("stability should lead ordinary selection but not override game or download performance")
	}
	if favorite := selectPlan(health, nodePolicy{Favorites: map[string]bool{fast: true}}); nodeChoice(favorite.states[0]) != fast {
		t.Fatal("rating took precedence over user policy")
	}
	snapshot.Nodes[1].Schedule.History = health[steady].history
	if cached := selectPlan(nil, nodePolicy{}); nodeChoice(cached.states[0]) != steady {
		t.Fatal("restored ranking ignored the cached observation history")
	}
}

func TestStabilityImprovementRequiresMargin(t *testing.T) {
	a := &adaptiveSession{}
	challenger := selection.Candidate{ID: "new", LatencyMillis: 20, RecentSuccessRate: 1}
	current := selection.Candidate{ID: "old", LatencyMillis: 100, RecentSuccessRate: 1}
	scores := map[string]float64{"new": 84, "old": 80}
	if a.better(routing.GroupProxy, &challenger, &current, scores) {
		t.Fatal("small score gains must not trigger a switch")
	}
	scores["new"] = 85
	if !a.better(routing.GroupProxy, &challenger, &current, scores) {
		t.Fatal("a material gain should enter the existing hold and confirmation checks")
	}
}
