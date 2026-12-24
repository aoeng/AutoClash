package session

import (
	"context"
	"testing"
	"time"

	"autoclash/apps/desktop/internal/probe"
	"autoclash/apps/desktop/internal/subscription"
)

func TestAggregateMergesSourcesAndKeepsUniqueSourceIDs(t *testing.T) {
	t.Parallel()

	shared := subscription.Node{Name: "东京", Fingerprint: "fp-a"}
	sources := []SourceNodes{
		{SourceID: "source-1", Nodes: []subscription.Node{shared}},
		{SourceID: "source-2", Nodes: []subscription.Node{
			shared,
			{Name: "新加坡", Fingerprint: "fp-b"},
		}},
		{SourceID: "source-2", Nodes: []subscription.Node{shared}},
	}

	aggregated := Aggregate(sources)
	if len(aggregated) != 2 {
		t.Fatalf("aggregated count = %d, want 2", len(aggregated))
	}
	if len(aggregated[0].SourceIDs) != 2 {
		t.Fatalf("shared source IDs = %v, want 2", aggregated[0].SourceIDs)
	}
	if len(aggregated[1].SourceIDs) != 1 {
		t.Fatalf("singleton source IDs = %v, want 1", aggregated[1].SourceIDs)
	}
}

func TestRunSelectsWinnerAndRecordsHistory(t *testing.T) {
	t.Parallel()

	sources := []SourceNodes{
		{SourceID: "source-1", Nodes: []subscription.Node{
			{Name: "fast", Fingerprint: "fast", Server: "fast.example.com", Port: 443},
			{Name: "slow", Fingerprint: "slow", Server: "slow.example.com", Port: 443},
			{Name: "dead", Fingerprint: "dead", Server: "dead.example.com", Port: 443},
		}},
	}
	prober := stubProber{outcomes: map[string]probe.Outcome{
		"fast": {Succeeded: true, LatencyMillis: 30},
		"slow": {Succeeded: true, LatencyMillis: 80},
		"dead": {Succeeded: false, Err: "timeout"},
	}}

	outcome, err := Run(
		context.Background(),
		sources,
		Params{NetworkID: "wifi", RoundID: "r1", Concurrency: 2},
		probe.NewHistory(20),
		prober,
	)
	if err != nil {
		t.Fatal(err)
	}
	if !outcome.Found || outcome.Selected.ID != "fast" {
		t.Fatalf("selected = %#v, want fast", outcome.Selected)
	}
	if outcome.Mode != "automatic" {
		t.Fatalf("mode = %q, want automatic", outcome.Mode)
	}
	if len(outcome.Candidates) != 3 {
		t.Fatalf("candidate count = %d, want 3", len(outcome.Candidates))
	}
}

func TestRunReusesHistoryForTieBreaking(t *testing.T) {
	t.Parallel()

	history := probe.NewHistory(20)
	now := time.Now()
	history.Record("wifi", "fast", false, 30, now)
	history.Record("wifi", "slow", true, 80, now)
	history.Record("wifi", "slow", true, 80, now.Add(time.Millisecond))

	sources := []SourceNodes{
		{SourceID: "source-1", Nodes: []subscription.Node{
			{Name: "fast", Fingerprint: "fast", Server: "fast.example.com", Port: 443},
			{Name: "slow", Fingerprint: "slow", Server: "slow.example.com", Port: 443},
		}},
	}
	prober := stubProber{outcomes: map[string]probe.Outcome{
		"fast": {Succeeded: true, LatencyMillis: 30},
		"slow": {Succeeded: true, LatencyMillis: 80},
	}}

	outcome, err := Run(
		context.Background(),
		sources,
		Params{NetworkID: "wifi", RoundID: "r2", Concurrency: 2},
		history,
		prober,
	)
	if err != nil {
		t.Fatal(err)
	}
	if !outcome.Found || outcome.Selected.ID != "slow" {
		t.Fatalf("selected = %#v, want slow from history", outcome.Selected)
	}
}

type stubProber struct {
	outcomes map[string]probe.Outcome
}

func (p stubProber) Probe(_ context.Context, node subscription.Node) probe.Outcome {
	return p.outcomes[node.Fingerprint]
}
