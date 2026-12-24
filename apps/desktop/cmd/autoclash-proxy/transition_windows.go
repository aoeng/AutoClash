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

func waitForStableUplink(parent context.Context, sample func() string, interval, limit time.Duration) bool {
	ctx, cancel := context.WithTimeout(parent, limit)
	defer cancel()
	tick := time.NewTicker(interval)
	defer tick.Stop()
	previous := sample()
	for {
		select {
		case <-ctx.Done():
			return false
		case <-tick.C:
			id := sample()
			if id != "" && id == previous {
				return ctx.Err() == nil
			}
			previous = id
		}
	}
}
