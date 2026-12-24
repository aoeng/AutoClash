package selection

import (
	"errors"
	"math"
	"testing"
)

func TestSelectBestUsesRecentSuccessRateThenRoundLatency(t *testing.T) {
	t.Parallel()

	candidates := []Candidate{
		candidate("fast", "Fast", 40, 0.98),
		candidate("reliable", "Reliable", 74, 1),
		candidate("slow", "Slow", 120, 0.98),
		candidate("not-tested", "Not tested", 5, 1),
	}
	candidates[3].ProbeSucceeded = false

	winner, found, err := SelectBest(candidates, "wifi-a", "round-1")
	if err != nil {
		t.Fatal(err)
	}
	if !found {
		t.Fatal("expected an available node")
	}
	if winner.ID != "reliable" {
		t.Fatalf("winner = %q, want reliable", winner.ID)
	}
}

func TestSelectBestUsesLatencyAndStableNameForTies(t *testing.T) {
	t.Parallel()

	t.Run("lower latency", func(t *testing.T) {
		t.Parallel()
		candidates := []Candidate{
			candidate("slow", "A", 60, 1),
			candidate("fast", "B", 35, 1),
		}
		assertWinner(t, candidates, "fast")
	})

	t.Run("case insensitive name then id", func(t *testing.T) {
		t.Parallel()
		candidates := []Candidate{
			candidate("z", "Tokyo", 35, 1),
			candidate("b", "Japan", 35, 1),
			candidate("a", "jApAn", 35, 1),
		}
		assertWinner(t, candidates, "a")
	})
}

func TestSelectBestExcludesOtherNetworksRoundsAndUnsuccessfulNodes(t *testing.T) {
	t.Parallel()

	wrongNetwork := candidate("wrong-network", "", 1, 1)
	wrongNetwork.NetworkID = "ethernet"
	wrongRound := candidate("wrong-round", "", 1, 1)
	wrongRound.RoundID = "old-round"
	unavailable := candidate("failed", "", 1, 1)
	unavailable.ProbeSucceeded = false

	winner, found, err := SelectBest(
		[]Candidate{wrongNetwork, wrongRound, unavailable},
		"wifi-a",
		"round-1",
	)
	if err != nil {
		t.Fatal(err)
	}
	if found {
		t.Fatalf("unexpected winner: %#v", winner)
	}
}

func TestSelectBestReportsDuplicateCurrentRoundNodeIDs(t *testing.T) {
	t.Parallel()

	first := candidate("same", "First", 15, 1)
	second := candidate("same", "Second", 25, 1)
	_, found, err := SelectBest([]Candidate{first, second}, "wifi-a", "round-1")
	if found {
		t.Fatal("duplicate node ID must not produce a winner")
	}
	if !errors.Is(err, ErrDuplicateNodeID) {
		t.Fatalf("error = %v, want ErrDuplicateNodeID", err)
	}
}

func TestSelectBestRejectsMissingRoundContext(t *testing.T) {
	t.Parallel()

	_, _, err := SelectBest(nil, " ", "round-1")
	if !errors.Is(err, ErrMissingRoundContext) {
		t.Fatalf("error = %v, want ErrMissingRoundContext", err)
	}
}

func TestSelectBestSkipsInvalidValues(t *testing.T) {
	t.Parallel()

	invalidRate := candidate("invalid", "", 1, math.NaN())
	negativeLatency := candidate("negative", "", -1, 1)
	_, found, err := SelectBest(
		[]Candidate{invalidRate, negativeLatency},
		"wifi-a",
		"round-1",
	)
	if err != nil {
		t.Fatal(err)
	}
	if found {
		t.Fatal("invalid candidates must not be selected")
	}
}

func TestSelectBestIgnoresNodeFromAnotherRound(t *testing.T) {
	t.Parallel()

	current := candidate("same", "Current", 50, 1)
	stale := candidate("same", "Stale", 1, 1)
	stale.RoundID = "old-round"

	assertWinner(t, []Candidate{stale, current}, "same")
}

func assertWinner(t *testing.T, candidates []Candidate, wantID string) {
	t.Helper()
	winner, found, err := SelectBest(candidates, "wifi-a", "round-1")
	if err != nil {
		t.Fatal(err)
	}
	if !found {
		t.Fatal("expected an available node")
	}
	if winner.ID != wantID {
		t.Fatalf("winner = %q, want %q", winner.ID, wantID)
	}
}

func candidate(id, name string, latency int, recentSuccessRate float64) Candidate {
	return Candidate{
		ID:                id,
		Name:              name,
		Country:           "Japan",
		City:              "Tokyo",
		NetworkID:         "wifi-a",
		RoundID:           "round-1",
		ProbeSucceeded:    true,
		LatencyMillis:     latency,
		RecentSuccessRate: recentSuccessRate,
	}
}
