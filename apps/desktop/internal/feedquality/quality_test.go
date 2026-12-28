package feedquality

import (
	"strconv"
	"testing"
	"time"
)

func TestBoundaryBackoffAndRecovery(t *testing.T) {
	if Poor(1, 20) || !Poor(1, 21) || Poor(0, 0) {
		t.Fatal("5% boundary")
	}
	now := time.Now()
	r := Review{}
	for i, delay := range []time.Duration{5, 10, 30, 30} {
		round := strconv.Itoa(i)
		r = r.Complete(round, 1, 30, now)
		if r.Reduced() != (i >= 2) || r.Retry() != now.Add(delay*time.Minute) {
			t.Fatal("backoff")
		}
		if r.Complete(round, 0, 30, now.Add(time.Second)) != r || r.Complete("empty", 0, 0, now.Add(time.Second)) != r {
			t.Fatal("duplicate or empty window")
		}
		now = r.Retry()
	}
	if r.Restore(now.Add(2*time.Hour)).Reduced() || r.Restore(r.Reviewed.Add(-time.Minute)).Reduced() {
		t.Fatal("stale policy restored")
	}
	if got := r.Complete("recover", 1, 20, now); got.LowRounds != 0 || !got.Retry().IsZero() {
		t.Fatal("did not recover")
	}
}

func TestEqualTimestampsDoNotMergeDistinctRounds(t *testing.T) {
	at := time.Unix(1000, 0)
	first := Review{}.Complete("a", 0, 30, at)
	next := first.Complete("b", 0, 30, at)
	if next.LowRounds != 2 || next.Complete("b", 0, 30, at.Add(time.Second)) != next || next.Complete("old", 0, 30, at.Add(-time.Minute)) != next {
		t.Fatal("round identity lost")
	}
}

func TestSamplesSpreadAcrossWholeSource(t *testing.T) {
	var ids []string
	for i := range 20000 {
		ids = append(ids, strconv.Itoa(i))
	}
	got := Review{}.Sample(ids)
	if len(got) != 30 || got[29] != "19333" {
		t.Fatal("sample is concentrated at the front")
	}
	next := Review{Reviewed: time.Unix(7, 13)}.Sample(ids)
	if next[0] == got[0] || len(next) != SampleSize {
		t.Fatal("sample did not rotate")
	}
}
