package main

import (
	"context"
	"net"
	"net/http"
	"os"
	"slices"
	"strconv"
	"testing"
	"time"

	"autoclash/apps/desktop/internal/catalog"
	"autoclash/apps/desktop/internal/core"
	"autoclash/apps/desktop/internal/subscription"
)

// Diversify within each source before round-robin across the catalog.
func publicCandidates(nodes []subscription.RuntimeNode) []subscription.RuntimeNode {
	var sample []subscription.RuntimeNode
	ids, hosts, protocols := map[string]bool{}, map[string]bool{}, map[string]bool{}
	for pass := 0; pass < 3; pass++ {
		for _, n := range nodes {
			if len(sample) == 12 {
				return sample
			}
			v := n.Node
			if ids[v.Fingerprint] || pass < 2 && (hosts[v.Server] || n.Fields["udp"] == false) || pass == 0 && protocols[v.Type] {
				continue
			}
			sample = append(sample, n)
			ids[v.Fingerprint], hosts[v.Server], protocols[v.Type] = true, true, true
		}
	}
	return sample
}

// Manual, anonymous health samples only. No TUN, user sources, application
// traffic, raw provider data, logs of transport errors or persistent cache.
func TestCloudPublicNodeSample(t *testing.T) {
	binary := os.Getenv("AUTOCLASH_SAMPLE_ENGINE")
	if binary == "" || os.Getenv("GITHUB_ACTIONS") != "true" || os.Getenv("GITHUB_EVENT_NAME") != "workflow_dispatch" || os.Getenv("GITHUB_REPOSITORY") != "aoeng/AutoClash" || os.Getenv("AUTOCLASH_RUNNER") != "github-hosted" {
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
		batches = append(batches, publicCandidates(result.nodes))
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
	type target struct {
		name, host string
		port       uint16
		timeout    time.Duration
	}
	targets := []target{{"primary", stunHost, stunPort, stunTimeout}, {"alternate", "stun.l.google.com", 19302, 1200 * time.Millisecond}}
	for _, dst := range targets {
		call, done := context.WithTimeout(ctx, 5*time.Second)
		addresses, err := path.pinAddresses(call, dst.host)
		if err == nil && len(addresses) > 0 {
			ip := addresses[0].Unmap().String()
			raw, err := path.dial(call, "udp4", net.JoinHostPort(ip, strconv.Itoa(int(dst.port))))
			if err == nil {
				result := exchangeSTUN(call, raw, nil, dst.port, time.Second, &stunTrace{})
				raw.Close()
				t.Logf("metric direct_%s_received %d", dst.name, result.Received)
			}
			if dst.name == "primary" {
				targets = append(targets, target{"literal", ip, dst.port, 1500 * time.Millisecond})
			}
		}
		done()
	}
	type stats struct{ associated, opened, sent, packets, invalid, timeouts, errors, received, passed int }
	reports := make(map[string]*stats)
	run := func(prefix string) *udpMeasurement {
		var primary *udpMeasurement
		for _, dst := range targets {
			call, done := context.WithTimeout(ctx, 5*time.Second)
			m, tr := probeSTUN(call, engine, dst.host, dst.port, dst.timeout)
			if dst.name == "primary" {
				primary = m
			}
			done()
			key := prefix + "_" + dst.name
			if reports[key] == nil {
				reports[key] = &stats{}
			}
			d := reports[key]
			d.associated += tr.associated
			d.opened += tr.opened
			d.sent += tr.sent
			d.packets += tr.packets
			d.invalid += tr.invalid
			d.timeouts += tr.timeouts
			d.errors += tr.readErrors
			d.received += m.Received
			if m.Received >= 2 {
				d.passed++
			}
		}
		return primary
	}
	if engine.Client.SelectProxy(ctx, groupName, "DIRECT") == nil {
		if now, err := engine.Client.SelectedProxy(ctx, groupName); err == nil && now == "DIRECT" {
			run("control")
		}
	}
	nodes := map[string]core.Outbound{}
	for _, o := range out {
		nodes[o.Name] = o
	}
	protocols, servers := map[string]int{}, map[string]bool{}
	passed := map[string]int{}
	firstPass, encoded := 0, 0
	udpTested, udpPassed, replies, bestUDP := 0, 0, 0, int64(0)
	for _, id := range udpShortlist(usable, nodes, nil, len(usable)) {
		if udpTested >= 6 {
			break
		}
		check, stop := context.WithTimeout(ctx, 4*time.Second)
		if engine.Client.SelectUDP(check, groupName, id) {
			udpTested++
			server, _ := nodes[id].Fields["server"].(string)
			protocol, _ := nodes[id].Fields["type"].(string)
			servers[server] = true
			protocols[protocol]++
			if _, ok := nodes[id].Fields["packet-encoding"]; ok {
				encoded++
			}
			udp := run("node")
			replies += udp.Received
			if udp.Received >= 2 {
				if udpPassed == 0 || udp.Latency < bestUDP {
					bestUDP = udp.Latency
				}
				udpPassed++
				passed[protocol]++
				if udpTested <= 3 {
					firstPass++
				}
			}
		}
		stop()
	}
	for key, s := range reports {
		for metric, v := range map[string]int{"associated": s.associated, "opened": s.opened, "sent": s.sent, "packets": s.packets, "invalid": s.invalid, "timeouts": s.timeouts, "read_errors": s.errors, "received": s.received, "passed": s.passed} {
			t.Logf("metric %s_%s %d", key, metric, v)
		}
	}
	t.Logf("metric udp_unique_servers %d", len(servers))
	t.Logf("metric udp_explicit_encoding %d", encoded)
	t.Logf("metric udp_first_three_qualified %d", firstPass)
	for _, kind := range []string{"vmess", "vless", "trojan", "ss", "hysteria2"} {
		t.Logf("metric udp_%s %d", kind, protocols[kind])
		t.Logf("metric udp_%s_qualified %d", kind, passed[kind])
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
