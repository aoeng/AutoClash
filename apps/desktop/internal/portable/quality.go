package portable

import (
	"context"
	"time"

	"autoclash/apps/desktop/internal/feedquality"
	"autoclash/apps/desktop/internal/probe"
	"autoclash/apps/desktop/internal/selection"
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
		for _, key := range samples[id] {
			selected[key] = true
		}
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
		return out
	}
	result, err := session.Run(ctx, filter(selected), params, history, tester)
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
		if !plan.Failed[id] {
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
	if len(extra) > 0 {
		if !plan.Manual && len(verified) >= feedquality.Enough {
			params.Concurrency = 4
		}
		rest, err := session.Run(ctx, filter(extra), params, history, tester)
		if err != nil {
			return session.Outcome{}, ScanReport{}, err
		}
		result.Results = append(result.Results, rest.Results...)
		result.Aggregated = append(result.Aggregated, rest.Aggregated...)
		result.Candidates = append(result.Candidates, rest.Candidates...)
		result.Selected, result.Found, err = selection.SelectBest(result.Candidates, params.NetworkID, params.RoundID)
		if err != nil {
			return session.Outcome{}, ScanReport{}, err
		}
		if result.Found {
			result.Mode = "automatic"
		}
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
	return result, report, nil
}
