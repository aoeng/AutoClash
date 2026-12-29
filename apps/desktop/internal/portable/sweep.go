package portable

import (
	"context"
	"time"

	"autoclash/apps/desktop/internal/probe"
	"autoclash/apps/desktop/internal/selection"
	"autoclash/apps/desktop/internal/session"
	"autoclash/apps/desktop/internal/subscription"
)

// SweepGuard uses the same pinned engine configuration and round as a
// manual scan. Probe bypasses display progress for an already counted ID.
type SweepGuard struct {
	Probe  probe.Prober
	Active func() string
	Switch func(context.Context, string, selection.Candidate)
}

// Probe at most four waves before considering an overdue primary. No
// earlier batch may finish after its replacement or inflate scan progress.
func guardedSweep(ctx context.Context, nodes []session.AggregatedNode, sample map[string]bool, params session.Params, h *probe.History, tester probe.Prober, g *SweepGuard) (session.Outcome, error) {
	primary := g.Active()
	queue := make([]session.AggregatedNode, 0, len(nodes))
	for pass := range 3 {
		for _, n := range nodes {
			id := n.Node.Fingerprint
			if pass == 0 && primary == id || pass == 1 && primary != id && sample[id] || pass == 2 && primary != id && !sample[id] {
				queue = append(queue, n)
			}
		}
	}
	positions := make(map[string]int, len(queue))
	var out session.Outcome
	next := time.Now().Add(30 * time.Second)
	size := 4 * max(1, params.Concurrency)
	for len(queue) > 0 {
		batch := queue[:min(size, len(queue))]
		queue = queue[len(batch):]
		var group session.SourceNodes
		for _, n := range batch {
			group.Nodes = append(group.Nodes, n.Node)
		}
		part, err := session.Run(ctx, []session.SourceNodes{group}, params, h, tester)
		if err != nil {
			return session.Outcome{}, err
		}
		for i, n := range part.Candidates {
			positions[n.ID] = len(out.Candidates) + i
		}
		out.Results = append(out.Results, part.Results...)
		out.Candidates = append(out.Candidates, part.Candidates...)
		out.Aggregated = append(out.Aggregated, batch...)
		primary = g.Active()
		index, ok := positions[primary]
		if !ok || primary == "" || time.Now().Before(next) && out.Candidates[index].ProbeSucceeded {
			continue
		}
		if err := g.review(ctx, &out, positions, index, params, h); err != nil {
			return session.Outcome{}, err
		}
		next = time.Now().Add(30 * time.Second)
	}
	return out, ctx.Err()
}

func (g *SweepGuard) review(ctx context.Context, out *session.Outcome, positions map[string]int, index int, params session.Params, h *probe.History) error {
	primary := out.Candidates[index].ID
	group := session.SourceNodes{Nodes: []subscription.Node{out.Aggregated[index].Node}}
	for i, n := range out.Candidates {
		if n.ProbeSucceeded && n.ID != primary {
			group.Nodes = append(group.Nodes, out.Aggregated[i].Node)
			if len(group.Nodes) == 4 {
				break
			}
		}
	}
	if len(group.Nodes) == 1 && !out.Candidates[index].ProbeSucceeded {
		return nil
	}
	checked, err := session.Run(ctx, []session.SourceNodes{group}, params, h, WithProbeHints(g.Probe, h, params.NetworkID, false))
	if err != nil {
		return err
	}
	if err = Rank(&checked, h, params.NetworkID, params.RoundID, time.Now()); err != nil {
		return err
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	// Replace observations by fingerprint before continuing the scan. This
	// also keeps final source-quality and automatic selection up to date.
	for i, n := range checked.Candidates {
		j := positions[n.ID]
		out.Results[j], out.Candidates[j] = checked.Results[i], n
	}
	if !out.Candidates[index].ProbeSucceeded && checked.Found && g.Active() == primary {
		g.Switch(ctx, primary, checked.Selected)
	}
	return ctx.Err()
}
