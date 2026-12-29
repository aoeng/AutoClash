package portable

import (
	"cmp"
	"math"
	"strings"
	"time"

	"autoclash/apps/desktop/internal/probe"
	"autoclash/apps/desktop/internal/selection"
	"autoclash/apps/desktop/internal/session"
)

func eligible(c selection.Candidate, network, round string) bool {
	return c.NetworkID == network && c.RoundID == round && strings.TrimSpace(c.ID) != "" &&
		c.ProbeSucceeded && c.LatencyMillis >= 0 && c.RecentSuccessRate >= 0 && c.RecentSuccessRate <= 1
}

func compareRank(a, b selection.Candidate) int {
	if d := cmp.Compare(b.StabilityScore, a.StabilityScore); d != 0 {
		return d
	}
	if d := cmp.Compare(b.RecentSuccessRate, a.RecentSuccessRate); d != 0 {
		return d
	}
	if d := cmp.Compare(a.LatencyMillis, b.LatencyMillis); d != 0 {
		return d
	}
	if d := strings.Compare(strings.ToLower(strings.TrimSpace(a.Name)), strings.ToLower(strings.TrimSpace(b.Name))); d != 0 {
		return d
	}
	return strings.Compare(a.ID, b.ID)
}

// Rank validates the merged round and changes only its automatic winner
// and in-memory scores. Do not break alignment with Results or Aggregated.
// With no repeated observations, retain the standard cold-start ordering.
func Rank(result *session.Outcome, history *probe.History, network, round string, now time.Time) error {
	winner, found, err := selection.SelectBest(result.Candidates, network, round)
	result.Selected, result.Found, result.Mode = winner, found, "direct"
	if err != nil || !found {
		return err
	}
	result.Mode = "automatic"
	best := -1
	hasHistory := false
	for i := range result.Candidates {
		c := &result.Candidates[i]
		c.StabilityScore = 0
		if !eligible(*c, network, round) {
			continue
		}
		if history != nil {
			var known bool
			c.StabilityScore, known = stableScore(*c, history.Samples(network, c.ID), now)
			hasHistory = hasHistory || known
		}
		if best < 0 || compareRank(*c, result.Candidates[best]) < 0 {
			best = i
		}
	}
	if hasHistory && best >= 0 {
		result.Selected = result.Candidates[best]
	} else {
		for i := range result.Candidates {
			result.Candidates[i].StabilityScore = 0
		}
		result.Selected.StabilityScore = 0
	}
	return nil
}

// These hosts observe HTTPS checks, not Windows per-socket failure signals.
// Normalize the five measurable components rather than inventing a fault count.
func stableScore(c selection.Candidate, samples []probe.Sample, now time.Time) (float64, bool) {
	const freshnessWindow = time.Hour
	var newest, prev, oldest time.Time
	var delta, prevMS float64
	var changes, observed, successes int
	uninterrupted := true
	for i := len(samples) - 1; i >= 0; i-- {
		s := samples[i]
		if s.At.IsZero() || s.At.After(now) || now.Sub(s.At) > freshnessWindow {
			continue
		}
		observed++
		if !s.Succeeded || s.LatencyMillis < 0 {
			uninterrupted = false
			continue
		}
		successes++
		if newest.IsZero() {
			newest, oldest = s.At, s.At
		} else if s.At.Before(prev) {
			if prev.Sub(s.At) > 16*time.Minute {
				uninterrupted = false
			} else {
				delta += math.Abs(prevMS - float64(s.LatencyMillis))
				changes++
			}
			if uninterrupted {
				oldest = s.At
			}
		}
		prev, prevMS = s.At, float64(s.LatencyMillis)
	}
	rate := c.RecentSuccessRate
	fresh := 0.0
	if !newest.IsZero() {
		rate = float64(successes) / float64(observed)
		fresh = 1 - float64(now.Sub(newest))/float64(freshnessWindow)
	}
	speed := 350 / (350 + float64(c.LatencyMillis))
	jitter := 0.5
	if changes > 0 {
		jitter = 100 / (100 + delta/float64(changes))
	}
	run := min(1.0, float64(newest.Sub(oldest))/float64(5*time.Minute))
	score := (35*rate + 20*speed + 15*jitter + 10*run + 5*fresh) * 100 / 85
	return score, observed > 1
}
