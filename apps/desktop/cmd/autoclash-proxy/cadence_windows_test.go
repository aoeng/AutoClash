package main

import (
	"strconv"
	"testing"
	"time"

	"autoclash/apps/desktop/internal/feedquality"
	"autoclash/apps/desktop/internal/selection"
	"autoclash/apps/desktop/internal/session"
	"autoclash/apps/desktop/internal/subscription"
)

func TestRescueUsesNewNodesAndStopsOnConnect(t *testing.T) {
	now := time.Now()
	item := sourceInventory{updated: now, review: feedquality.Review{Reviewed: now, LowRounds: 1}}
	a := adaptiveSession{request: command{Sources: []source{{ID: "source"}}}, inventory: map[string]sourceInventory{"source": item}, health: map[string]healthSample{}}
	var nodes []session.AggregatedNode
	for i := range 20000 {
		id := strconv.Itoa(i)
		nodes = append(nodes, session.AggregatedNode{Node: subscription.Node{Fingerprint: id}, SourceIDs: []string{"source"}})
		if i < 30 {
			a.health[id] = healthSample{at: now, tries: 1}
		}
	}
	if _, ok := a.nextRescue(now.Add(time.Second)); ok {
		t.Fatal("rescued too early")
	}
	for index, elapsed := range []time.Duration{2, 8, 23} {
		at := now.Add(elapsed * time.Second)
		r, ok := a.nextRescue(at)
		if !ok || r.attempts != index+1 {
			t.Fatalf("missing rescue %d", index)
		}
		opts := probeOptions{first: true, rescue: r, policy: nodePolicy{Blocked: map[string]bool{"30": true}}}
		batch := spreadSources(rescueBatch(nodes, a.inventory, a.health, opts, at), opts.batchLimit())
		if len(batch) != 24 {
			t.Fatal("rescue size")
		}
		for _, n := range batch {
			id := n.Node.Fingerprint
			if !a.health[id].at.IsZero() || opts.policy.Blocked[id] {
				t.Fatal("repeated or blocked node in rescue")
			}
			a.health[id] = healthSample{at: at, tries: 1}
		}
		a.plan.states = []groupState{{Node: &selection.Candidate{ID: "connected"}}}
		if _, ok := a.nextRescue(at); ok {
			t.Fatal("rescue continued after connection")
		}
		a.plan.states = nil
		a.rescue = r
	}
	if _, ok := a.nextRescue(now.Add(time.Minute)); ok || a.inventory["source"].review.LowRounds != 1 {
		t.Fatal("unbounded trials or extra quality strike")
	}
}

func TestShortlistReservationsWithBacklogAndManualProgress(t *testing.T) {
	now := time.Now()
	opts := probeOptions{force: true, since: now.Add(-time.Minute), ranks: map[string]int{"1": 3, "2": 2, "3": 1, "4": 2}, policy: nodePolicy{Blocked: map[string]bool{"4": true}}}
	var nodes []session.AggregatedNode
	health := map[string]healthSample{}
	for i := range 20000 {
		id := strconv.Itoa(i)
		nodes = append(nodes, session.AggregatedNode{Node: subscription.Node{Fingerprint: id}, SourceIDs: []string{"source"}})
		if i > 0 && i <= 4 {
			at := now.Add(-47 * time.Second)
			health[id] = healthSample{at: at, check: &recoveryHTTPS{At: at}, next: now.Add(7 * time.Minute)}
		}
	}
	a := adaptiveSession{health: health}
	if !a.upkeepDue(opts.ranks, now) || reviewDue(health["3"], 1, now) || !reviewDue(health["3"], 1, now.Add(4*time.Minute)) {
		t.Fatal("promotion or candidate cadence was ignored")
	}
	overdue := scheduledReviews(nodes, health, opts, now)
	if len(overdue) != 2 || overdue[0].Node.Fingerprint != "1" || overdue[1].Node.Fingerprint != "2" {
		t.Fatal("missing priority reviews")
	}
	due, progress := pendingBatch(nodes, health, &opts, now)
	window, repeats := prependReviews(overdue, spreadSources(due, opts.batchLimit()), health, opts)
	if len(window) != 192 || repeats != 2 || progress.Checked != 3 || progress.Total != 19999 || window[0].Node.Fingerprint != "1" {
		t.Fatal("manual scan double counted or starved active routes")
	}
}

func TestUpkeepDefersHeavyProbes(t *testing.T) {
	now := time.Now()
	out := session.Outcome{Candidates: []selection.Candidate{{ID: "standby", ProbeSucceeded: true}, {ID: "primary", ProbeSucceeded: true}}}
	health := map[string]healthSample{}
	primary := map[string]bool{"primary": true}
	got := upkeepCapabilities(out, health, primary, now)
	if len(got.Candidates) != 1 || got.Candidates[0].ID != "primary" {
		t.Fatal("too many heavy checks or missed primary")
	}
	health["primary"] = healthSample{lastCapabilityAttempt: now}
	health["standby"] = healthSample{check: &recoveryHTTPS{UDPAt: now, DownloadAt: now}}
	if len(upkeepCapabilities(out, health, primary, now.Add(time.Minute)).Candidates) != 0 {
		t.Fatal("repeated heavy checks during HTTPS upkeep")
	}
}

func TestInconclusiveSampleRecheckedOnlyOnce(t *testing.T) {
	now := time.Now()
	p := qualityPlan{windows: map[string]qualityWindow{
		"one": {since: now, ids: []string{"1", "2", "3"}},
		"two": {since: now, ids: []string{"4", "5", "6"}},
		"dns": {since: now, ids: []string{"a", "b", "c"}},
	}}
	inv := map[string]sourceInventory{}
	health := map[string]healthSample{}
	for id, w := range p.windows {
		inv[id] = sourceInventory{updated: now}
		failure := "timeout"
		if id == "dns" {
			failure = "resolve"
		}
		for _, key := range w.ids {
			health[key] = healthSample{at: now, tries: 1, failure: failure}
		}
	}
	p.commit(inv, health, "r1", now)
	at := now.Add(feedquality.RecheckDelay)
	for id, item := range inv {
		if item.review.LowRounds != 0 || !item.review.Restore(now).Retry().Equal(at) || !item.review.Deferred() {
			t.Fatal("shared outage penalized")
		}
		w := p.windows[id]
		w.since = at
		p.windows[id] = w
		for _, key := range w.ids {
			h := health[key]
			h.at = at
			health[key] = h
		}
	}
	p.commit(inv, health, "r2", at)
	for _, item := range inv {
		if item.review.LowRounds != 1 || !item.review.Recheck.IsZero() {
			t.Fatal("repeated losses postponed forever")
		}
	}
}
