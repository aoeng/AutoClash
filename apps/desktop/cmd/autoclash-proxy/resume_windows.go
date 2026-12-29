package main

import (
	"context"
	"net"
	"net/netip"
	"time"

	"autoclash/apps/desktop/internal/core"
)

// Resume only an uninterrupted, still-requested session. No adapter or
// controller is ever parked across stop, client disconnect or a new uplink.
func (a *adaptiveSession) canResume(current state, network string, now time.Time) bool {
	if a == nil || !current.Grouped || !current.Tunnel || network == "" || a.network != network ||
		a.deferred || a.forcedRunning || a.force || !a.resumeSweep.IsZero() ||
		len(current.Groups) == 0 || a.expired(current.Groups, now) {
		return false
	}
	for _, rule := range current.Temporary {
		if !rule.Until.After(now) {
			return false
		}
	}
	for _, g := range current.Groups {
		if g.Node == nil {
			continue
		}
		h := a.health[g.Node.ID]
		if a.request.Policy.Blocked[g.Node.ID] || h.tries != 0 || !h.check.usable(now) {
			return false
		}
	}
	return true
}

func (a *adaptiveSession) resumeTunnel(parent context.Context, p *core.Process, current state, generation uint64) bool {
	if p == nil || !a.canResume(current, networkID(), time.Now()) || !a.path.valid() || !p.TunnelHealthy() {
		return false
	}
	ctx, cancel := context.WithTimeout(parent, 450*time.Millisecond)
	defer cancel()
	// A live interface alone is insufficient after wake. Confirm that the
	// owned controller still has each selector and that the TUN handles DNS.
	for _, g := range current.Groups {
		got, err := p.Client.SelectedProxy(ctx, core.SelectorName(g.Group, groupName))
		if err != nil || got != nodeChoice(g) {
			return false
		}
	}
	resolver := net.Resolver{PreferGo: true, Dial: func(ctx context.Context, network, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, network, "198.18.0.2:53")
	}}
	ips, err := resolver.LookupNetIP(ctx, "ip4", newRequestID()+".example.test")
	if err != nil || len(ips) == 0 || !netip.MustParsePrefix("198.18.0.0/16").Contains(ips[0]) {
		return false
	}
	now := time.Now()
	if !p.TunnelHealthy() || !a.path.valid() || !a.canResume(current, networkID(), now) || ctx.Err() != nil || generation != resumeGeneration(ctx) {
		return false
	}
	a.restartAfterWake(current.Groups, now)
	return true
}

func (a *adaptiveSession) restartAfterWake(groups []groupState, now time.Time) {
	// Detach every old job, including late download results for unchanged
	// sources. Only already-committed, same-network results may survive.
	a.pool.retain(nil)
	a.changeSources(a.request, now)
	a.manualBatch = manualBatch{}
	for _, g := range groups {
		if g.Node == nil {
			continue
		}
		id := g.Node.ID
		h := a.health[id]
		h.next = time.Time{}
		a.health[id] = h
	}
}
