package portable

import (
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"autoclash/apps/desktop/internal/probe"
	"autoclash/apps/desktop/internal/selection"
	"autoclash/apps/desktop/internal/session"
)

func TestPortableRankFavorsStableRouteWithoutOverridingManual(t *testing.T) {
	now := time.Now()
	candidate := func(id string, delay int) selection.Candidate {
		return selection.Candidate{ID: id, NetworkID: "wifi", RoundID: "r", ProbeSucceeded: true, LatencyMillis: delay, RecentSuccessRate: 1}
	}
	slow, variable := candidate("stable", 110), candidate("spike", 80)
	out := session.Outcome{Candidates: []selection.Candidate{variable, slow}}
	h := probe.NewHistory(10)
	for _, n := range out.Candidates {
		h.Record("other", n.ID, true, 1000, now.Add(-time.Minute))
		h.Record("wifi", n.ID, true, 1000, now.Add(-2*time.Hour))
		h.Record("wifi", n.ID, true, n.LatencyMillis, now.Add(-time.Minute))
	}
	if err := Rank(&out, h, "wifi", "r", now); err != nil || out.Selected.ID != variable.ID || out.Selected.StabilityScore != 0 {
		t.Fatal("stale or foreign history changed the cold ordering")
	}
	h.Record("wifi", variable.ID, true, 1200, now.Add(-30*time.Second))
	h.Record("wifi", variable.ID, true, 80, now)
	h.Record("wifi", slow.ID, true, 110, now)
	if err := Rank(&out, h, "wifi", "r", now); err != nil || out.Selected.ID != slow.ID || out.Selected.StabilityScore <= 0 || out.Candidates[0].ID != variable.ID {
		t.Fatal("stability ignored or candidate/result mapping changed")
	}
	next := Selection(State{Manual: true, Node: &variable}, out)
	if !next.Manual || next.Node.ID != variable.ID || next.Nodes[0].ID != slow.ID {
		t.Fatal("automatic score should rank backups without overriding a healthy manual selection")
	}
	data, err := json.Marshal(out.Selected)
	if err != nil || strings.Contains(strings.ToLower(string(data)), "score") {
		t.Fatal("internal ranking leaked into the wire protocol")
	}
	saved := h.Samples("wifi", slow.ID)
	saved[0].Succeeded = false
	if !h.Samples("wifi", slow.ID)[0].Succeeded {
		t.Fatal("external observer changed history")
	}
}

func TestPortableRankingPreservesEligibilityAndTies(t *testing.T) {
	now := time.Now()
	a := selection.Candidate{ID: "a", NetworkID: "n", RoundID: "r", ProbeSucceeded: true, LatencyMillis: 35, RecentSuccessRate: 1}
	b, other, old, failed := a, a, a, a
	b.ID = "b"
	other.NetworkID = "other"
	old.RoundID = "old"
	failed.ID, failed.ProbeSucceeded = "failed", false
	nodes := []selection.Candidate{b, a, other, old, failed}
	h := probe.NewHistory(10)
	for _, id := range []string{"a", "b"} {
		h.Record("n", id, true, 35, now.Add(-time.Minute))
		h.Record("n", id, true, 35, now)
	}
	for range 2 {
		out := session.Outcome{Candidates: nodes}
		if err := Rank(&out, h, "n", "r", now); err != nil || out.Selected.ID != "a" || len(Selection(State{}, out).Nodes) != 2 {
			t.Fatal("stale, failed, or non-deterministic candidate")
		}
		slices.Reverse(nodes)
	}
	out := session.Outcome{Candidates: []selection.Candidate{a, a}}
	if !errors.Is(Rank(&out, h, "n", "r", now), selection.ErrDuplicateNodeID) || out.Found {
		t.Fatal("duplicate accepted")
	}
	out.Candidates = []selection.Candidate{other, old, failed}
	if err := Rank(&out, h, "n", "r", now); err != nil || out.Found || out.Mode != "direct" {
		t.Fatal("empty selection should remain direct")
	}
}
