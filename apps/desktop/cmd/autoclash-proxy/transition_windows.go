package main

import (
	"context"
	"time"

	"autoclash/apps/desktop/internal/core"
	"autoclash/apps/desktop/internal/routing"
	"autoclash/apps/desktop/internal/selection"
)

type ruleAck struct {
	Revision uint64 `json:"revision"`
	Applied  bool   `json:"applied"`
}

// A reload may have reached the engine even if its response timed out.
// Reapply both the old rules and the old selection before claiming rollback.
func applyWithRollback(previous, next []routing.Rule, apply func([]routing.Rule) bool) (applied, safe bool) {
	if apply(next) {
		return true, true
	}
	return false, apply(previous)
}

func applyOrdinary(parent context.Context, engine *core.Process, node *selection.Candidate, rules []routing.Rule) bool {
	ctx, cancel := context.WithTimeout(parent, 5*time.Second)
	defer cancel()
	if engine.ApplyRules(ctx, rules) != nil {
		return false
	}
	id := "DIRECT"
	if node != nil {
		id = node.ID
	}
	if engine.Client.SelectProxy(ctx, groupName, id) != nil {
		return false
	}
	selected, err := engine.Client.SelectedProxy(ctx, groupName)
	return err == nil && selected == id
}

// A complete uplink can take the fast path only when all three initial
// observations agree. Once it changes or disappears, require a full quiet
// interval, including after an address or DNS change on the same interface.
func waitForStableUplink(parent context.Context, sample func() uplink, step, quiet, limit time.Duration) string {
	ctx, cancel := context.WithTimeout(parent, limit)
	defer cancel()
	if ctx.Err() != nil {
		return ""
	}
	first := sample()
	previous := first.identity()
	fast := previous != "" && first.gateway != 0 && len(first.addresses) > 0 && len(first.dns) > 0
	interval := quiet
	if fast {
		interval = step
	}
	timer := time.NewTimer(interval)
	defer timer.Stop()
	for n := 1; ; n++ {
		select {
		case <-ctx.Done():
			return ""
		case <-timer.C:
			id := sample().identity()
			if ctx.Err() != nil {
				return ""
			}
			if id != "" && id == previous {
				if !fast || n == 2 {
					return id
				}
			} else {
				fast = false
				interval = quiet
			}
			previous = id
			timer.Reset(interval)
		}
	}
}
