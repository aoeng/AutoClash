package main

import (
	"context"
	"slices"
	"time"

	"autoclash/apps/desktop/internal/core"
	"autoclash/apps/desktop/internal/probe"
	"autoclash/apps/desktop/internal/routing"
	"autoclash/apps/desktop/internal/selection"
	"autoclash/apps/desktop/internal/session"
)

const (
	hotCount       = 3
	candidateCount = 16
	failureWindow  = 10 * time.Second
	reviewCooldown = 30 * time.Second
	reviewTimeout  = 3 * time.Second
)

// All tiers are views over the current verified group, never additional grants
// of eligibility. A manual selection can be anywhere in the ranked list.
type nodePool struct {
	primary         string
	hot, candidates []string
}

func poolFor(group groupState) nodePool {
	var p nodePool
	if group.Node != nil {
		p.primary = group.Node.ID
	}
	shortlist := make([]string, 0, hotCount+candidateCount)
	for _, node := range group.Nodes {
		if node.ID == p.primary {
			continue
		}
		shortlist = append(shortlist, node.ID)
		if len(shortlist) == cap(shortlist) {
			break
		}
	}
	// Keep the best ranked backup. Fill the other slots from independent
	// sources where possible, without promoting unverified or distant nodes.
	seen := make(map[string]bool)
	mark := func(id string) {
		for _, owner := range group.owners[id] {
			seen[owner] = true
		}
	}
	mark(p.primary)
	for i, id := range shortlist {
		if len(p.hot) < hotCount && (i == 0 || slices.ContainsFunc(group.owners[id], func(src string) bool { return !seen[src] })) {
			p.hot = append(p.hot, id)
			mark(id)
		} else {
			p.candidates = append(p.candidates, id)
		}
	}
	n := min(hotCount-len(p.hot), len(p.candidates))
	p.hot = append(p.hot, p.candidates[:n]...)
	p.candidates = p.candidates[n:]
	return p
}

func poolRanks(groups []groupState) map[string]int {
	ranks := make(map[string]int)
	for _, g := range groups {
		p := poolFor(g)
		if p.primary != "" {
			ranks[p.primary] = 3
		}
		for _, id := range p.hot {
			ranks[id] = max(2, ranks[id])
		}
		for _, id := range p.candidates {
			ranks[id] = max(1, ranks[id])
		}
	}
	return ranks
}

func orderProbes(due []session.AggregatedNode, options probeOptions, network string, history *probe.History, health map[string]healthSample, now time.Time) {
	quality := make(map[string]*recoveryHTTPS)
	if options.first {
		for _, n := range due {
			id := n.Node.Fingerprint
			if rate, latency, ok := history.RecentQuality(network, id, now); ok {
				quality[id] = &recoveryHTTPS{SuccessRate: rate, Latency: latency}
			}
		}
	}
	slices.SortStableFunc(due, func(a, b session.AggregatedNode) int {
		x, y := a.Node.Fingerprint, b.Node.Fingerprint
		if delta := options.ranks[y] - options.ranks[x]; delta != 0 {
			return delta
		}
		if options.policy.Favorites[x] != options.policy.Favorites[y] {
			if options.policy.Favorites[x] {
				return -1
			}
			return 1
		}
		if delta := health[x].tries - health[y].tries; delta != 0 {
			return delta
		}
		if options.first {
			if order := compareChecks(quality[x], quality[y]); order != 0 {
				return order
			}
		}
		if order := health[x].next.Compare(health[y].next); order != 0 {
			return order
		}
		if x < y {
			return -1
		}
		if x > y {
			return 1
		}
		return 0
	})
	// Keep room for discovery even if the shortlists span multiple groups.
	limit := options.batchLimit()
	if !options.force && !options.first && len(due) > limit {
		reserved := limit / 4
		for i := limit; i < len(due) && reserved > 0; i++ {
			if options.ranks[due[i].Node.Fingerprint] != 0 {
				continue
			}
			if options.ranks[due[limit-reserved].Node.Fingerprint] < 2 {
				due[limit-reserved], due[i] = due[i], due[limit-reserved]
			}
			reserved--
		}
	}
}

type trafficSignal struct {
	received                          int64
	lastData, lastFailure, nextReview time.Time
}

func (a *adaptiveSession) observeTraffic(received map[string]int64, now time.Time) {
	for id := range a.traffic {
		if _, ok := received[id]; !ok {
			delete(a.traffic, id)
		}
	}
	for id, value := range received {
		signal := a.traffic[id]
		if value > signal.received {
			signal.lastData = now
			signal.lastFailure = time.Time{}
			// Postpone ordinary checks only, without extending the verified TTL,
			// masking failures or delaying the first capability round.
			h := a.health[id]
			if h.check != nil && h.tries == 0 && !h.next.IsZero() && !h.next.Before(h.at.Add(healthyProbeInterval)) {
				limit := h.at.Add(12 * time.Minute)
				if next := now.Add(time.Minute); next.After(h.next) && next.Before(limit) {
					h.next = next
					a.health[id] = h
				}
			}
		}
		signal.received = value
		a.traffic[id] = signal
	}
}

func (s *trafficSignal) suspect(now time.Time) bool {
	if now.Before(s.nextReview) {
		return false
	}
	if s.lastFailure.IsZero() || now.Sub(s.lastFailure) > failureWindow {
		s.lastFailure = now
		return false
	}
	s.lastFailure = time.Time{}
	s.nextReview = now.Add(reviewCooldown)
	return true
}

type checkResult struct {
	group                       routing.Group
	round, primary, replacement string
	started                     time.Time
	healthy                     bool
}
type checkJob struct {
	cancel context.CancelFunc
	ready  chan checkResult
}

type manualBatch struct {
	cancel      context.CancelFunc
	interrupted bool
}

// Ordinary work can be detached. A manual sweep keeps its download phase
// and start time, but nothing about the pre-failure probe round is reusable.
func (a *adaptiveSession) preemptProbes() {
	if a.cancel == nil || a.job.Err() != nil {
		return
	}
	if a.forcedRunning {
		a.manualBatch.interrupted = true
		a.manualBatch.cancel()
		return
	}
	a.cancel()
	a.ready, a.changes, a.cancel = nil, nil, nil
	a.next = time.Time{}
}

func (a *adaptiveSession) resumeInterrupted(result backgroundResult) {
	if result.downloads != nil {
		a.inventory = result.downloads
	}
	a.resumeSweep = result.since
	a.next = time.Time{}
}

func (a *adaptiveSession) cancelReview() {
	if a.review != nil {
		a.review.cancel()
		a.review = nil
	}
}

func (a *adaptiveSession) reviewFailure(ctx context.Context, client *core.ControlClient, group routing.Group, now time.Time) {
	if a.review != nil {
		return
	}
	for _, slot := range a.plan.states {
		if slot.Group != group || slot.Node == nil {
			continue
		}
		p := poolFor(slot)
		signal := a.traffic[p.primary]
		check := signal.suspect(now)
		a.traffic[p.primary] = signal
		if !check {
			return
		}
		p.hot = slices.DeleteFunc(p.hot, func(id string) bool {
			return !a.reviewMember(slot, id, now)
		})
		if len(p.hot) == 0 {
			// No safe failover target: move regular verification forward.
			a.expedite(p.primary)
			return
		}
		call, cancel := context.WithTimeout(ctx, reviewTimeout)
		job := &checkJob{cancel: cancel, ready: make(chan checkResult, 1)}
		a.review = job
		result := checkResult{round: a.round, group: group, primary: p.primary, started: now}
		go func() {
			defer cancel()
			job.ready <- verifyPool(call, result, p, func(ctx context.Context, id string) bool {
				_, ok, err := verifyHTTPS(ctx, client, id, 0, true)
				return ok && err == nil && ctx.Err() == nil
			})
		}()
		return
	}
}

func verifyPool(ctx context.Context, result checkResult, p nodePool, check func(context.Context, string) bool) checkResult {
	// Each check already tries two independent HTTPS targets on failure.
	// Never double the deadline by repeating that whole sequence.
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	available := make([]chan bool, len(p.hot))
	for i, id := range p.hot {
		ready := make(chan bool, 1)
		available[i] = ready
		go func() { ready <- check(ctx, id) }()
	}
	result.healthy = check(ctx, p.primary)
	if result.healthy {
		return result
	}
	// Honor ranking without waiting for lower-ranked timeouts once a
	// preferable standby is known to work.
	for i, id := range p.hot {
		select {
		case <-ctx.Done():
			return result
		case ok := <-available[i]:
			if ok && ctx.Err() == nil {
				result.replacement = id
				return result
			}
		}
	}
	return result
}

func (a *adaptiveSession) expedite(id string) {
	sample, ok := a.health[id]
	if !ok {
		return
	}
	sample.next = time.Time{}
	a.health[id] = sample
	a.next = time.Time{}
}

// A deferred game reload can leave retired standbys physically installed.
// Inspect this node alone so another expired standby cannot veto a move.
func (a *adaptiveSession) reviewMember(slot groupState, id string, now time.Time) bool {
	slot.Nodes = []selection.Candidate{{ID: id}}
	if a.request.Policy.Blocked[id] || a.expired([]groupState{slot}, now) {
		return false
	}
	if len(slot.owners) == 0 {
		return true
	}
	for _, owner := range slot.owners[id] {
		item := a.inventory[owner]
		if !freshSample(item.updated, now) {
			continue
		}
		for _, node := range item.nodes {
			if node.Node.Fingerprint == id {
				return true
			}
		}
	}
	return false
}

// Revalidate both ends after the asynchronous check. Changes to a round,
// user choice, observed traffic or eligibility invalidate the proposed move.
func (a *adaptiveSession) acceptReview(result checkResult, now time.Time) bool {
	if a.round != result.round || result.healthy || now.Before(result.started) ||
		now.Sub(result.started) > reviewTimeout+time.Second || a.traffic[result.primary].lastData.After(result.started) {
		return false
	}
	for _, slot := range a.plan.states {
		if slot.Group != result.group || slot.Node == nil || slot.Node.ID != result.primary {
			continue
		}
		if result.replacement == "" {
			a.expedite(result.primary)
			return false
		}
		if !slices.Contains(poolFor(slot).hot, result.replacement) ||
			!a.reviewMember(slot, result.primary, now) || !a.reviewMember(slot, result.replacement, now) {
			return false
		}
		old := a.health[result.primary]
		old = recordProbeFailure(result.primary, old, "timeout", now)
		old.history[0].ConfirmedFailure = true
		old.check = nil
		a.health[result.primary] = old
		a.confirmedReplacement = result
		return true
	}
	return false
}
