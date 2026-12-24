package probe

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"autoclash/apps/desktop/internal/subscription"
)

type fixedProber struct {
	outcomes map[string]Outcome
}

func (p fixedProber) Probe(_ context.Context, node subscription.Node) Outcome {
	return p.outcomes[node.Fingerprint]
}

func TestRunReturnsOneResultPerNodeInOrder(t *testing.T) {
	t.Parallel()

	nodes := []subscription.Node{
		{Name: "a", Fingerprint: "a"},
		{Name: "b", Fingerprint: "b"},
		{Name: "c", Fingerprint: "c"},
	}
	prober := fixedProber{outcomes: map[string]Outcome{
		"a": {Succeeded: true, LatencyMillis: 12},
		"b": {Succeeded: false, Err: "timeout"},
		"c": {Succeeded: true, LatencyMillis: 33},
	}}

	results := Run(context.Background(), nodes, Params{
		NetworkID:   "wifi",
		RoundID:     "r1",
		Concurrency: 2,
		Timeout:     time.Second,
	}, prober)

	if len(results) != 3 {
		t.Fatalf("result count = %d, want 3", len(results))
	}
	if !results[0].Outcome.Succeeded || results[0].Outcome.LatencyMillis != 12 {
		t.Fatalf("first result = %#v", results[0])
	}
	if results[1].Outcome.Err != "timeout" {
		t.Fatalf("second result = %#v", results[1])
	}
}

func TestRunRespectsConcurrencyLimit(t *testing.T) {
	t.Parallel()

	var inFlight atomic.Int32
	var maxInFlight atomic.Int32
	prober := slowProber{inFlight: &inFlight, maxInFlight: &maxInFlight}

	nodes := make([]subscription.Node, 12)
	for i := range nodes {
		nodes[i] = subscription.Node{Name: "node", Fingerprint: string(rune('a' + i))}
	}

	Run(context.Background(), nodes, Params{
		NetworkID:   "wifi",
		RoundID:     "r1",
		Concurrency: 3,
		Timeout:     time.Second,
	}, prober)

	if maxInFlight.Load() > 3 {
		t.Fatalf("max in-flight = %d, want >= 1 and <= 3", maxInFlight.Load())
	}
}

type slowProber struct {
	inFlight    *atomic.Int32
	maxInFlight *atomic.Int32
}

func (p slowProber) Probe(ctx context.Context, _ subscription.Node) Outcome {
	current := p.inFlight.Add(1)
	defer p.inFlight.Add(-1)
	for {
		previous := p.maxInFlight.Load()
		if current <= previous || p.maxInFlight.CompareAndSwap(previous, current) {
			break
		}
	}
	select {
	case <-ctx.Done():
		return Outcome{Err: "canceled"}
	case <-time.After(10 * time.Millisecond):
		return Outcome{Succeeded: true, LatencyMillis: 10}
	}
}

func TestRunMarksLateResultsCanceled(t *testing.T) {
	t.Parallel()

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	nodes := []subscription.Node{{Name: "a", Fingerprint: "a"}}
	results := Run(ctx, nodes, Params{
		NetworkID:   "wifi",
		RoundID:     "r1",
		Concurrency: 1,
		Timeout:     time.Second,
	}, fixedProber{outcomes: map[string]Outcome{}})

	if len(results) != 1 || results[0].Outcome.Err != "canceled" {
		t.Fatalf("canceled result = %#v", results)
	}
}

func TestRunAppliesPerNodeTimeout(t *testing.T) {
	t.Parallel()

	start := time.Now()
	prober := deadlineProber{}
	results := Run(context.Background(), []subscription.Node{{Fingerprint: "a"}}, Params{
		NetworkID:   "wifi",
		RoundID:     "r1",
		Concurrency: 1,
		Timeout:     30 * time.Millisecond,
	}, prober)
	if elapsed := time.Since(start); elapsed > time.Second {
		t.Fatalf("run took %s, expected early timeout", elapsed)
	}
	if results[0].Outcome.Err != "timeout" {
		t.Fatalf("outcome = %#v, want timeout", results[0].Outcome)
	}
}

type deadlineProber struct{}

func (deadlineProber) Probe(ctx context.Context, _ subscription.Node) Outcome {
	<-ctx.Done()
	return Outcome{Err: "timeout"}
}

func TestHistoryKeepsBoundedWindowAndSeparatesNetworks(t *testing.T) {
	t.Parallel()

	history := NewHistory(3)
	now := time.Now()

	history.Record("wifi", "fp", true, 10, now)
	history.Record("wifi", "fp", true, 10, now.Add(time.Millisecond))
	history.Record("wifi", "fp", true, 10, now.Add(2*time.Millisecond))
	if got := history.RecentSuccessRate("wifi", "fp"); got != 1 {
		t.Fatalf("rate = %v, want 1", got)
	}
	history.Record("wifi", "fp", false, 10, now.Add(3*time.Millisecond))
	if got := history.RecentSuccessRate("wifi", "fp"); got != 2.0/3.0 {
		t.Fatalf("rate = %v, want 2/3", got)
	}
	if got := history.RecentSuccessRate("ethernet", "fp"); got != 0 {
		t.Fatalf("other network rate = %v, want 0", got)
	}
}
