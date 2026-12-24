package main

import (
	"context"
	"encoding/json"
	"net/netip"
	"os"
	"sync"
	"testing"
	"time"

	"autoclash/apps/desktop/internal/core"
	"autoclash/apps/desktop/internal/subscription"
)

func TestPublicSubscriptionRouting(t *testing.T) {
	for _, kind := range []uint32{24, 53, 131} {
		if eligibleUplink(kind, "other") {
			t.Fatal("selected virtual adapter")
		}
	}
	if !eligibleUplink(6, "Ethernet") || !eligibleUplink(71, "Wi-Fi") || eligibleUplink(6, core.WindowsTunnelDevice) {
		t.Fatal("incorrect physical uplink selection")
	}
	if failureClass(subscription.ErrForbiddenFetchHost) != "blocked_dns" || failureClass(subscription.ErrInvalidFetchURL) != "address" {
		t.Fatal("DNS and URL failures must be distinct")
	}
	src := source{ID: "catalog", URL: "https://raw.githubusercontent.com/example"}
	if inventoryOptions(src, subscription.FetchOptions{}).MaxBytes != 12<<20 {
		t.Fatal("public URI list limit missing")
	}
	src.ID = "manual-1"
	if inventoryOptions(src, subscription.FetchOptions{}).MaxBytes != 0 {
		t.Fatal("manual source limit changed")
	}
}

// Opt-in integration check. Only built-in public sources, no user settings,
// no cache writes, no proxy or route changes. Do not log URLs or nodes.
func TestPublicSourceRefreshSmoke(t *testing.T) {
	if os.Getenv("AUTOCLASH_SMOKE_PUBLIC") != "1" {
		t.Skip("requires live public subscription requests")
	}
	raw, err := os.ReadFile("../../../../data/sources/catalog.json")
	var catalog struct {
		Sources []struct {
			ID              string
			SubscriptionURL string
		}
	}
	if err != nil || json.Unmarshal(raw, &catalog) != nil || len(catalog.Sources) == 0 {
		t.Fatal("invalid catalog")
	}
	p := capturePhysical()
	if p == nil {
		t.Fatal("missing uplink")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 110*time.Second)
	defer cancel()
	ips, err := p.lookupFunc()(ctx, "raw.githubusercontent.com")
	fake := false
	for _, ip := range ips {
		if netip.MustParsePrefix("198.18.0.0/15").Contains(ip) {
			fake = true
		}
	}
	if err != nil || fake || len(ips) == 0 {
		t.Fatal("physical DNS unavailable or synthetic")
	}
	var wg sync.WaitGroup
	slots := make(chan struct{}, 4)
	counts := make(chan int, len(catalog.Sources))
	a := adaptiveSession{inventory: map[string]sourceInventory{}}
	var mu sync.Mutex
	options := p.fetchOptions()
	for _, s := range catalog.Sources {
		wg.Go(func() {
			slots <- struct{}{}
			defer func() { <-slots }()
			result := fetchInventory(ctx, source{ID: s.ID, URL: s.SubscriptionURL}, sourceInventory{}, options)
			t.Logf("%s: imported=%d reason=%s", s.ID, len(result.nodes), result.reason)
			mu.Lock()
			a.request.Sources = append(a.request.Sources, source{ID: s.ID, URL: s.SubscriptionURL})
			a.inventory[s.ID] = result
			mu.Unlock()
			counts <- len(result.nodes)
		})
	}
	wg.Wait()
	close(counts)
	n := 0
	for count := range counts {
		if count > 0 {
			n++
		}
	}
	t.Logf("nonempty=%d/%d", n, len(catalog.Sources))
	now := time.Now()
	snapshot, _, _ := a.snapshot(now)
	data, err := json.Marshal(snapshot)
	if err != nil || len(data) > recoveryLimit {
		t.Fatal("inventory exceeds snapshot budget")
	}
	report := a.measurement(groupPlan{}, now, "done", "")
	rows, err := json.Marshal(report)
	if err != nil || len(rows) > reportLimit {
		t.Fatal("inventory exceeds report budget")
	}
	t.Logf("total=%d cache=%d recovery=%d report=%d", report.Total, len(snapshot.Nodes), len(data), len(rows))
	if n == 0 {
		t.Fatal("no usable public feed")
	}
}
