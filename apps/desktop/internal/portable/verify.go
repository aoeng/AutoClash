package portable

import (
	"context"
	"sync"
	"time"

	"autoclash/apps/desktop/internal/probe"
	"autoclash/apps/desktop/internal/subscription"
)

const (
	firstURL  = "https://www.gstatic.com/generate_204"
	backupURL = "https://cp.cloudflare.com/generate_204"
)

type hintedProbe struct {
	probe.Prober
	history *probe.History
	network string
	fast    bool
}

type budgetKey struct{}

// WithProbeHints confines the shorter timeout to HTTPS. Progress observers
// still see a completed failure and do not leave the row marked "testing".
func WithProbeHints(tester probe.Prober, history *probe.History, network string, fast bool) probe.Prober {
	return hintedProbe{tester, history, network, fast}
}

func (p hintedProbe) budget(id string, now time.Time) time.Duration {
	if p.fast {
		return 2400 * time.Millisecond
	}
	if p.history != nil {
		if _, ms, ok := p.history.RecentQuality(p.network, id, now); ok && ms > 0 {
			return time.Duration(1500+2*min(1600, max(650, ms))) * time.Millisecond
		}
	}
	return 4500 * time.Millisecond
}

func (p hintedProbe) Probe(ctx context.Context, node subscription.Node) probe.Outcome {
	budget := p.budget(node.Fingerprint, time.Now())
	return p.Prober.Probe(context.WithValue(ctx, budgetKey{}, budget), node)
}

// VerifyHTTPS uses only the caller's named outbound and its strict HTTP 204
// check. Start the second target on failure or after a third of the shared
// budget. Drain both workers before the owner closes its mobile adapter.
func VerifyHTTPS(ctx context.Context, check func(context.Context, string, time.Duration) (int, bool)) probe.Outcome {
	budget, ok := ctx.Value(budgetKey{}).(time.Duration)
	if !ok {
		budget = 4500 * time.Millisecond
	}
	call, cancel := context.WithTimeout(ctx, budget)
	var active sync.WaitGroup
	defer func() {
		cancel()
		active.Wait()
	}()
	deadline, _ := call.Deadline()
	results := make(chan probe.Outcome, 2)
	start := func(target string) {
		active.Go(func() {
			left := time.Until(deadline)
			if left < time.Millisecond || call.Err() != nil {
				results <- probe.Outcome{Err: "timeout"}
				return
			}
			ms, ok := check(call, target, left)
			if !ok || ms < 0 {
				results <- probe.Outcome{Err: "https"}
				return
			}
			results <- probe.Outcome{Succeeded: true, LatencyMillis: ms}
		})
	}
	start(firstURL)
	timer := time.NewTimer(time.Until(deadline) / 3)
	defer timer.Stop()
	hedge := timer.C
	for finished := 0; finished < 2; {
		select {
		case <-call.Done():
			return probe.Outcome{Err: "timeout"}
		case <-hedge:
			hedge = nil
			start(backupURL)
		case result := <-results:
			if call.Err() != nil {
				return probe.Outcome{Err: "timeout"}
			}
			if result.Succeeded {
				return result
			}
			finished++
			if hedge != nil {
				hedge = nil
				start(backupURL)
			}
		}
	}
	return probe.Outcome{Err: "https"}
}
