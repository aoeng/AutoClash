package main

import (
	"testing"
	"time"

	"autoclash/apps/desktop/internal/subscription"
)

func TestSourceProgressInventoryAndLateViewer(t *testing.T) {
	now := time.Now()
	inv := map[string]sourceInventory{}
	health := map[string]healthSample{"b": {at: now, tries: 3}}
	var report measurement
	publish := sourceReporter([]source{{ID: "slow"}, {ID: "fast"}}, inv, health, probeOptions{}, func(m measurement) { report = m })
	ready := make(chan refreshedSource, 2)
	stream := sourceStream{results: ready, total: 2, remaining: 2}
	node := func(id string) subscription.RuntimeNode {
		return subscription.RuntimeNode{Node: subscription.Node{Fingerprint: id}}
	}
	ready <- refreshedSource{"fast", sourceInventory{updated: now, nodes: []subscription.RuntimeNode{node("a"), node("b")}}}
	if !stream.receive(t.Context(), inv, publish) || report.Completed != 1 || report.Total != 2 || len(report.Nodes) != 2 || report.Nodes[0].Status != "queued" || report.Nodes[1].Status != "unavailable" {
		t.Fatal("partial feed did not publish pending and unavailable rows")
	}
	ready <- refreshedSource{"slow", sourceInventory{updated: now, nodes: []subscription.RuntimeNode{node("a")}}}
	if !stream.receive(t.Context(), inv, publish) || len(report.Nodes) != 2 || len(report.Nodes[0].Sources) != 2 {
		t.Fatal("shared source association lost")
	}
	wire := statusStream{enabled: true}
	if wire.progress(state{Background: &report}).Background.Nodes != nil {
		t.Fatal("hidden details leaked")
	}
	next := measurement{Stage: "https", Total: 1, Tests: map[string]probeUpdate{"a": {Status: "testing"}}}
	wire.progress(state{Background: &next})
	full := wire.detailsFor(&next)
	if len(full.Nodes) != 2 || full.Tests["a"].Status != "testing" || full.Total != 1 || next.Nodes != nil {
		t.Fatal("late observer lost live nodes or counters")
	}
}
