package portable

import (
	"context"
	"time"

	"autoclash/apps/desktop/internal/feedquality"
	"autoclash/apps/desktop/internal/probe"
	"autoclash/apps/desktop/internal/session"
)

// The portable engines have one automatic scan on connection and explicit
// refreshes thereafter. All observations belong to the live connection.
type SourceStatus struct {
	feedquality.Review
	Count   int  `json:"count"`
	Tested  int  `json:"tested"`
	Passed  int  `json:"passed"`
	Average int  `json:"average_ms"`
	Reduced bool `json:"reduced,omitempty"`
}

type ScanPlan struct {
	Guard    *SweepGuard
	Priority string
	Manual   bool
	Previous map[string]SourceStatus
	Failed   map[string]bool
}

type ScanReport struct {
	Sources  map[string]SourceStatus
	Deferred map[string]bool
}

func (s *State) ApplyReport(report ScanReport) {
	s.Sources = report.Sources
	for i, node := range s.Inventory {
		if report.Deferred[node.ID] {
			s.Inventory[i].ProbeStatus = "deferred"
		}
	}
}

// Complete a fair sample before opening the rest of each feed. Both
// phases use the same private round, cancellation context and dedup set.
func Scan(ctx context.Context, groups []session.SourceNodes, params session.Params, history *probe.History, tester probe.Prober, plan ScanPlan) (session.Outcome, ScanReport, error) {
	nodes := session.Aggregate(groups)
	members := map[string][]string{}
	for _, n := range nodes {
		for _, id := range n.SourceIDs {
			members[id] = append(members[id], n.Node.Fingerprint)
		}
	}
	samples := map[string][]string{}
	selected := map[string]bool{}
	for id, ids := range members {
		samples[id] = plan.Previous[id].Sample(ids)
		if !plan.Manual {
			// Do not let hundreds of enabled feeds consume the entire
			// connection deadline. Shortened samples cannot demote a feed.
			limit := max(1, 240/max(1, len(members)))
			if len(samples[id]) > limit {
				samples[id] = samples[id][:limit]
			}
		}
		for _, key := range samples[id] {
			selected[key] = true
		}
	}
	if plan.Priority != "" {
		selected[plan.Priority] = true
	}
	filter := func(take map[string]bool) []session.SourceNodes {
		out := make([]session.SourceNodes, 0, len(groups))
		for _, g := range groups {
			row := session.SourceNodes{SourceID: g.SourceID}
			for _, n := range g.Nodes {
				if take[n.Fingerprint] {
					row.Nodes = append(row.Nodes, n)
				}
			}
			out = append(out, row)
		}
		if plan.Manual || len(out) < 2 {
			return out
		}
		// Keep the first workers spread over sources, including shared IDs.
		var interleaved []session.SourceNodes
		for {
			before := len(interleaved)
			for i, g := range out {
				if len(g.Nodes) == 0 {
					continue
				}
				interleaved = append(interleaved, session.SourceNodes{SourceID: g.SourceID, Nodes: g.Nodes[:1]})
				out[i].Nodes = g.Nodes[1:]
			}
			if len(interleaved) == before {
				return interleaved
			}
		}
	}
	initial := WithProbeHints(tester, history, params.NetworkID, !plan.Manual)
	var result session.Outcome
	var err error
	if plan.Manual && plan.Guard != nil {
		result, err = guardedSweep(ctx, nodes, selected, params, history, initial, plan.Guard)
		for _, n := range result.Candidates {
			selected[n.ID] = true
		}
	} else {
		result, err = session.Run(ctx, filter(selected), params, history, initial)
	}
	if err != nil {
		return session.Outcome{}, ScanReport{}, err
	}
	report := ScanReport{Sources: map[string]SourceStatus{}, Deferred: map[string]bool{}}
	verified := map[string]int{}
	for _, n := range result.Candidates {
		if n.ProbeSucceeded {
			verified[n.ID] = n.LatencyMillis
		}
	}
	extra := map[string]bool{}
	now := time.Now()
	for id, ids := range members {
		q := SourceStatus{Review: plan.Previous[id].Review, Count: len(ids)}
		passed := 0
		for _, key := range samples[id] {
			if _, ok := verified[key]; ok {
				passed++
			}
		}
		if !plan.Failed[id] && len(samples[id]) == min(feedquality.SampleSize, len(ids)) {
			q.Review = q.Complete(params.RoundID, passed, len(samples[id]), now)
		}
		q.Reduced = q.Review.Reduced()
		report.Sources[id] = q
		if plan.Manual || q.LowRounds == 0 {
			for _, key := range ids {
				if !selected[key] {
					extra[key] = true
				}
			}
		}
	}
	// Keep the initial round short. The monitor rotates untested nodes
	// afterwards; explicit refreshes still cover the entire inventory.
	if !plan.Manual && len(extra) > 64 {
		limited := make(map[string]bool, 64)
		for _, item := range session.Aggregate(filter(extra)) {
			limited[item.Node.Fingerprint] = true
			if len(limited) == 64 {
				break
			}
		}
		extra = limited
	}
	if len(extra) > 0 {
		if !plan.Manual && len(verified) >= feedquality.Enough {
			params.Concurrency = 4
		}
		normal := WithProbeHints(tester, history, params.NetworkID, false)
		rest, err := session.Run(ctx, filter(extra), params, history, normal)
		if err != nil {
			return session.Outcome{}, ScanReport{}, err
		}
		result.Results = append(result.Results, rest.Results...)
		result.Aggregated = append(result.Aggregated, rest.Aggregated...)
		result.Candidates = append(result.Candidates, rest.Candidates...)
	}
	if err := ctx.Err(); err != nil {
		return session.Outcome{}, ScanReport{}, err
	}
	for i, n := range result.Candidates {
		for _, id := range result.Aggregated[i].SourceIDs {
			q := report.Sources[id]
			q.Tested++
			if n.ProbeSucceeded {
				q.Passed++
				q.Average += n.LatencyMillis
				if at := result.Results[i].ProbedAt; at.After(q.LastSuccess) {
					q.LastSuccess = at
				}
			}
			report.Sources[id] = q
		}
	}
	for id, q := range report.Sources {
		if q.Passed > 0 {
			q.Average /= q.Passed
		}
		if plan.Manual && !plan.Failed[id] && q.Tested > 0 && !feedquality.Poor(q.Passed, q.Tested) {
			q.LowRounds = 0
			q.Reduced = false
		}
		report.Sources[id] = q
	}
	for _, n := range nodes {
		key := n.Node.Fingerprint
		if !selected[key] && !extra[key] {
			report.Deferred[key] = true
		}
	}
	if err := Rank(&result, history, params.NetworkID, params.RoundID, time.Now()); err != nil {
		return session.Outcome{}, ScanReport{}, err
	}
	if err := ctx.Err(); err != nil {
		return session.Outcome{}, ScanReport{}, err
	}
	return result, report, nil
}
