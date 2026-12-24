package main

import (
	"context"
	"slices"
	"sync"
	"time"

	"autoclash/apps/desktop/internal/core"
	"autoclash/apps/desktop/internal/probe"
	"autoclash/apps/desktop/internal/routing"
	"autoclash/apps/desktop/internal/session"
)

const (
	hotCount       = 3
	candidateCount = 24
	failureWindow  = 10 * time.Second
	reviewCooldown = 30 * time.Second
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
	for _, node := range group.Nodes {
		if node.ID == p.primary {
			continue
		}
		if len(p.hot) < hotCount {
			p.hot = append(p.hot, node.ID)
		} else {
			p.candidates = append(p.candidates, node.ID)
			if len(p.candidates) == candidateCount {
				break
			}
		}
	}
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

func (a *adaptiveSession) cancelReview() {
	if a.review != nil {
		a.review.cancel()
		a.review = nil
	}
}

func (a *adaptiveSession) reviewFailure(ctx context.Context, client *core.ControlClient, group routing.Group, now time.Time) {
	if a.review != nil || a.force || a.forcedRunning || a.deferred {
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
		if len(p.hot) == 0 {
			// No safe failover target: move regular verification forward.
			a.expedite(p.primary)
			return
		}
		call, cancel := context.WithTimeout(ctx, 3*time.Second)
		job := &checkJob{cancel: cancel, ready: make(chan checkResult, 1)}
		a.review = job
		result := checkResult{round: a.round, group: group, primary: p.primary, started: now}
		go func() {
			defer cancel()
			job.ready <- verifyPool(call, result, p, func(ctx context.Context, id string) bool {
				probeCtx, stop := context.WithTimeout(ctx, 1200*time.Millisecond)
				defer stop()
				_, ok, err := client.Delay(probeCtx, "", id, "https://www.gstatic.com/generate_204", 1100*time.Millisecond)
				return ok && err == nil && probeCtx.Err() == nil
			})
		}()
		return
	}
}

func verifyPool(ctx context.Context, result checkResult, p nodePool, check func(context.Context, string) bool) checkResult {
	// Probe backups in parallel with the primary. A second independent
	// failure is required, and only a verified group member can take over.
	available := make([]bool, len(p.hot))
	var checks sync.WaitGroup
	for i, id := range p.hot {
		checks.Go(func() { available[i] = check(ctx, id) })
	}
	result.healthy = check(ctx, p.primary)
	if !result.healthy && ctx.Err() == nil {
		result.healthy = check(ctx, p.primary)
	}
	checks.Wait()
	if !result.healthy && ctx.Err() == nil {
		for i, id := range p.hot {
			if available[i] {
				result.replacement = id
				break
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

// Revalidate both ends after the asynchronous check. Changes to a round,
// user choice, observed traffic or eligibility invalidate the proposed move.
func (a *adaptiveSession) acceptReview(result checkResult, now time.Time) bool {
	if a.round != result.round || result.healthy || a.force || a.forcedRunning || a.deferred ||
		now.Sub(result.started) > 3*time.Second || a.traffic[result.primary].lastData.After(result.started) {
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
		if !slices.Contains(poolFor(slot).hot, result.replacement) || a.expired(a.plan.states, now) {
			return false
		}
		old := a.health[result.primary]
		old = recordProbeFailure(result.primary, old, "timeout", now)
		old.check = nil
		a.health[result.primary] = old
		a.confirmedReplacement = result
		return true
	}
	return false
}
