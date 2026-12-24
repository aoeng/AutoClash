package portable

import (
	"autoclash/apps/desktop/internal/selection"
	"autoclash/apps/desktop/internal/session"
	"testing"
)

func TestSelectionRetainsOnlyVerifiedManualNode(t *testing.T) {
	a := selection.Candidate{ID: "a", NetworkID: "one", RoundID: "new", ProbeSucceeded: true, LatencyMillis: 20}
	b := a
	b.ID, b.LatencyMillis = "b", 60
	old := State{Node: &b, Manual: true}
	result := session.Outcome{Found: true, Selected: a, Candidates: []selection.Candidate{b, a}}
	chosen := Selection(old, result)
	if !chosen.Manual || chosen.Node.ID != "b" || chosen.Nodes[0].ID != "a" {
		t.Fatal("manual choice or ranking lost")
	}
	for _, f := range []func(*selection.Candidate){
		func(n *selection.Candidate) { n.NetworkID = "other" },
		func(n *selection.Candidate) { n.RoundID = "old" },
		func(n *selection.Candidate) { n.ProbeSucceeded = false },
	} {
		result.Candidates[0] = b
		f(&result.Candidates[0])
		next := Selection(old, result)
		if next.Manual || next.Node.ID != "a" || len(next.Nodes) != 1 {
			t.Fatal("invalid manual selection retained")
		}
	}
	if next := Selection(old, session.Outcome{}); !next.Tunnel || next.State != "direct" || next.Node != nil {
		t.Fatal("missing fallback")
	}
}
