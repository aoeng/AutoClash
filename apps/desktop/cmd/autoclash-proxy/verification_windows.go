package main

import (
	"context"
	"time"

	"autoclash/apps/desktop/internal/core"
)

const (
	primaryCheckURL   = "https://www.gstatic.com/generate_204"
	alternateCheckURL = "https://cp.cloudflare.com/generate_204"
)

// Leave the outer probe deadline enough room to record an actual failure.
// A slow but previously working route gets more time than a fast route.
func verificationBudget(previousMS int, fast bool) time.Duration {
	if fast {
		return firstProbeTimeout - 100*time.Millisecond
	}
	if previousMS <= 0 {
		return 4500 * time.Millisecond
	}
	return time.Duration(1500+2*min(1600, max(650, previousMS))) * time.Millisecond
}

func verifyHTTPS(ctx context.Context, client *core.ControlClient, id string, previousMS int, fast bool) (int, bool, error) {
	// Both targets must use the same named outbound. Never substitute a
	// direct request or credit a different route with the result.
	if id == "" {
		return 0, false, nil
	}
	return verifyTargets(ctx, verificationBudget(previousMS, fast), func(call context.Context, target string, timeout time.Duration) (int, bool, error) {
		return client.Delay(call, "", id, target, timeout)
	})
}

type targetCheck func(context.Context, string, time.Duration) (int, bool, error)

// Hedge a slow first target. Each node consumes one shared time budget and
// contributes a single history sample, even if both endpoints are attempted.
func verifyTargets(parent context.Context, budget time.Duration, check targetCheck) (int, bool, error) {
	ctx, cancel := context.WithTimeout(parent, budget)
	defer cancel()
	if err := ctx.Err(); err != nil {
		return 0, false, err
	}
	deadline, _ := ctx.Deadline()
	type result struct {
		ms  int
		ok  bool
		err error
	}
	results := make(chan result, 2)
	probe := func(target string) {
		remaining := time.Until(deadline)
		if ctx.Err() != nil || remaining < time.Millisecond {
			results <- result{err: context.DeadlineExceeded}
			return
		}
		ms, ok, err := check(ctx, target, remaining)
		results <- result{ms, ok, err}
	}
	go probe(primaryCheckURL)
	timer := time.NewTimer(time.Until(deadline) / 3)
	defer timer.Stop()
	hedge := timer.C
	for completed := 0; completed < 2; {
		select {
		case <-ctx.Done():
			return 0, false, ctx.Err()
		case <-hedge:
			hedge = nil
			go probe(alternateCheckURL)
		case r := <-results:
			if err := ctx.Err(); err != nil {
				return 0, false, err
			}
			if r.err == nil && r.ok && r.ms >= 0 {
				return r.ms, true, nil
			}
			completed++
			if completed == 2 {
				return 0, false, r.err
			}
			if hedge != nil {
				hedge = nil
				go probe(alternateCheckURL)
			}
		}
	}
	return 0, false, nil
}
