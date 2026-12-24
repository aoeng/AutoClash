package main

import (
	"strings"
	"testing"
	"time"

	"autoclash/apps/desktop/internal/core"
	"autoclash/apps/desktop/internal/routing"
	"autoclash/apps/desktop/internal/selection"
	"autoclash/apps/desktop/internal/session"
	"autoclash/apps/desktop/internal/subscription"
)

func TestNodePolicyVerifiedCandidatesOnly(t *testing.T) {
	now := time.Now()
	s := &recoverySnapshot{Network: "wifi"}
	var out []core.Outbound
	var ids []string
	source := session.SourceNodes{SourceID: "feed"}
	for i, name := range []string{"a", "b", "c"} {
		fields := map[string]any{"type": "trojan", "server": name + ".example.org", "port": 443, "password": newRequestID()}
		n, ok := subscription.RestoreRuntimeNode(name, fields)
		if !ok {
			t.Fatal("invalid fixture")
		}
		id := n.Node.Fingerprint
		ids = append(ids, id)
		source.Nodes = append(source.Nodes, n.Node)
		out = append(out, core.Outbound{Name: id, Fields: fields})
		s.Nodes = append(s.Nodes, recoveryNode{Name: name, Fields: fields, SourceIDs: []string{"feed"}, HTTPS: &recoveryHTTPS{At: now, Latency: 20 + i, SuccessRate: 1}})
	}
	p := nodePolicy{Blocked: map[string]bool{ids[0]: true}, Favorites: map[string]bool{ids[2]: true}}
	if !p.valid() {
		t.Fatal("rejected valid policy")
	}
	choose := func() groupPlan { return planGroups(s, []session.SourceNodes{source}, out, nil, "r", "", now, true, p) }
	plan := choose()
	if len(plan.outbounds) != 2 || len(plan.states[0].Nodes) != 2 || nodeChoice(plan.states[0]) != ids[2] {
		t.Fatal("blacklist or favorite ignored")
	}
	s.Nodes[2].HTTPS = nil
	if nodeChoice(choose().states[0]) != ids[1] {
		t.Fatal("favorite bypassed verification")
	}
	p.Favorites[ids[0]] = true
	if p.valid() {
		t.Fatal("ambiguous preference accepted")
	}
	if (nodePolicy{Blocked: map[string]bool{strings.Repeat("z", 64): true}}).valid() {
		t.Fatal("invalid fingerprint accepted")
	}
}
func TestRegionAndRefreshPolicy(t *testing.T) {
	p := nodePolicy{ProxyRegion: "A", DownloadRegion: "B", RefreshMinutes: 10}
	n := selection.Candidate{Country: "A"}
	if p.rank(routing.GroupProxy, "C", n) <= p.rank(routing.GroupGame, "C", n) || p.rank(routing.GroupDownload, "C", n) != 0 {
		t.Fatal("cross-group preference")
	}
	now := time.Now()
	item := sourceInventory{updated: now, next: now.Add(40 * time.Minute)}
	if !p.nextRefresh(item).Equal(now.Add(10 * time.Minute)) {
		t.Fatal("refresh interval ignored")
	}
	item.failures = 2
	if !p.nextRefresh(item).Equal(item.next) {
		t.Fatal("backoff overridden")
	}
}
func TestSessionMeterRejectsStaleCounters(t *testing.T) {
	now := time.Now()
	meter := sessionMeter{started: now}
	meter.observe(core.Activity{Upload: 10, Download: 20}, now, true)
	if meter.frame(now).Valid {
		t.Fatal("missing baseline")
	}
	meter.observe(core.Activity{Upload: 74, Download: 1044}, now.Add(2*time.Second), true)
	if v := meter.frame(now.Add(2 * time.Second)); !v.Valid || v.Up != 32 || v.Down != 512 || v.Elapsed != 2 {
		t.Fatal("bad rates")
	}
	if meter.frame(now.Add(time.Minute)).Valid {
		t.Fatal("stale rates")
	}
	meter.observe(core.Activity{}, now.Add(4*time.Second), true)
	if meter.frame(now.Add(4 * time.Second)).Valid {
		t.Fatal("counter reset mistaken for transfer")
	}
}
func TestTemporaryRulesOnlyForObservedFailures(t *testing.T) {
	now := time.Now()
	host := "sample.example.org"
	current := state{Node: &selection.Candidate{ID: "ok"}, Failures: []failure{{Host: host, Count: 1}}}
	if suggestTemporary(current, host, now) != nil {
		t.Fatal("single failure")
	}
	current.Failures[0].Count++
	list := suggestTemporary(current, host, now)
	if len(list) != 1 || suggestTemporary(current, "other.example.org", now) != nil {
		t.Fatal("unobserved destination")
	}
	rules, kept := effectiveRules(nil, list, now)
	if len(kept) != 1 || len(rules) != 1 || rules[0].Group != routing.GroupProxy || rules[0].Kind != routing.KindExact {
		t.Fatal("unexpected temporary rule")
	}
	if r, _ := effectiveRules(nil, list, now.Add(30*time.Minute)); len(r) != 0 {
		t.Fatal("stale temporary rule")
	}
	if r, k := effectiveRules(rules, list, now); len(k) != 0 || len(r) != 1 {
		t.Fatal("permanent rule shadowed")
	}
}
func TestSnapshotResetsDeltaBaseline(t *testing.T) {
	s := statusStream{enabled: true}
	next := state{State: "running", Grouped: true, SourceRevision: 8, Groups: []groupState{{Group: routing.GroupProxy, Nodes: []selection.Candidate{{ID: "fresh"}}}}}
	s.frame(next)
	if !s.frame(next).ReuseNodes {
		t.Fatal("missing baseline")
	}
	s.previous = state{}
	next.Resumed = true
	frame := s.frame(next)
	if frame.ReuseNodes || !frame.Resumed || len(frame.Groups[0].Nodes) != 1 {
		t.Fatal("snapshot omitted nodes")
	}
}
