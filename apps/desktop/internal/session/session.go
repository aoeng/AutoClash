// Package session aggregates subscription nodes across sources and orchestrates
// one bounded probing round into a deterministic automatic selection.
package session

import (
	"context"
	"strings"
	"sync"
	"time"

	"autoclash/apps/desktop/internal/probe"
	"autoclash/apps/desktop/internal/selection"
	"autoclash/apps/desktop/internal/subscription"
)

// SourceNodes binds nodes produced by one subscription source to its source ID.
type SourceNodes struct {
	SourceID string
	Nodes    []subscription.Node
}

// AggregatedNode is a deduplicated node with the sources that provide it. A
// node remains available while any of its sources is still enabled.
type AggregatedNode struct {
	Node      subscription.Node
	SourceIDs []string
}

// Aggregate deduplicates nodes by stable fingerprint across all sources while
// preserving first-seen order.
func Aggregate(sources []SourceNodes) []AggregatedNode {
	index := make(map[string]int)
	result := make([]AggregatedNode, 0)
	for _, source := range sources {
		for _, node := range source.Nodes {
			if node.Fingerprint == "" {
				continue
			}
			if position, exists := index[node.Fingerprint]; exists {
				result[position].SourceIDs = appendUnique(
					result[position].SourceIDs,
					source.SourceID,
				)
				continue
			}
			index[node.Fingerprint] = len(result)
			result = append(result, AggregatedNode{
				Node:      node,
				SourceIDs: emptyIfBlank(source.SourceID),
			})
		}
	}
	return result
}

// Params configures one measuring round.
type Params struct {
	NetworkID   string
	RoundID     string
	Concurrency int
	Timeout     time.Duration
	// FirstSuccessWindow optionally gives other candidates a short time to
	// finish after the first successful probe. Unfinished nodes stay untested.
	FirstSuccessWindow time.Duration
}

type firstPass struct {
	probe.Prober
	window    time.Duration
	cancel    context.CancelFunc
	once      sync.Once
	timer     *time.Timer
	completed sync.Map
}

func (p *firstPass) Probe(ctx context.Context, node subscription.Node) probe.Outcome {
	outcome := p.Prober.Probe(ctx, node)
	if ctx.Err() == context.Canceled {
		return probe.Outcome{}
	}
	if ctx.Err() == context.DeadlineExceeded {
		outcome = probe.Outcome{Err: "timeout"}
	}
	p.completed.Store(node.Fingerprint, true)
	if outcome.Succeeded {
		p.once.Do(func() {
			p.timer = time.AfterFunc(p.window, p.cancel)
		})
	}
	return outcome
}

// Outcome is the observable result of one round.
type Outcome struct {
	Found      bool
	Mode       string
	Selected   selection.Candidate
	Candidates []selection.Candidate
	Aggregated []AggregatedNode
	Results    []probe.Result
}

// Run aggregates sources, probes unique nodes, records completed results into
// history and returns the automatically selected node for the current round.
func Run(
	ctx context.Context,
	sources []SourceNodes,
	params Params,
	history *probe.History,
	prober probe.Prober,
) (Outcome, error) {
	if strings.TrimSpace(params.NetworkID) == "" ||
		strings.TrimSpace(params.RoundID) == "" {
		return Outcome{}, selection.ErrMissingRoundContext
	}

	aggregated := Aggregate(sources)
	nodes := make([]subscription.Node, 0, len(aggregated))
	for _, item := range aggregated {
		nodes = append(nodes, item.Node)
	}

	scan := ctx
	var pass *firstPass
	if params.FirstSuccessWindow > 0 {
		var cancel context.CancelFunc
		scan, cancel = context.WithCancel(ctx)
		defer cancel()
		pass = &firstPass{Prober: prober, window: params.FirstSuccessWindow, cancel: cancel}
		prober = pass
	}
	results := probe.Run(scan, nodes, probe.Params{
		NetworkID:   params.NetworkID,
		RoundID:     params.RoundID,
		Concurrency: params.Concurrency,
		Timeout:     params.Timeout,
	}, prober)
	if pass != nil && pass.timer != nil {
		pass.timer.Stop()
	}
	if err := ctx.Err(); err != nil {
		return Outcome{}, err
	}
	if pass != nil {
		// A canceled tail must not lower success rates or enter backoff.
		n := 0
		for i, result := range results {
			if _, ok := pass.completed.Load(result.Node.Fingerprint); ok {
				results[n], aggregated[n] = result, aggregated[i]
				n++
			}
		}
		results, aggregated = results[:n], aggregated[:n]
	}

	for _, result := range results {
		history.Record(
			params.NetworkID,
			result.Node.Fingerprint,
			result.Outcome.Succeeded,
			result.Outcome.LatencyMillis,
			result.ProbedAt,
		)
	}

	candidates := make([]selection.Candidate, 0, len(results))
	for _, result := range results {
		candidates = append(candidates, selection.Candidate{
			ID:                result.Node.Fingerprint,
			Name:              result.Node.Name,
			Country:           result.Node.Country,
			City:              result.Node.City,
			NetworkID:         params.NetworkID,
			RoundID:           params.RoundID,
			ProbeSucceeded:    result.Outcome.Succeeded,
			LatencyMillis:     result.Outcome.LatencyMillis,
			RecentSuccessRate: history.RecentSuccessRate(params.NetworkID, result.Node.Fingerprint),
		})
	}

	winner, found, err := selection.SelectBest(candidates, params.NetworkID, params.RoundID)
	if err != nil {
		return Outcome{Candidates: candidates, Results: results}, err
	}

	mode := "direct"
	if found {
		mode = "automatic"
	}
	return Outcome{
		Found:      found,
		Mode:       mode,
		Selected:   winner,
		Candidates: candidates,
		Aggregated: aggregated,
		Results:    results,
	}, nil
}

func emptyIfBlank(value string) []string {
	if strings.TrimSpace(value) == "" {
		return []string{}
	}
	return []string{value}
}

func appendUnique(values []string, value string) []string {
	if strings.TrimSpace(value) == "" {
		return values
	}
	for _, existing := range values {
		if existing == value {
			return values
		}
	}
	return append(values, value)
}
