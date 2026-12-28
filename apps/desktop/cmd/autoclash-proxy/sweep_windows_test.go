package main

import (
	"encoding/json"
	"strconv"
	"testing"
	"time"

	"autoclash/apps/desktop/internal/session"
	"autoclash/apps/desktop/internal/subscription"
)

func TestTwentyThousandNodesSweepAndResume(t *testing.T) {
	now := time.Now()
	nodes := make([]session.AggregatedNode, 20000)
	for i := range nodes {
		src := "large"
		if i >= 19500 {
			src = "small"
		}
		nodes[i] = session.AggregatedNode{Node: subscription.Node{Fingerprint: strconv.Itoa(i)}, SourceIDs: []string{src}}
	}
	for _, manual := range []bool{true, false} {
		health := map[string]healthSample{}
		opts := probeOptions{since: now, force: manual, idle: true, policy: nodePolicy{Blocked: map[string]bool{"0": true}}}
		for i := 1; i <= 1032; i++ {
			health[strconv.Itoa(i)] = healthSample{at: now.Add(-time.Minute), tries: 1}
		}
		seen := map[string]bool{}
		for batch := 0; batch < 100; batch++ {
			due, progress := pendingBatch(nodes, health, &opts, now)
			if len(due) == 0 {
				break
			}
			if progress.Total != 19999 || progress.Checked+len(due) != 19999 {
				t.Fatal("not an inventory total")
			}
			window := spreadSources(due, opts.batchLimit())
			if batch == 0 && window[1].SourceIDs[0] != "small" {
				t.Fatal("small source starved")
			}
			if batch == 0 {
				// A cancelled worker did not commit any samples.
				retry, unchanged := pendingBatch(nodes, health, &opts, now)
				if len(retry) != len(due) || unchanged != progress {
					t.Fatal("lost cancelled window")
				}
			}
			for _, item := range window {
				id := item.Node.Fingerprint
				if id == "0" || seen[id] {
					t.Fatal("duplicate or excluded probe")
				}
				seen[id] = true
				health[id] = healthSample{at: now, tries: 1, next: now.Add(time.Minute)}
			}
			progress.Checked += len(window)
			r := backgroundResult{sweep: progress}
			if r.continuing() != (len(window) < len(due)) {
				t.Fatal("batch mistaken for complete inventory")
			}
			if !r.continuing() {
				break
			}
		}
		want := 19999
		if !manual {
			want -= 1032
		}
		if len(seen) != want {
			t.Fatalf("checked %d of %d", len(seen), want)
		}
	}
}

func TestSweepProgressIsSeparateFromBatchAndHistory(t *testing.T) {
	r := backgroundResult{sweep: sweepProgress{Total: 20000, Checked: 1024}}
	report := measurement{Stage: "done", Total: 20000, Completed: 1024, Pending: 18976, HistorySaved: true}
	live := r.checkpoint(report)
	raw, err := json.Marshal(live)
	var data map[string]any
	if err != nil || json.Unmarshal(raw, &data) != nil || data["scan_total"] != float64(20000) || data["scan_checked"] != float64(1024) || data["total"] != float64(0) || live.Stage == "done" || report.Stage != "done" || live.HistorySaved {
		t.Fatal("invalid progress frame")
	}
	if len(boundedHistory(make([]measurementSample, 10), 20000)) != 2 {
		t.Fatal("unbounded history")
	}
}
