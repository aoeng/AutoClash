package portable

import (
	"context"
	"slices"
	"sync/atomic"

	"autoclash/apps/desktop/internal/probe"
	"autoclash/apps/desktop/internal/selection"
	"autoclash/apps/desktop/internal/session"
	"autoclash/apps/desktop/internal/subscription"
)

// FirstVerified reports one working exit while the same scan continues.
// The host must confirm the session is still current before changing routes.
type FirstVerified struct {
	probe.Prober
	Network, Round string
	Ready          func(selection.Candidate)
	sent           atomic.Bool
}

func (p *FirstVerified) Probe(ctx context.Context, node subscription.Node) probe.Outcome {
	result := p.Prober.Probe(ctx, node)
	if ctx.Err() == nil && result.Succeeded && result.LatencyMillis >= 0 && node.Fingerprint != "" &&
		p.sent.CompareAndSwap(false, true) {
		p.Ready(selection.Candidate{
			ID: node.Fingerprint, Name: node.Name, Country: node.Country, City: node.City,
			NetworkID: p.Network, RoundID: p.Round, ProbeSucceeded: true, LatencyMillis: result.LatencyMillis,
		})
	}
	return result
}

// Selection retains a manual choice only if it passed the new round.
// The automatic winner stays available separately for the "auto" command.
func Selection(previous State, result session.Outcome) State {
	next := State{State: "direct", Tunnel: true}
	if !result.Found {
		return next
	}
	next.State = "running"
	next.Node = &result.Selected
	for _, n := range result.Candidates {
		if !n.ProbeSucceeded || n.NetworkID != result.Selected.NetworkID || n.RoundID != result.Selected.RoundID {
			continue
		}
		next.Nodes = append(next.Nodes, n)
		if previous.Manual && previous.Node != nil && previous.Node.ID == n.ID {
			next.Node = &n
			next.Manual = true
		}
	}
	slices.SortStableFunc(next.Nodes, func(a, b selection.Candidate) int {
		if a.RecentSuccessRate > b.RecentSuccessRate {
			return -1
		}
		if a.RecentSuccessRate < b.RecentSuccessRate {
			return 1
		}
		return a.LatencyMillis - b.LatencyMillis
	})
	return next
}
