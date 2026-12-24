package probe

import (
	"testing"
	"time"
)

func TestSnapshotIsACopy(t *testing.T) {
	t.Parallel()

	history := NewHistory(2)
	at := time.Now()
	history.Record("wifi", "fp", true, 12, at)

	snapshot := history.Snapshot()
	snapshot["wifi\x00fp"][0].Succeeded = false

	if history.RecentSuccessRate("wifi", "fp") != 1 {
		t.Fatal("mutating the snapshot changed the stored history")
	}
}

func TestRestoreReplacesAndBounds(t *testing.T) {
	t.Parallel()

	history := NewHistory(2)
	now := time.Now()
	restored := map[string][]Sample{
		"wifi\x00fp": {
			{Succeeded: true, LatencyMillis: 10, At: now},
			{Succeeded: true, LatencyMillis: 20, At: now.Add(time.Millisecond)},
			{Succeeded: false, LatencyMillis: 30, At: now.Add(2 * time.Millisecond)},
		},
	}

	history.Restore(restored)

	snapshot := history.Snapshot()
	if got := len(snapshot["wifi\x00fp"]); got != 2 {
		t.Fatalf("restored window length = %d, want 2", got)
	}
	if history.RecentSuccessRate("wifi", "fp") != 0.5 {
		t.Fatalf("restored rate = %v, want 0.5", history.RecentSuccessRate("wifi", "fp"))
	}
}

func TestRestoreRoundTripsSnapshot(t *testing.T) {
	t.Parallel()

	original := NewHistory(5)
	now := time.Now()
	original.Record("wifi", "fp", true, 11, now)
	original.Record("wifi", "fp", false, 22, now.Add(time.Millisecond))

	restored := NewHistory(5)
	restored.Restore(original.Snapshot())

	if restored.RecentSuccessRate("wifi", "fp") != original.RecentSuccessRate("wifi", "fp") {
		t.Fatal("restored history did not preserve the success rate")
	}
}
