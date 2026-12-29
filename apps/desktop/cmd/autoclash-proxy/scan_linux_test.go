package main

import (
	"context"
	"errors"
	"testing"
	"time"

	"autoclash/apps/desktop/internal/portable"
	"autoclash/apps/desktop/internal/probe"
	"autoclash/apps/desktop/internal/selection"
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

func TestLinuxMonitorSurvivesInterruptedScan(t *testing.T) {
	now := time.Now()
	verified := selection.Candidate{ID: "main", ProbeSucceeded: true, NetworkID: "network", RoundID: "live"}
	groups := []session.SourceNodes{{SourceID: "new", Nodes: []subscription.Node{{Fingerprint: "main"}, {Fingerprint: "backup"}}}}
	c := connection{network: "network", groups: groups, view: portable.NewView(groups, "https", 0, 2), current: state{State: "running", Tunnel: true, Node: &verified, Manual: true, Nodes: []selection.Candidate{verified}}}
	c.beginScan(now)
	after := now.Add(time.Minute)
	if c.monitor == nil || c.monitor.Prepare(c.current, after) != nil {
		t.Fatal("active scan did not suspend monitor")
	}
	before := c.current.Version
	c.current = c.monitor.Checkpoint(c.current)
	if c.current.Measuring || c.current.Progress != nil || c.current.Version == before || !c.current.Manual || c.current.Node.ID != "main" || c.monitor.Prepare(c.current, after) == nil || len(c.current.Inventory) != 2 || c.current.Sources["new"].Passed != 1 {
		t.Fatal("interrupted scan lost its installed membership or review")
	}
}

type sweepProbe struct{}

func (sweepProbe) Probe(_ context.Context, n subscription.Node) probe.Outcome {
	return probe.Outcome{Succeeded: n.Fingerprint == "backup", LatencyMillis: 42}
}

func TestLinuxGuardedSwitchAcknowledgementAndStop(t *testing.T) {
	groups := []session.SourceNodes{{SourceID: "source", Nodes: []subscription.Node{{Fingerprint: "broken"}, {Fingerprint: "backup"}}}}
	for _, interrupt := range []bool{false, true} {
		h := probe.NewHistory(10)
		ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
		job := startScan(ctx, "wifi", groups, h, sweepProbe{}, portable.ScanPlan{Manual: true, Priority: "broken", Guard: &portable.SweepGuard{Probe: sweepProbe{}}})
		first := <-job.updates
		move := <-job.updates
		if first.first == nil || move.replaces != "broken" || move.first == nil || move.first.ID != "backup" || move.accepted == nil {
			cancel()
			job.stop()
			t.Fatal("no verified handoff")
		}
		if interrupt {
			job.stop()
		} else {
			move.accepted <- "backup"
		}
		last := <-job.updates
		job.stop()
		cancel()
		if interrupt && last.err == nil || !interrupt && (last.err != nil || last.result.Selected.ID != "backup" || len(last.result.Results) != 2) || len(h.Snapshot()) > 0 {
			t.Fatal("handoff lost progress or cancellation")
		}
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
