// Package selection provides deterministic automatic node selection for one
// explicit subscription and network-probe round.
package selection

import (
	"errors"
	"math"
	"sort"
	"strings"
)

var (
	ErrMissingRoundContext = errors.New("network and probe round are required")
	ErrDuplicateNodeID     = errors.New("probe round contains a duplicate node ID")
)

// Candidate contains information relevant to choosing a node. Probe results
// only belong to CurrentNetworkID and CurrentRoundID. RecentSuccessRate must
// be computed from recent samples on that same network.
type Candidate struct {
	// Display-only inventory rows may be waiting or invalid. The selector
	// always receives the verified candidate list separately.
	ProbeStatus       string  `json:"probe_status,omitempty"`
	ID                string  `json:"id"`
	Name              string  `json:"name"`
	Country           string  `json:"country,omitempty"`
	City              string  `json:"city,omitempty"`
	NetworkID         string  `json:"network_id"`
	RoundID           string  `json:"round_id"`
	ProbeSucceeded    bool    `json:"probe_succeeded"`
	LatencyMillis     int     `json:"latency_ms"`
	RecentSuccessRate float64 `json:"recent_success_rate"`
	// Portable ranking is local to one validated round. Never accept an
	// externally supplied score or persist it as a successful observation.
	StabilityScore float64 `json:"-"`
}

// SelectBest returns the successful node with the highest recent same-network
// success rate, then lowest latency in the current probe round. Ties resolve by
// case-insensitive name and stable node ID. Results from other rounds and
// networks cannot be selected.
func SelectBest(candidates []Candidate, currentNetworkID, currentRoundID string) (Candidate, bool, error) {
	if strings.TrimSpace(currentNetworkID) == "" || strings.TrimSpace(currentRoundID) == "" {
		return Candidate{}, false, ErrMissingRoundContext
	}

	seenIDs := make(map[string]struct{}, len(candidates))
	valid := make([]Candidate, 0, len(candidates))
	for _, candidate := range candidates {
		if candidate.NetworkID != currentNetworkID || candidate.RoundID != currentRoundID {
			continue
		}
		if _, exists := seenIDs[candidate.ID]; exists {
			return Candidate{}, false, ErrDuplicateNodeID
		}
		seenIDs[candidate.ID] = struct{}{}
		if strings.TrimSpace(candidate.ID) == "" || !validSuccessRate(candidate.RecentSuccessRate) || !candidate.ProbeSucceeded || candidate.LatencyMillis < 0 {
			continue
		}
		valid = append(valid, candidate)
	}

	if len(valid) == 0 {
		return Candidate{}, false, nil
	}

	sort.Slice(valid, func(left, right int) bool {
		first := valid[left]
		second := valid[right]
		if first.RecentSuccessRate != second.RecentSuccessRate {
			return first.RecentSuccessRate > second.RecentSuccessRate
		}
		if first.LatencyMillis != second.LatencyMillis {
			return first.LatencyMillis < second.LatencyMillis
		}
		firstName := strings.ToLower(strings.TrimSpace(first.Name))
		secondName := strings.ToLower(strings.TrimSpace(second.Name))
		if firstName != secondName {
			return firstName < secondName
		}
		return first.ID < second.ID
	})

	return valid[0], true, nil
}

func validSuccessRate(rate float64) bool {
	return !math.IsNaN(rate) && !math.IsInf(rate, 0) && rate >= 0 && rate <= 1
}
