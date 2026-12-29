// Package feedquality evaluates completed, independent subscription samples.
// It never changes the user's enabled sources or the active node selection.
package feedquality

import "time"

const (
	SampleSize = 30
	LowLimit   = 3
	Enough     = 8
	Rest       = time.Minute
)

type Review struct {
	// In-memory round identity. Wall clock timestamps can coincide on
	// fast back-to-back measurements, especially on Windows.
	round       string
	LowRounds   int       `json:"low_rounds,omitempty"`
	Reviewed    time.Time `json:"reviewed_at,omitzero"`
	LastSuccess time.Time `json:"last_success,omitzero"`
	// One inconclusive sample may be retried without a quality strike.
	Recheck time.Time `json:"recheck,omitzero"`
}

func (r Review) Restore(now time.Time) Review {
	if r.Reviewed.After(now) || r.Reviewed.IsZero() || now.Sub(r.Reviewed) > time.Hour {
		r.Reviewed, r.LowRounds, r.round = time.Time{}, 0, ""
	}
	if !r.Recheck.Equal(r.Reviewed.Add(RecheckDelay)) {
		r.Recheck = time.Time{}
	}
	if r.LastSuccess.After(now) {
		r.LastSuccess = time.Time{}
	}
	r.LowRounds = min(LowLimit, max(0, r.LowRounds))
	return r
}

const RecheckDelay = 12 * time.Second

func (r Review) Deferred() bool {
	return r.LowRounds > 0 || !r.Recheck.IsZero()
}

func (r Review) Retry() time.Time {
	if !r.Recheck.IsZero() {
		return r.Recheck
	}
	switch r.LowRounds {
	case 1:
		return r.Reviewed.Add(5 * time.Minute)
	case 2:
		return r.Reviewed.Add(10 * time.Minute)
	case LowLimit:
		return r.Reviewed.Add(30 * time.Minute)
	}
	return time.Time{}
}

func (r Review) Reduced() bool { return r.LowRounds >= LowLimit }

// Each sample has a stable, evenly spaced set of positions in the source.
// Rotate on later assessments instead of always retrying the same prefix.
func (r Review) Sample(ids []string) []string {
	if len(ids) <= SampleSize {
		return ids
	}
	offset := int(uint64(r.Reviewed.UnixNano()) % uint64(len(ids)))
	if r.Reviewed.IsZero() {
		offset = 0
	}
	out := make([]string, 0, SampleSize)
	for i := range SampleSize {
		out = append(out, ids[(offset+i*len(ids)/SampleSize)%len(ids)])
	}
	return out
}

func Poor(passed, tested int) bool { return tested > 0 && passed*100 < tested*5 }

// Only the owner of a successful, current round may advance a review.
func (r Review) Complete(round string, passed, tested int, at time.Time) Review {
	if round == "" || r.round == round || tested <= 0 || passed < 0 || passed > tested || at.IsZero() || at.Before(r.Reviewed) {
		return r
	}
	r.Reviewed, r.round, r.Recheck = at, round, time.Time{}
	if Poor(passed, tested) {
		r.LowRounds = min(LowLimit, r.LowRounds+1)
	} else {
		r.LowRounds = 0
	}
	return r
}
