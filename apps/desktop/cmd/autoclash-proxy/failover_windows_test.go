package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"autoclash/apps/desktop/internal/core"
	"autoclash/apps/desktop/internal/routing"
	"autoclash/apps/desktop/internal/selection"
	"autoclash/apps/desktop/internal/session"
	"autoclash/apps/desktop/internal/subscription"
)

func TestStandbySourceDiversityPreservesTopRank(t *testing.T) {
	group := groupState{
		Node:   &selection.Candidate{ID: "main"},
		Nodes:  []selection.Candidate{{ID: "top"}, {ID: "same"}, {ID: "main"}, {ID: "shared"}, {ID: "other"}},
		owners: map[string][]string{"main": {"a"}, "top": {"a"}, "same": {"a"}, "shared": {"a", "b"}, "other": {"c"}},
	}
	p := poolFor(group)
	if !slices.Equal(p.hot, []string{"top", "shared", "other"}) || !slices.Equal(p.candidates, []string{"same"}) {
		t.Fatalf("unexpected standby tiers: %+v", p)
	}
	group.owners = nil
	if !slices.Equal(poolFor(group).hot, []string{"top", "same", "shared"}) {
		t.Fatal("missing owner metadata must preserve rank order")
	}
}

func TestReviewPreemptsManualSweepDuringDeferredReload(t *testing.T) {
	var first, second atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/proxies/standby/delay" {
			_, _ = w.Write([]byte(`{"delay":24}`))
			return
		}
		if r.URL.Path == "/proxies/primary/delay" {
			switch r.URL.Query().Get("url") {
			case primaryCheckURL:
				first.Add(1)
			case alternateCheckURL:
				second.Add(1)
			}
		}
		http.Error(w, "timeout", http.StatusGatewayTimeout)
	}))
	defer server.Close()
	client := core.NewControlClient(server.URL, "")
	nodes := []selection.Candidate{{ID: "primary"}, {ID: "standby"}, {ID: "stale"}}
	group := groupState{Group: routing.GroupProxy, Node: &nodes[0], Nodes: nodes, Manual: true}
	now := time.Now()
	a := newAdaptive(command{round: "live"}, nil, nil, "net", nil, groupPlan{states: []groupState{group}}, now)
	a.deferred, a.forcedRunning = true, true
	for _, id := range []string{"primary", "standby"} {
		a.health[id] = healthSample{check: &recoveryHTTPS{At: now}}
	}
	a.reviewFailure(t.Context(), client, group.Group, now.Add(-time.Second))
	if a.review != nil {
		t.Fatal("one dial failure started a review")
	}
	a.reviewFailure(t.Context(), client, group.Group, now)
	if a.review == nil {
		t.Fatal("manual refresh or deferred reload blocked review")
	}
	defer a.cancelReview()
	select {
	case result := <-a.review.ready:
		if first.Load() != 1 || second.Load() != 1 || result.replacement != "standby" {
			t.Fatal("did not verify both targets and the live standby")
		}
		a.plan.states[0].owners = map[string][]string{"primary": {"feed"}, "standby": {"feed"}}
		item := sourceInventory{updated: now, nodes: []subscription.RuntimeNode{{Node: subscription.Node{Fingerprint: "primary"}}}}
		a.inventory["feed"] = item
		if a.acceptReview(result, time.Now()) {
			t.Fatal("retired standby remained eligible during deferred reload")
		}
		item.nodes = append(item.nodes, subscription.RuntimeNode{Node: subscription.Node{Fingerprint: "standby"}})
		a.inventory["feed"] = item
		if !a.acceptReview(result, time.Now()) || !a.health["primary"].history[0].ConfirmedFailure {
			t.Fatal("unrelated expired standby blocked confirmed failover")
		}
	case <-time.After(reviewTimeout + time.Second):
		t.Fatal("review missed its deadline")
	}
}

func TestVerifiedStandbyCancelsUnneededChecks(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	stopped := make(chan struct{})
	p := nodePool{primary: "broken", hot: []string{"first", "slow"}}
	result := verifyPool(ctx, checkResult{}, p, func(call context.Context, id string) bool {
		if id == "slow" {
			<-call.Done()
			close(stopped)
		}
		return id == "first"
	})
	if result.replacement != "first" {
		t.Fatal("blocked on lower-ranked standby")
	}
	select {
	case <-stopped:
	case <-ctx.Done():
		t.Fatal("unused probe was not canceled")
	}
}

func TestRefreshPreservesInFlightReview(t *testing.T) {
	task, stop := context.WithCancel(t.Context())
	defer stop()
	review, cancel := context.WithCancel(t.Context())
	defer cancel()
	a := adaptiveSession{cancel: stop, review: &checkJob{cancel: cancel}, resumeSweep: time.Now(), next: time.Now()}
	a.requestSweep()
	if !a.force || !a.next.IsZero() || !a.resumeSweep.IsZero() || task.Err() == nil || review.Err() != nil || a.review == nil {
		t.Fatal("refresh must cancel discovery without interrupting failure review")
	}
}

func TestPreemptionDetachesBufferedBackgroundAndRespectsCancel(t *testing.T) {
	job, cancel := context.WithCancel(t.Context())
	defer cancel()
	ready := make(chan backgroundResult, 1)
	ready <- backgroundResult{round: "obsolete"}
	a := &adaptiveSession{job: job, cancel: cancel, ready: ready, changes: make(chan measurement, 1)}
	a.preemptProbes()
	if job.Err() == nil || a.ready != nil || a.changes != nil || a.cancel != nil {
		t.Fatal("ordinary buffered round remained attached")
	}
	a.forcedRunning, a.cancel = true, cancel
	a.preemptProbes()
	if a.manualBatch.interrupted || !a.resumeSweep.IsZero() {
		t.Fatal("explicitly canceled manual scan was scheduled to resume")
	}
}

func TestPreemptedSweepRetainsOnlyDownloadsAndCommittedWork(t *testing.T) {
	job, cancel := context.WithCancel(t.Context())
	defer cancel()
	probes, interrupt := context.WithCancel(job)
	defer interrupt()
	now := time.Now()
	a := newAdaptive(command{round: "current"}, nil, nil, "net", nil, groupPlan{}, now)
	a.job, a.cancel, a.forcedRunning, a.manualBatch.cancel = job, cancel, true, interrupt
	a.health["done"] = healthSample{at: now}
	a.health["failed"] = healthSample{at: now, failure: "timeout"}
	a.preemptProbes()
	if probes.Err() == nil || job.Err() != nil || !a.manualBatch.interrupted {
		t.Fatal("preemption must cancel probes without canceling downloads")
	}
	inventory := map[string]sourceInventory{"a": {updated: now}}
	options := probeOptions{force: true, refresh: true, probeCtx: probes, since: now.Add(-time.Minute)}
	result := runBackground(job, "", nil, "net", inventory, nil, nil, options, nil, nil, nil)
	result.inventory["a"] = sourceInventory{failed: now}
	result.health = map[string]healthSample{"failed": {check: &recoveryHTTPS{At: now}}}
	a.resumeInterrupted(result)
	if !a.resumeSweep.Equal(options.since) || !a.inventory["a"].updated.Equal(now) || a.health["failed"].check != nil || a.round != "current" {
		t.Fatal("interrupted round overwrote confirmed state or lost its download checkpoint")
	}
	var all []session.AggregatedNode
	for _, id := range []string{"done", "failed", "remaining"} {
		all = append(all, session.AggregatedNode{Node: subscription.Node{Fingerprint: id}})
	}
	due, progress := pendingBatch(all, a.health, &probeOptions{force: true, since: a.resumeSweep}, now)
	if progress.Checked != 2 || len(due) != 1 || due[0].Node.Fingerprint != "remaining" {
		t.Fatal("resume discarded previously committed work")
	}
}

func TestSelectorFailoverKeepsGameAndManualChoice(t *testing.T) {
	slot := func(group routing.Group, id string, manual bool, ids ...string) groupState {
		s := groupState{Group: group, Manual: manual}
		for _, name := range ids {
			s.Nodes = append(s.Nodes, selection.Candidate{ID: name})
		}
		s.Node = &selection.Candidate{ID: id}
		return s
	}
	old := groupPlan{
		states: []groupState{
			slot(routing.GroupProxy, "a", true, "a", "b"),
			slot(routing.GroupGame, "g", false, "g", "h"),
			slot(routing.GroupDownload, "d", true, "d", "e"),
		},
		members: map[routing.Group][]string{routing.GroupProxy: {"a", "b"}, routing.GroupGame: {"g", "h"}, routing.GroupDownload: {"d", "e"}},
	}
	desired := groupPlan{states: []groupState{
		slot(routing.GroupProxy, "b", false, "new", "b"),
		slot(routing.GroupGame, "h", false, "h", "g"),
		slot(routing.GroupDownload, "e", false, "e", "d"),
	}}
	a := &adaptiveSession{plan: old}
	move := checkResult{group: routing.GroupProxy, primary: "a", replacement: "b"}
	next, deferred := a.selectorFailover(desired, move)
	if !deferred || a.needsReload(nil, next) || next.states[0].Manual || len(next.states[0].Nodes) != 1 || nodeChoice(next.states[0]) != "b" {
		t.Fatal("fast path requires a loaded and eligible standby")
	}
	if nodeChoice(next.states[1]) != "g" || nodeChoice(next.states[2]) != "d" || !next.states[2].Manual {
		t.Fatal("unrelated game or user selection changed")
	}
	var writes atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/proxies/"+core.SelectorName(routing.GroupProxy, groupName) {
			t.Errorf("unexpected control operation: %s", r.URL.Path)
		}
		if r.Method == http.MethodPut {
			writes.Add(1)
			w.WriteHeader(http.StatusNoContent)
			return
		}
		_, _ = w.Write([]byte(`{"now":"b"}`))
	}))
	defer server.Close()
	engine := &core.Process{Client: core.NewControlClient(server.URL, "")}
	if ok, safe := a.apply(t.Context(), engine, old.states, nil, next); !ok || !safe || writes.Load() != 1 {
		t.Fatal("failover must touch only one selector")
	}
	a.plan = old
	desired.states[0] = slot(routing.GroupProxy, "new", false, "new")
	if _, deferred := a.selectorFailover(desired, move); deferred {
		t.Fatal("ineligible or unloaded standby bypassed normal replanning")
	}
}
