package main

import (
	"context"
	"net/netip"
	"sync"
	"time"

	"autoclash/apps/desktop/internal/subscription"
)

// Scoped to one captured physical path. Never cache subscription fetch
// destinations or share addresses between sessions, adapters or users.
type pinCache struct {
	mu      sync.Mutex
	entries map[string]*pinEntry
}
type pinEntry struct {
	ready     chan struct{}
	addresses []netip.Addr
	until     time.Time
	err       error
}

func (c *pinCache) resolve(ctx context.Context, host string, lookup func(context.Context, string) ([]netip.Addr, error)) ([]netip.Addr, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	c.mu.Lock()
	if c.entries == nil {
		c.entries = make(map[string]*pinEntry)
	}
	if e := c.entries[host]; e != nil && (e.until.IsZero() || time.Now().Before(e.until)) {
		c.mu.Unlock()
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-e.ready:
			return e.addresses, e.err
		}
	}
	if len(c.entries) >= 1024 {
		for key, item := range c.entries {
			if !item.until.IsZero() {
				delete(c.entries, key)
				break
			}
		}
	}
	entry := &pinEntry{ready: make(chan struct{})}
	c.entries[host] = entry
	c.mu.Unlock()
	addresses, err := subscription.ResolvePublicWith(ctx, host, lookup)
	if ctx.Err() != nil {
		addresses, err = nil, ctx.Err()
	}
	c.mu.Lock()
	entry.addresses, entry.err = addresses, err
	if err != nil {
		delete(c.entries, host)
	} else {
		entry.until = time.Now().Add(time.Minute)
	}
	close(entry.ready)
	c.mu.Unlock()
	return addresses, err
}

func (p *physicalPath) pinAddresses(ctx context.Context, host string) ([]netip.Addr, error) {
	if p == nil {
		return subscription.ResolvePublicWith(ctx, host, nil)
	}
	return p.pins.resolve(ctx, host, p.lookupFunc())
}
