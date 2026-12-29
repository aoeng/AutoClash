package main

import (
	"slices"
	"time"

	"autoclash/apps/desktop/internal/session"
)

// Bound the total number of history points carried in every checkpoint.
// Current health and scheduling decisions are independent of display history.
func boundedHistory(history []measurementSample, count int) []measurementSample {
	limit := min(sampleHistoryLimit, max(1, 40000/max(1, count)))
	return history[:min(len(history), limit)]
}

// A manual sweep spans many private probe rounds. Its start time is the
// boundary between prior observations and work already committed this sweep.
// No credentials, cursors or outbound choices are shared between rounds.
type sweepProgress struct {
	Total   int `json:"scan_total,omitempty"`
	Checked int `json:"scan_checked,omitempty"`
}

// A user refresh replaces the discovery batch, not an in-flight failure
// review. Eligibility is checked again before accepting its replacement.
func (a *adaptiveSession) requestSweep() {
	a.pool.retain(nil)
	a.resumeSweep = time.Time{}
	a.force, a.next = true, time.Time{}
	if a.cancel != nil {
		a.cancel()
	}
}

func (a *adaptiveSession) hasUnmeasured(now time.Time) bool {
	for _, src := range a.request.Sources {
		item := a.inventory[src.ID]
		if !freshSample(item.updated, now) || item.review.Deferred() && !item.needsReview(now, time.Time{}) {
			continue
		}
		for _, node := range item.nodes {
			id := node.Node.Fingerprint
			if !a.request.Policy.Blocked[id] && a.health[id].at.IsZero() {
				return true
			}
		}
	}
	return false
}

func pendingBatch(nodes []session.AggregatedNode, health map[string]healthSample, options *probeOptions, now time.Time) ([]session.AggregatedNode, sweepProgress) {
	var due, pending []session.AggregatedNode
	var progress sweepProgress
	for _, item := range nodes {
		id := item.Node.Fingerprint
		if options.policy.Blocked[id] {
			continue
		}
		h := health[id]
		progress.Total++
		if options.force {
			if options.since.IsZero() || h.at.Before(options.since) {
				pending = append(pending, item)
			}
			continue
		}
		if h.at.IsZero() {
			pending = append(pending, item)
		}
		if !now.Before(h.next) {
			due = append(due, item)
		}
	}
	progress.Checked = progress.Total - len(pending)
	if options.force {
		return pending, progress
	}
	if len(pending) > 0 && !options.first && !options.reduced {
		options.discover = true
		return pending, progress
	}
	return due, sweepProgress{}
}

// Preserve priority within a source, but interleave sources by depth so a
// 20k entry feed cannot occupy the whole first batch. Shared IDs occur once.
func spreadSources(due []session.AggregatedNode, limit int) []session.AggregatedNode {
	if len(due) <= 1 {
		return due
	}
	index := make(map[string]int)
	var queues [][]session.AggregatedNode
	for _, n := range due {
		key := ""
		if len(n.SourceIDs) > 0 {
			key = n.SourceIDs[0]
		}
		i, ok := index[key]
		if !ok {
			i = len(queues)
			index[key] = i
			queues = append(queues, nil)
		}
		queues[i] = append(queues[i], n)
	}
	out := make([]session.AggregatedNode, 0, min(limit, len(due)))
	for len(out) < cap(out) {
		for i, q := range queues {
			if len(q) == 0 {
				continue
			}
			out = append(out, q[0])
			queues[i] = q[1:]
			if len(out) == cap(out) {
				break
			}
		}
		queues = slices.DeleteFunc(queues, func(q []session.AggregatedNode) bool { return len(q) == 0 })
	}
	return out
}

func (r backgroundResult) continuing() bool {
	return !r.failed && (r.more || r.sweep.Total > 0 && r.sweep.Checked < r.sweep.Total)
}

// Saved reports are always checkpoints. Only the live copy advertises
// continuing work, so an interrupted scan cannot look active after restart.
func (r backgroundResult) checkpoint(report measurement) measurement {
	report.Stage = "preparing"
	report.Completed, report.Total = 0, 0
	report.sweepProgress = r.sweep
	report.HistorySaved = false
	return report
}
