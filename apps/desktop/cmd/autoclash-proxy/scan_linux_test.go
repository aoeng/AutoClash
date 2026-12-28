package main

import (
	"context"
	"errors"
	"testing"
	"time"

	"autoclash/apps/desktop/internal/portable"
	"autoclash/apps/desktop/internal/probe"
	"autoclash/apps/desktop/internal/session"
	"autoclash/apps/desktop/internal/subscription"
)

type delayedProbe struct{ next chan struct{} }

func (p delayedProbe) Probe(ctx context.Context, n subscription.Node) probe.Outcome {
	if n.Fingerprint == "early" {
		return probe.Outcome{Succeeded: true, LatencyMillis: 90}
	}
	select {
	case <-ctx.Done():
		return probe.Outcome{Err: "canceled"}
	case <-p.next:
		return probe.Outcome{Succeeded: true, LatencyMillis: 20}
	}
}

func TestLinuxScanFirstExitAndCancellation(t *testing.T) {
	groups := []session.SourceNodes{{SourceID: "source", Nodes: []subscription.Node{{Name: "A", Fingerprint: "early"}, {Name: "B", Fingerprint: "later"}}}}
	for _, cancel := range []bool{false, true} {
		history := probe.NewHistory(20)
		tester := delayedProbe{make(chan struct{})}
		ctx, stop := context.WithTimeout(t.Context(), 3*time.Second)
		scan := startScan(ctx, "network", groups, history, tester, portable.ScanPlan{})
		initial := <-scan.updates
		if initial.first == nil || initial.first.ID != "early" || initial.first.NetworkID != "network" {
			stop()
			t.Fatal("first verified exit unavailable")
		}
		if cancel {
			scan.stop()
		} else {
			close(tester.next)
		}
		end := <-scan.updates
		scan.stop()
		stop()
		if len(history.Snapshot()) != 0 {
			t.Fatal("in-flight scan modified shared history")
		}
		if cancel {
			if !errors.Is(end.err, context.Canceled) {
				t.Fatal("canceled result accepted")
			}
		} else if end.err != nil || !end.result.Found || end.result.Selected.ID != "later" || end.result.Selected.RoundID != initial.first.RoundID || len(end.result.Candidates) != 2 {
			t.Fatal("scan did not finish in the original round")
		}
	}
}
