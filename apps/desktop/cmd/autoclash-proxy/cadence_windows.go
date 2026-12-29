package main

import (
	"slices"
	"time"

	"autoclash/apps/desktop/internal/session"
)

// Frequent HTTPS reviews must not repeat the full UDP and download suite.
// Budget at most one stale capability check per idle maintenance batch.
func upkeepCapabilities(out session.Outcome, health map[string]healthSample, primary map[string]bool, now time.Time) session.Outcome {
	best := -1
	for i, c := range out.Candidates {
		h := health[c.ID]
		if !c.ProbeSucceeded || now.Sub(h.lastCapabilityAttempt) < healthyProbeInterval {
			continue
		}
		if check := h.check; check != nil && now.Sub(check.UDPAt) < healthyProbeInterval && now.Sub(check.DownloadAt) < healthyProbeInterval {
			continue
		}
		if best < 0 || primary[c.ID] && !primary[out.Candidates[best].ID] {
			best = i
		}
	}
	if best < 0 {
		return session.Outcome{}
	}
	return session.Outcome{Candidates: out.Candidates[best : best+1]}
}

func checkInterval(rank int) time.Duration {
	switch rank {
	case 3:
		return 30 * time.Second
	case 2:
		return 45 * time.Second
	case 1:
		return 4 * time.Minute
	default:
		return healthyProbeInterval
	}
}

// Promotion to primary or standby must take effect before the old, slower
// deadline expires. A first failure still uses the existing retry backoff.
func reviewDue(h healthSample, rank int, now time.Time) bool {
	return rank > 0 && h.check != nil && (!now.Before(h.next) ||
		h.tries == 0 && !now.Before(h.check.At.Add(checkInterval(rank))))
}

func (a *adaptiveSession) upkeepDue(ranks map[string]int, now time.Time) bool {
	for id, rank := range ranks {
		if !a.request.Policy.Blocked[id] && reviewDue(a.health[id], rank, now) {
			return true
		}
	}
	return false
}

// Only a connected session may borrow time from the discovery queue.
// Intersect the shortlist with the latest authorized subscription snapshot.
func scheduledReviews(nodes []session.AggregatedNode, health map[string]healthSample, opts probeOptions, now time.Time) []session.AggregatedNode {
	if len(opts.ranks) == 0 || opts.stopped {
		return nil
	}
	var overdue []session.AggregatedNode
	for _, n := range nodes {
		id := n.Node.Fingerprint
		if !opts.policy.Blocked[id] && reviewDue(health[id], opts.ranks[id], now) {
			overdue = append(overdue, n)
		}
	}
	slices.SortStableFunc(overdue, func(a, b session.AggregatedNode) int {
		x, y := a.Node.Fingerprint, b.Node.Fingerprint
		if delta := opts.ranks[y] - opts.ranks[x]; delta != 0 {
			return delta
		}
		return health[x].at.Compare(health[y].at)
	})
	return overdue[:min(16, len(overdue))]
}

// Manual progress counts distinct fingerprints since the sweep began.
// Rechecking an already counted primary must not advance that counter.
func prependReviews(overdue, due []session.AggregatedNode, health map[string]healthSample, opts probeOptions) ([]session.AggregatedNode, int) {
	if len(overdue) == 0 {
		return due, 0
	}
	seen := make(map[string]bool, len(overdue))
	repeats := 0
	for _, n := range overdue {
		id := n.Node.Fingerprint
		seen[id] = true
		if !health[id].at.Before(opts.since) {
			repeats++
		}
	}
	for _, n := range due {
		if len(overdue) >= opts.batchLimit() {
			break
		}
		if !seen[n.Node.Fingerprint] {
			overdue = append(overdue, n)
		}
	}
	return overdue, repeats
}

type rescueSchedule struct {
	reviewed time.Time
	last     time.Time
	attempts int
}

func (a *adaptiveSession) nextRescue(now time.Time) (rescueSchedule, bool) {
	if len(a.plan.states) > 0 && a.plan.states[0].Node != nil {
		return rescueSchedule{}, false
	}
	var latest time.Time
	for _, src := range a.request.Sources {
		item := a.inventory[src.ID]
		if item.review.LowRounds > 0 && item.review.Recheck.IsZero() && freshSample(item.updated, now) &&
			now.Before(item.review.Retry()) && item.review.Reviewed.After(latest) {
			latest = item.review.Reviewed
		}
	}
	if latest.IsZero() {
		return rescueSchedule{}, false
	}
	r := a.rescue
	if !latest.Equal(r.reviewed) {
		r = rescueSchedule{reviewed: latest, last: latest}
	}
	delays := [...]time.Duration{2 * time.Second, 6 * time.Second, 15 * time.Second}
	if r.attempts >= len(delays) || now.Before(r.last.Add(delays[r.attempts])) {
		return rescueSchedule{}, false
	}
	r.last, r.attempts = now, r.attempts+1
	return r, true
}

// Prefer unseen nodes on resting feeds. For a tiny feed without alternatives,
// give it one final retry after the last delay. No rescue is a quality strike.
func rescueBatch(nodes []session.AggregatedNode, inventory map[string]sourceInventory, health map[string]healthSample, opts probeOptions, now time.Time) []session.AggregatedNode {
	var pending, retry []session.AggregatedNode
	for _, node := range nodes {
		id := node.Node.Fingerprint
		if opts.policy.Blocked[id] || !deferredBySources(node.SourceIDs, inventory) {
			continue
		}
		h := health[id]
		switch {
		case h.at.IsZero():
			pending = append(pending, node)
		case h.check == nil && (now.Sub(h.at) >= time.Minute || opts.rescue.attempts == 3 && now.Sub(h.at) >= 15*time.Second):
			retry = append(retry, node)
		}
	}
	if len(pending) > 0 {
		return pending
	}
	return retry
}
