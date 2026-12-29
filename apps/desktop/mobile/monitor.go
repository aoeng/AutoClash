package mobile

import (
	"context"
	"time"

	"autoclash/apps/desktop/internal/core"
	"autoclash/apps/desktop/internal/portable"
	"github.com/metacubex/mihomo/tunnel"
)

// Status polling can stop when the UI is suspended. Keep the monitor tied
// to the actual engine lifetime and cancel it before handing the OS fd back.
func (c *connection) monitorLoop(ctx context.Context) {
	tick := time.NewTicker(2 * time.Second)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-tick.C:
			c.review(ctx, now)
		}
	}
}

func (c *connection) review(ctx context.Context, now time.Time) {
	c.mu.Lock()
	job := c.monitor.Prepare(c.state, now)
	if job == nil || ctx.Err() != nil {
		c.mu.Unlock()
		return
	}
	call, cancel := context.WithCancel(ctx)
	c.cancelReview = cancel
	history, fields := c.history, c.fields
	c.mu.Unlock()

	next := job.Run(call, history, httpsProbe{fields: fields})
	c.mu.Lock()
	defer c.mu.Unlock()
	defer cancel()
	c.cancelReview = nil
	if next == nil || call.Err() != nil || !job.Current(c.monitor, c.state, c.networkID) || activeNetwork.Load() != c.network {
		return
	}
	if !applyReview(c.state, next.State, fields) {
		return
	}
	c.monitor, c.history, c.state, c.best = next.Monitor, next.History, next.State, next.Best.ID
}

// Reuse a loaded selector on ordinary checks. An untested node never enters
// the engine: only load new members after the monitor verifies them.
func applyReview(old, next portable.State, fields map[string]map[string]any) bool {
	choice := "DIRECT"
	if next.Node != nil {
		choice = next.Node.ID
	}
	loaded := make(map[string]bool, len(old.Nodes))
	for _, n := range old.Nodes {
		loaded[n.ID] = true
	}
	for _, n := range next.Nodes {
		if loaded[n.ID] {
			continue
		}
		out := make([]core.Outbound, 0, len(next.Nodes))
		for _, member := range next.Nodes {
			if fields[member.ID] == nil {
				return false
			}
			out = append(out, core.Outbound{Name: member.ID, Fields: fields[member.ID]})
		}
		return replaceNodes(out, choice)
	}
	if old.Node != nil && choice == old.Node.ID || old.Node == nil && next.Node == nil {
		return true
	}
	return setChoice(tunnel.Proxies(), choice)
}
