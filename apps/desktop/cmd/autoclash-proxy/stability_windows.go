package main

import (
	"math"
	"time"
)

// Ordinary probe failures already affect SuccessRate. Only a failed live
// connection confirmed by a working standby incurs the extra outage penalty.
const (
	stabilityMargin = 5.0
	stableWindow    = 5 * time.Minute
	faultWindow     = 30 * time.Minute
)

// Score already eligible nodes, never grant eligibility. The latest successful
// check anchors the series. History is newest first, and may be truncated when
// restored from a large snapshot. The bool indicates evidence beyond a single
// observation, so a cold pool can keep its original success/latency ordering.
func stabilityScore(check *recoveryHTTPS, history []measurementSample, now time.Time) (float64, bool) {
	if check == nil || !freshSample(check.At, now) || check.Latency < 0 ||
		!(check.SuccessRate > 0 && check.SuccessRate <= 1) {
		return 0, false
	}
	oldest, previous := check.At, check.At
	latency := float64(check.Latency)
	var changes, delta, outage float64
	streak := true
	for _, sample := range history[:min(len(history), sampleHistoryLimit)] {
		if !freshSample(sample.At, now) {
			continue
		}
		if !sample.Passed {
			streak = false
			if sample.ConfirmedFailure {
				outage = max(outage, 1-float64(now.Sub(sample.At))/float64(faultWindow))
			}
			continue
		}
		if !sample.At.Before(previous) || sample.Latency < 0 {
			continue
		}
		if previous.Sub(sample.At) > 2*healthyProbeInterval {
			break
		}
		if streak {
			oldest = sample.At
		}
		delta += math.Abs(latency - float64(sample.Latency))
		changes++
		previous, latency = sample.At, float64(sample.Latency)
	}

	// Smooth, bounded factors. A 350 ms handshake or 100 ms mean change
	// earns half of that component. A single probe has unknown jitter.
	jitter := 0.5
	if changes > 0 {
		jitter = 100 / (100 + delta/changes)
	}
	speed := 350 / (350 + float64(check.Latency))
	run := min(1.0, float64(check.At.Sub(oldest))/float64(stableWindow))
	fresh := 1 - float64(now.Sub(check.At))/float64(recoveryMaxAge)
	score := 35*check.SuccessRate + 20*speed + 15*jitter + 15*(1-outage) + 10*run + 5*fresh
	return score, changes > 0 || outage > 0
}
