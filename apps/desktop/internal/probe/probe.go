// Package probe runs bounded, cancellable, per-round node reachability checks
// and keeps an in-memory history used to compute recent success rates.
package probe

import (
	"context"
	"sync"
	"time"

	"autoclash/apps/desktop/internal/subscription"
)

// DefaultTimeout and DefaultConcurrency are first-pass desktop values.
const (
	DefaultTimeout     = 5 * time.Second
	DefaultConcurrency = 8
)

// Outcome is a normalized probe result. Err is a category label rather than
// raw error text so that no credentials or sensitive addresses leak.
type Outcome struct {
	Succeeded     bool
	LatencyMillis int
	Err           string
}

// Prober measures reachability for a single node. Implementations must honor
// ctx cancellation and its deadline.
type Prober interface {
	Probe(ctx context.Context, node subscription.Node) Outcome
}

// Result binds a node to a probe outcome and the round it belongs to.
type Result struct {
	Node      subscription.Node
	Outcome   Outcome
	NetworkID string
	RoundID   string
	ProbedAt  time.Time
}

// Params configures one probing round.
type Params struct {
	NetworkID   string
	RoundID     string
	Concurrency int
	Timeout     time.Duration
}

// Run probes every node with bounded concurrency. Each node gets an
// independent deadline derived from Timeout. Late results after cancellation
// are normalized to a canceled outcome. The returned slice has one entry per
// input node in the same order.
func Run(ctx context.Context, nodes []subscription.Node, params Params, prober Prober) []Result {
	concurrency := params.Concurrency
	if concurrency < 1 {
		concurrency = DefaultConcurrency
	}
	timeout := params.Timeout
	if timeout <= 0 {
		timeout = DefaultTimeout
	}

	results := make([]Result, len(nodes))
	semaphore := make(chan struct{}, concurrency)
	var wait sync.WaitGroup

	now := time.Now()
	for index, node := range nodes {
		if ctx.Err() != nil {
			for remaining := index; remaining < len(nodes); remaining++ {
				results[remaining] = canceledResult(nodes[remaining], params.NetworkID, params.RoundID, now)
			}
			break
		}

		wait.Add(1)
		go func(index int, node subscription.Node) {
			defer wait.Done()
			select {
			case semaphore <- struct{}{}:
			case <-ctx.Done():
				results[index] = canceledResult(node, params.NetworkID, params.RoundID, time.Now())
				return
			}
			defer func() { <-semaphore }()

			probeCtx, cancel := context.WithTimeout(ctx, timeout)
			defer cancel()
			results[index] = Result{
				Node:      node,
				Outcome:   prober.Probe(probeCtx, node),
				NetworkID: params.NetworkID,
				RoundID:   params.RoundID,
				ProbedAt:  time.Now(),
			}
		}(index, node)
	}

	wait.Wait()
	return results
}

func canceledResult(node subscription.Node, networkID, roundID string, at time.Time) Result {
	return Result{
		Node:      node,
		Outcome:   Outcome{Err: "canceled"},
		NetworkID: networkID,
		RoundID:   roundID,
		ProbedAt:  at,
	}
}
