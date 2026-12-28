package portable

import (
	"context"
	"strconv"
	"testing"
	"time"

	"autoclash/apps/desktop/internal/probe"
	"autoclash/apps/desktop/internal/session"
	"autoclash/apps/desktop/internal/subscription"
)

type qualityTester struct{}

func (qualityTester) Probe(_ context.Context, n subscription.Node) probe.Outcome {
	ok := n.Fingerprint == "shared" || n.Fingerprint == "winner"
	return probe.Outcome{Succeeded: ok, LatencyMillis: 70}
}

func TestQualityScanRetainsSharedAndDefersTail(t *testing.T) {
	groups := []session.SourceNodes{{SourceID: "big"}, {SourceID: "small"}}
	for i := range 100 {
		groups[0].Nodes = append(groups[0].Nodes, subscription.Node{Fingerprint: strconv.Itoa(i)})
	}
	groups[0].Nodes[99].Fingerprint = "shared"
	groups[1].Nodes = []subscription.Node{{Fingerprint: "winner"}, {Fingerprint: "shared"}}
	round := 0
	run := func(ctx context.Context, plan ScanPlan) (session.Outcome, ScanReport, error) {
		round++
		return Scan(ctx, groups, session.Params{NetworkID: "n", RoundID: strconv.Itoa(round), Concurrency: 4}, probe.NewHistory(10), qualityTester{}, plan)
	}
	result, report, err := run(t.Context(), ScanPlan{})
	if err != nil || !result.Found || len(result.Results) != 32 || len(report.Deferred) != 69 || report.Deferred["shared"] {
		t.Fatalf("invalid sampling: %v, %d, %d", err, len(result.Results), len(report.Deferred))
	}
	large, small := report.Sources["big"], report.Sources["small"]
	if large.Tested != 31 || large.LowRounds != 1 || small.Passed != 2 || small.Average != 70 || small.LastSuccess.IsZero() {
		t.Fatal("shared probe or quality counters missing")
	}
	plan := ScanPlan{Manual: true, Previous: report.Sources}
	result, full, err := run(t.Context(), plan)
	if err != nil || len(result.Candidates) != 101 || len(full.Deferred) != 0 {
		t.Fatalf("manual refresh: %v, candidates %d, deferred %d", err, len(result.Candidates), len(full.Deferred))
	}
	if got := full.Sources["big"].LowRounds; got != 2 {
		t.Fatalf("second low-quality round: got %d, want 2", got)
	}
	plan.Failed = map[string]bool{"big": true}
	_, cached, err := run(t.Context(), plan)
	if err != nil || cached.Sources["big"].LowRounds != 1 {
		t.Fatal("download failure counted as poor probe")
	}
	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	_, late, err := run(canceled, plan)
	if err == nil || late.Sources != nil {
		t.Fatal("cancelled quality escaped")
	}
	if time.Since(small.LastSuccess) > time.Minute {
		t.Fatal("old success")
	}
}
