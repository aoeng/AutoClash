package main

import (
	"strconv"
	"testing"
	"time"

	"autoclash/apps/desktop/internal/feedquality"
	"autoclash/apps/desktop/internal/session"
	"autoclash/apps/desktop/internal/subscription"
)

func TestQualityGateSamplingCooldownAndRecovery(t *testing.T) {
	now := time.Now()
	item := sourceInventory{updated: now}
	for i := range 20000 {
		item.nodes = append(item.nodes, subscription.RuntimeNode{Node: subscription.Node{Fingerprint: strconv.Itoa(i)}})
	}
	inv := map[string]sourceInventory{"big": item}
	sources := []source{{ID: "big"}}
	h := map[string]healthSample{}
	policy := nodePolicy{Blocked: map[string]bool{"0": true}}
	a := adaptiveSession{request: command{Sources: sources, Policy: policy}, inventory: inv, health: h}
	planAt := func(at time.Time, manual bool) (qualityPlan, []session.AggregatedNode, sweepProgress) {
		groups, _ := inventoryNodes(sources, inv, at)
		nodes := session.Aggregate(groups)
		opt := probeOptions{policy: policy, force: manual}
		if manual {
			opt.since = at
		}
		p := planQuality(nodes, inv, h, policy, opt.since, at)
		due, progress := p.candidates(nodes, inv, h, &opt, at)
		return p, due, progress
	}
	for i := range 4 {
		p, due, _ := planAt(now, false)
		if len(due) != 30 || p.pending["0"] {
			t.Fatalf("sample %d: %d", i, len(due))
		}
		for j, n := range due {
			id := n.Node.Fingerprint
			h[id] = healthSample{at: now, tries: 1}
			if i == 3 && j < 2 {
				h[id] = healthSample{at: now, check: &recoveryHTTPS{At: now, Latency: 123}}
			}
			if j == 7 {
				if !p.commit(inv, h, strconv.Itoa(i), now) || inv["big"].review.LowRounds != i {
					t.Fatal("partial batch penalized")
				}
				_, rest, _ := planAt(now, false)
				if len(rest) != 22 {
					t.Fatalf("partial sample repeated: %d", len(rest))
				}
			}
		}
		rememberSuccess(inv, h, due)
		if p.commit(inv, h, strconv.Itoa(i), now) {
			t.Fatal("complete batch treated as partial")
		}
		r := inv["big"].review
		if i == 3 {
			if r.LowRounds != 0 || !r.LastSuccess.Equal(now) || !a.hasDueNodes(now) {
				t.Fatal("successful retest not released")
			}
			break
		}
		if r.LowRounds != i+1 || r.Reduced() != (i == 2) {
			t.Fatal("wrong streak")
		}
		now = now.Add(time.Second)
		_, auto, _ := planAt(now, false)
		if len(auto) != 0 || a.hasDueNodes(now) || a.hasUnmeasured(now) {
			t.Fatal("automatic cooldown ignored")
		}
		_, manual, progress := planAt(now, true)
		if len(manual) != 30 || progress.Total != 19999 {
			t.Fatal("manual probe did not bypass cooldown")
		}
		now = r.Retry()
	}
}

func TestQualityManualOverrideAndSharedNodes(t *testing.T) {
	now := time.Now()
	weak := sourceInventory{updated: now, review: feedquality.Review{LowRounds: 3, Reviewed: now}}
	good := sourceInventory{updated: now, review: feedquality.Review{Reviewed: now}}
	inv := map[string]sourceInventory{"a": weak, "b": good}
	h := map[string]healthSample{}
	nodes := []session.AggregatedNode{}
	for i, ids := range [][]string{{"a"}, {"a", "b"}, {"a"}, {"a"}} {
		id := strconv.Itoa(i)
		node := subscription.Node{Fingerprint: id}
		weak.nodes = append(weak.nodes, subscription.RuntimeNode{Node: node})
		nodes = append(nodes, session.AggregatedNode{Node: node, SourceIDs: ids})
	}
	inv["a"] = weak
	h["3"] = healthSample{at: now, check: &recoveryHTTPS{At: now}}
	opts := probeOptions{reduced: true, policy: nodePolicy{Favorites: map[string]bool{"2": true}}}
	due, _ := (qualityPlan{}).candidates(nodes, inv, h, &opts, now)
	if len(due) != 3 || due[0].Node.Fingerprint != "1" {
		t.Fatal("shared, favorite or working node suppressed")
	}
	restoreRecovered(inv, h, opts.policy, now)
	if inv["a"].review.LowRounds != 0 {
		t.Fatal("manual success did not recover")
	}
	a := adaptiveSession{inventory: inv}
	later := weak
	later.updated = now.Add(time.Second)
	a.acceptReviews(map[string]sourceInventory{"a": later})
	if a.inventory["a"].review.LowRounds != 0 {
		t.Fatal("stale round applied")
	}
	acceptDownload(inv, "a", later)
	if inv["a"].review.LowRounds != 0 {
		t.Fatal("late download reverted quality")
	}
}

func TestQualityPacesOnlyFreshAvailableNodes(t *testing.T) {
	now := time.Now()
	a := adaptiveSession{health: map[string]healthSample{}}
	for i := range feedquality.Enough {
		a.health[strconv.Itoa(i)] = healthSample{check: &recoveryHTTPS{At: now}}
	}
	a.pace(now)
	if !a.next.Equal(now.Add(time.Minute)) || a.restAfterBatch(now.Add(2*time.Hour)) {
		t.Fatal("wrong healthy reserve")
	}
	a.request.Policy.Blocked = map[string]bool{"0": true}
	if a.restAfterBatch(now) {
		t.Fatal("blocked nodes counted")
	}
	opts := probeOptions{stocked: true, discover: true}
	if opts.batchLimit() != 32 || opts.params("network", "round").Concurrency != 4 {
		t.Fatal("work was not throttled")
	}
	opts.force = true
	if opts.batchLimit() != initializationBatch {
		t.Fatal("manual refresh slowed")
	}
}
