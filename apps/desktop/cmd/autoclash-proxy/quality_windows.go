package main

import (
	"time"

	"autoclash/apps/desktop/internal/feedquality"
	"autoclash/apps/desktop/internal/session"
)

// Download workers own validators and membership. Only the session owner
// may advance quality, even if a slow download began before a probe.
func acceptDownload(inventory map[string]sourceInventory, id string, item sourceInventory) {
	item.review = inventory[id].review
	inventory[id] = item
}

func (item sourceInventory) windowStart(manual time.Time) time.Time {
	if !manual.IsZero() {
		return manual
	}
	if item.review.Deferred() {
		return item.review.Retry()
	}
	return item.updated
}

func (item sourceInventory) needsReview(now, manual time.Time) bool {
	start := item.windowStart(manual)
	return item.failures == 0 && len(item.nodes) > 0 && !start.After(now) && start.After(item.review.Reviewed)
}

type qualityWindow struct {
	since time.Time
	ids   []string
}

func (w qualityWindow) count(h map[string]healthSample) (passed, tested int) {
	for _, id := range w.ids {
		sample := h[id]
		if sample.at.Before(w.since) {
			continue
		}
		tested++
		if sample.tries == 0 && sample.check != nil && !sample.check.At.Before(w.since) {
			passed++
		}
	}
	return
}

type qualityPlan struct {
	windows map[string]qualityWindow
	pending map[string]bool
}

// Sampling precedes discovery, including when a first-success burst or a
// lightweight batch returns too early to finish all 30 checks. Rebuild the
// same sample from stable membership, counting a shared fingerprint once.
func planQuality(nodes []session.AggregatedNode, inventory map[string]sourceInventory, health map[string]healthSample, policy nodePolicy, manual, now time.Time) qualityPlan {
	p := qualityPlan{map[string]qualityWindow{}, map[string]bool{}}
	for id, item := range inventory {
		if freshSample(item.updated, now) && item.needsReview(now, manual) {
			p.windows[id] = qualityWindow{since: item.windowStart(manual)}
		}
	}
	if len(p.windows) == 0 {
		return p
	}
	for _, node := range nodes {
		key := node.Node.Fingerprint
		if policy.Blocked[key] {
			continue
		}
		for _, src := range node.SourceIDs {
			if w, ok := p.windows[src]; ok {
				w.ids = append(w.ids, key)
				p.windows[src] = w
			}
		}
	}
	for src, w := range p.windows {
		w.ids = inventory[src].review.Sample(w.ids)
		p.windows[src] = w
		for _, id := range w.ids {
			if health[id].at.Before(w.since) {
				p.pending[id] = true
			}
		}
	}
	return p
}

func (p qualityPlan) candidates(nodes []session.AggregatedNode, inventory map[string]sourceInventory, health map[string]healthSample, opts *probeOptions, now time.Time) ([]session.AggregatedNode, sweepProgress) {
	// Explicit refresh is exhaustive. Its progress always covers every
	// enabled, unblocked fingerprint, including after the sampling phase.
	if opts.force {
		due, progress := pendingBatch(nodes, health, opts, now)
		if len(p.pending) > 0 {
			pick := due[:0]
			for _, n := range due {
				if p.pending[n.Node.Fingerprint] {
					pick = append(pick, n)
				}
			}
			due = pick
		}
		return due, progress
	}
	filtered := nodes[:0]
	for _, n := range nodes {
		id := n.Node.Fingerprint
		if opts.policy.Blocked[id] {
			continue
		}
		if len(p.pending) > 0 {
			if p.pending[id] {
				filtered = append(filtered, n)
			}
			continue
		}
		// A healthy co-owner, an explicit favorite or a working exit must
		// remain eligible even if another source is in its cooldown.
		available := opts.policy.Favorites[id] || health[id].check != nil || opts.ranks[id] > 0
		if available || !deferredBySources(n.SourceIDs, inventory) {
			filtered = append(filtered, n)
		}
	}
	if len(p.pending) > 0 {
		opts.discover = !opts.first && !opts.reduced
		return filtered, sweepProgress{}
	}
	return pendingBatch(filtered, health, opts, now)
}

// Ambiguous losses get one short, rotating recheck. Avoid declaring a
// network outage on the strength of one failed HTTPS node or a shared ID.
func (p qualityPlan) inconclusive(health map[string]healthSample) map[string]bool {
	retry := map[string]bool{}
	failed := map[string]bool{}
	distinct := map[string]bool{}
	largest := 0
	working := false
	for src, w := range p.windows {
		passed, tested := w.count(health)
		working = working || passed > 0
		if passed > 0 || tested < 3 {
			continue
		}
		dns, transport := 0, 0
		for _, id := range w.ids {
			h := health[id]
			if h.at.Before(w.since) {
				continue
			}
			switch h.failure {
			case "resolve":
				dns++
			case "timeout", "https probe failed", "unreachable":
				transport++
				distinct[id] = true
			}
		}
		if dns == tested {
			retry[src] = true
		}
		if transport == tested {
			failed[src] = true
			largest = max(largest, transport)
		}
	}
	if !working && len(failed) >= 2 && len(distinct) >= 6 && len(distinct) > largest {
		for src := range failed {
			retry[src] = true
		}
	}
	return retry
}

func (p qualityPlan) commit(inventory map[string]sourceInventory, health map[string]healthSample, round string, now time.Time) bool {
	partial := false
	retry := p.inconclusive(health)
	for src, w := range p.windows {
		passed, tested := w.count(health)
		if tested != len(w.ids) {
			partial = true
			continue
		}
		item := inventory[src]
		if retry[src] && item.review.Recheck.IsZero() {
			item.review.Reviewed = now
			item.review.Recheck = now.Add(feedquality.RecheckDelay)
		} else {
			item.review = item.review.Complete(round, passed, tested, now)
		}
		inventory[src] = item
	}
	return partial
}

// A complete manual run can overrule an unlucky initial sample. It must
// never add a second strike for the same subscription refresh.
func restoreRecovered(inventory map[string]sourceInventory, health map[string]healthSample, policy nodePolicy, since time.Time) {
	for id, item := range inventory {
		if !item.review.Deferred() || item.failures != 0 || item.review.Reviewed.Before(since) {
			continue
		}
		tested, passed := 0, 0
		for _, n := range item.nodes {
			key := n.Node.Fingerprint
			h := health[key]
			if policy.Blocked[key] || h.at.Before(since) {
				continue
			}
			tested++
			if h.check != nil && h.tries == 0 {
				passed++
			}
		}
		if tested > 0 && !feedquality.Poor(passed, tested) {
			item.review.LowRounds = 0
			item.review.Recheck = time.Time{}
			inventory[id] = item
		}
	}
}

// A healthy co-owner can still schedule a node from a resting feed.
func deferredBySources(ids []string, inventory map[string]sourceInventory) bool {
	if len(ids) == 0 {
		return false
	}
	for _, id := range ids {
		if !inventory[id].review.Deferred() {
			return false
		}
	}
	return true
}

func rememberSuccess(inventory map[string]sourceInventory, health map[string]healthSample, due []session.AggregatedNode) {
	for _, n := range due {
		h := health[n.Node.Fingerprint]
		if h.tries > 0 || h.check == nil {
			continue
		}
		for _, src := range n.SourceIDs {
			item := inventory[src]
			if h.check.At.After(item.review.LastSuccess) {
				item.review.LastSuccess = h.check.At
				inventory[src] = item
			}
		}
	}
}

func (a *adaptiveSession) acceptReviews(completed map[string]sourceInventory) {
	for id, result := range completed {
		item, ok := a.inventory[id]
		if ok && item.updated.Equal(result.updated) && item.failed.Equal(result.failed) {
			item.review = result.review
			a.inventory[id] = item
		}
	}
}

func enoughHealthy(health map[string]healthSample, policy nodePolicy, now time.Time) bool {
	n := 0
	for id, h := range health {
		if !policy.Blocked[id] && h.check != nil && h.tries == 0 && freshSample(h.check.At, now) {
			n++
			if n >= feedquality.Enough {
				return true
			}
		}
	}
	return false
}

func (a *adaptiveSession) restAfterBatch(now time.Time) bool {
	if !enoughHealthy(a.health, a.request.Policy, now) {
		return false
	}
	for _, item := range a.inventory {
		if freshSample(item.updated, now) && item.needsReview(now, time.Time{}) {
			return false
		}
	}
	return true
}

func (a *adaptiveSession) pace(now time.Time) {
	if a.restAfterBatch(now) && a.next.Before(now.Add(feedquality.Rest)) {
		a.next = now.Add(feedquality.Rest)
	}
}
