package main

import (
	"context"
	"net/http"
	"os"
	"slices"
	"testing"
	"time"

	"autoclash/apps/desktop/internal/catalog"
	"autoclash/apps/desktop/internal/core"
	"autoclash/apps/desktop/internal/subscription"
)

// Manual, anonymous health samples only. No TUN, user sources, application
// traffic, raw provider data, logs of transport errors or persistent cache.
func TestCloudPublicNodeSample(t *testing.T) {
	binary := os.Getenv("AUTOCLASH_SAMPLE_ENGINE")
	if binary == "" || os.Getenv("GITHUB_ACTIONS") != "true" || os.Getenv("GITHUB_EVENT_NAME") != "workflow_dispatch" {
		t.Skip("manual hosted lab only")
	}
	path := capturePhysical()
	if core.TunnelReady() || path == nil {
		t.Fatal("a clean physical network is required")
	}
	file, err := os.Open("../../../../data/sources/catalog.json")
	if err != nil {
		t.Fatal("missing static catalog")
	}
	seed, err := catalog.Read(file)
	_ = file.Close()
	if err != nil {
		t.Fatal("invalid public source policy")
	}
	ctx, cancel := context.WithTimeout(context.WithValue(t.Context(), physicalKey{}, path), 3*time.Minute)
	defer cancel()
	opts := path.fetchOptions()
	defer opts.Transport.(*http.Transport).CloseIdleConnections()
	var batches [][]subscription.RuntimeNode
	fetched := 0
	for _, s := range seed.Sources {
		if ctx.Err() != nil {
			break
		}
		fetchCtx, stop := context.WithTimeout(ctx, 7*time.Second)
		result := fetchInventory(fetchCtx, source{ID: s.ID, URL: s.SubscriptionURL}, sourceInventory{}, opts)
		stop()
		if len(result.nodes) == 0 {
			continue
		}
		fetched++
		batches = append(batches, result.nodes[:min(12, len(result.nodes))])
	}
	// Round robin prevents one large provider from taking the entire sample.
	seen := map[string]bool{}
	var sample []subscription.RuntimeNode
	for i := 0; i < 12 && len(sample) < 12; i++ {
		for _, batch := range batches {
			if i >= len(batch) || len(sample) == 12 {
				continue
			}
			node := batch[i]
			if !seen[node.Node.Fingerprint] {
				seen[node.Node.Fingerprint] = true
				sample = append(sample, node)
			}
		}
	}
	out := pinCandidates(ctx, sample)
	t.Logf("metric sources_available %d", fetched)
	t.Logf("metric sources_total %d", len(seed.Sources))
	t.Logf("metric sampled %d", len(sample))
	t.Logf("metric pinned %d", len(out))
	if len(out) == 0 {
		t.Fatal("no eligible public node")
	}
	pinned := time.Now()
	var pool probePool
	lease, _, err := pool.acquire(ctx, binary, path, out)
	if err != nil {
		t.Fatal("sample engine unavailable")
	}
	defer lease.close()
	engine := lease.process
	// Measure through an explicitly selected, read-back proxy. Route
	// readiness or a DIRECT request alone must not count as a working exit.
	type verified struct {
		id string
		ms int
		ok bool
	}
	results := make(chan verified, len(out))
	started := time.Now()
	for _, node := range out {
		go func() {
			ms, ok, err := verifyHTTPS(ctx, engine.Client, node.Name, 0, false)
			results <- verified{node.Name, ms, ok && err == nil}
		}()
	}
	var delays []int
	var usable []string
	connected := false
	for range out {
		r := <-results
		if !r.ok {
			continue
		}
		if len(delays) == 0 {
			t.Logf("metric first_verified_ms %d", time.Since(started).Milliseconds())
		}
		delays = append(delays, r.ms)
		usable = append(usable, r.id)
		if !connected {
			check, stop := context.WithTimeout(ctx, 5*time.Second)
			if engine.Client.SelectProxy(check, groupName, r.id) == nil {
				selected, err := engine.Client.SelectedProxy(check, groupName)
				if err == nil && selected == r.id {
					_, ok, err := verifyHTTPS(check, engine.Client, groupName, 0, false)
					if ok && err == nil {
						connected = true
						t.Logf("metric first_selected_https_ms %d", time.Since(pinned).Milliseconds())
					}
				}
			}
			stop()
		}
	}
	udpTested, udpPassed, replies, bestUDP := 0, 0, 0, int64(0)
	for _, id := range usable {
		if udpTested >= 3 {
			break
		}
		check, stop := context.WithTimeout(ctx, 4*time.Second)
		if engine.Client.SelectProxy(check, groupName, id) == nil {
			udpTested++
			udp := measureSTUN(check, engine)
			replies += udp.Received
			if udp.Received >= 2 {
				if udpPassed == 0 || udp.Latency < bestUDP {
					bestUDP = udp.Latency
				}
				udpPassed++
			}
		}
		stop()
	}
	t.Logf("metric https_verified %d", len(delays))
	t.Logf("metric udp_tested %d", udpTested)
	t.Logf("metric udp_replies %d", replies)
	t.Logf("metric udp_qualified %d", udpPassed)
	if udpPassed > 0 {
		t.Logf("metric best_udp_ms %d", bestUDP)
	}
	if !connected || core.TunnelReady() {
		t.Fatal("no verified HTTPS sample or unexpected tunnel activation")
	}
	slices.Sort(delays)
	t.Logf("metric best_https_ms %d", delays[0])
	t.Logf("metric median_https_ms %d", (delays[(len(delays)-1)/2]+delays[len(delays)/2])/2)
}
