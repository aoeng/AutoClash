package portable

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"autoclash/apps/desktop/internal/probe"
	"autoclash/apps/desktop/internal/session"
	"autoclash/apps/desktop/internal/subscription"
)

type endpointFixture struct {
	calls      atomic.Int32
	lastBudget atomic.Int64
}

func (f *endpointFixture) Probe(ctx context.Context, node subscription.Node) probe.Outcome {
	d, _ := ctx.Value(budgetKey{}).(time.Duration)
	f.lastBudget.Store(int64(d))
	return VerifyHTTPS(ctx, func(_ context.Context, target string, left time.Duration) (int, bool) {
		f.calls.Add(1)
		return 73, target == backupURL && left > 0 && left <= d
	})
}

func TestPortableAlternateCountsOnceAndBudgetsUseOwnNetwork(t *testing.T) {
	tester := &endpointFixture{}
	h := probe.NewHistory(10)
	n := subscription.Node{Fingerprint: "relay"}
	h.Record("other", "relay", true, 3000, time.Now())
	groups := []session.SourceNodes{{SourceID: "feed", Nodes: []subscription.Node{n}}}
	params := session.Params{NetworkID: "wifi", RoundID: "one"}
	out, report, err := Scan(t.Context(), groups, params, h, tester, ScanPlan{})
	if err != nil || !out.Found || out.Selected.LatencyMillis != 73 || tester.calls.Load() != 2 ||
		len(h.Samples("wifi", "relay")) != 1 || report.Sources["feed"].Passed != 1 || report.Sources["feed"].Tested != 1 {
		t.Fatal("alternate target should complete a single successful observation")
	}
	if time.Duration(tester.lastBudget.Load()) != 2400*time.Millisecond {
		t.Fatal("first sample should have a fast budget")
	}
	for net, want := range map[string]time.Duration{
		"wifi": 2800 * time.Millisecond, "other": 4700 * time.Millisecond, "unknown": 4500 * time.Millisecond,
	} {
		got := WithProbeHints(tester, h, net, false).Probe(t.Context(), n)
		if !got.Succeeded || time.Duration(tester.lastBudget.Load()) != want {
			t.Fatal("historical delay leaked across networks or escaped bounds")
		}
	}
}

func TestPortableVerificationCancelsUnusedTargetAndDrains(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 1200*time.Millisecond)
	defer cancel()
	drained := make(chan struct{})
	got := VerifyHTTPS(ctx, func(call context.Context, target string, left time.Duration) (int, bool) {
		switch target {
		case firstURL:
			<-call.Done()
			close(drained)
			return 80, true
		case backupURL:
			return 45, left < time.Second
		default:
			t.Error("unexpected check")
			return 0, false
		}
	})
	if !got.Succeeded || got.LatencyMillis != 45 {
		t.Fatal("slow endpoint blocked backup")
	}
	select {
	case <-drained:
	default:
		t.Fatal("owner can close adapter while HTTPS probe is still active")
	}

	cancel()
	if got := VerifyHTTPS(ctx, func(context.Context, string, time.Duration) (int, bool) {
		t.Error("request after cancel")
		return 1, true
	}); got.Succeeded {
		t.Fatal("late observation accepted")
	}
}

func TestPortableVerificationRejectsBadResponses(t *testing.T) {
	var calls atomic.Int32
	check := func(_ context.Context, target string, _ time.Duration) (int, bool) {
		calls.Add(1)
		return 39, target == firstURL
	}
	if got := VerifyHTTPS(t.Context(), check); !got.Succeeded || calls.Load() != 1 {
		t.Fatal("fast success reached another endpoint")
	}
	if got := VerifyHTTPS(t.Context(), func(_ context.Context, target string, _ time.Duration) (int, bool) {
		return -1, target == backupURL
	}); got.Succeeded {
		t.Fatal("invalid status or negative latency accepted")
	}
}
