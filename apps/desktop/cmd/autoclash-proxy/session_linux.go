package main

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"autoclash/apps/desktop/internal/core"
	"autoclash/apps/desktop/internal/portable"
	"autoclash/apps/desktop/internal/probe"
	"autoclash/apps/desktop/internal/routing"
	"autoclash/apps/desktop/internal/selection"
	"autoclash/apps/desktop/internal/session"
	"autoclash/apps/desktop/internal/subscription"
)

func networkID() string {
	interfaces, err := net.Interfaces()
	if err != nil {
		return ""
	}
	var addresses []string
	for _, link := range interfaces {
		if link.Name == core.LinuxTunnelDevice || link.Flags&net.FlagUp == 0 || link.Flags&net.FlagLoopback != 0 {
			continue
		}
		local, _ := link.Addrs()
		for _, address := range local {
			if prefix, ok := address.(*net.IPNet); ok && prefix.IP.IsGlobalUnicast() {
				addresses = append(addresses, fmt.Sprintf("%d:%s", link.Index, address))
			}
		}
	}
	if len(addresses) == 0 {
		return ""
	}
	slices.Sort(addresses)
	digest := sha256.Sum256([]byte(strings.Join(addresses, "\n")))
	return hex.EncodeToString(digest[:])
}

type engineProbe struct {
	client    *core.ControlClient
	completed atomic.Int64
}

func (p *engineProbe) Probe(ctx context.Context, node subscription.Node) probe.Outcome {
	defer p.completed.Add(1)
	delay, ok, err := p.client.Delay(ctx, "", node.Fingerprint, "https://www.gstatic.com/generate_204", 4500*time.Millisecond)
	if err != nil || !ok {
		return probe.Outcome{Err: "https"}
	}
	return probe.Outcome{Succeeded: true, LatencyMillis: delay}
}

func prepare(ctx context.Context, sources []portable.Source, rules []routing.Rule, history *probe.History, progress chan<- string) *connection {
	network := networkID()
	if network == "" {
		return nil
	}
	round := rand.Text()
	groups, outbounds, incomplete := portable.LoadSources(ctx, sources, subscription.FetchOptions{})
	if ctx.Err() != nil || network != networkID() {
		return nil
	}
	config := core.Config{SelectorName: groupName, Outbounds: outbounds, Rules: rules}
	engine, err := core.LaunchLinux(ctx, config)
	if err != nil && len(outbounds) > 0 && ctx.Err() == nil {
		// A provider may include an engine-incompatible node. Keep direct mode available.
		groups, outbounds, config.Outbounds = nil, nil, nil
		incomplete = true
		engine, err = core.LaunchLinux(ctx, config)
	}
	if err != nil {
		return nil
	}
	transfer := false
	defer func() {
		if !transfer {
			engine.Close()
		}
	}()
	connection := &connection{engine: engine, network: network, current: state{State: "direct"}}
	samples := probe.NewHistory(20)
	samples.Restore(history.Snapshot())
	if len(outbounds) > 0 {
		tester := &engineProbe{client: engine.Client}
		measuring, stop := context.WithCancel(ctx)
		go func() {
			tick := time.NewTicker(500 * time.Millisecond)
			defer tick.Stop()
			for {
				select {
				case <-measuring.Done():
					return
				case <-tick.C:
					select {
					case progress <- fmt.Sprintf("HTTPS 测速 %d / %d", tester.completed.Load(), len(outbounds)):
					default:
					}
				}
			}
		}()
		result, err := session.Run(measuring, groups, session.Params{NetworkID: network, RoundID: round, Concurrency: 16}, samples, tester)
		stop()
		if err != nil || network != networkID() {
			return nil
		}
		if result.Found {
			connection.best = result.Selected
			connection.current.Node = &connection.best
			connection.current.State = "running"
			for _, candidate := range result.Candidates {
				if candidate.ProbeSucceeded {
					connection.current.Nodes = append(connection.current.Nodes, candidate)
				}
			}
			slices.SortStableFunc(connection.current.Nodes, func(a, b selection.Candidate) int {
				if a.RecentSuccessRate != b.RecentSuccessRate {
					if a.RecentSuccessRate > b.RecentSuccessRate {
						return -1
					}
					return 1
				}
				return a.LatencyMillis - b.LatencyMillis
			})
		}
	}
	if incomplete {
		connection.current.Message = "部分来源或节点未能载入"
	}
	activate, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	if engine.Activate(activate, rules, connection.choice()) != nil || ctx.Err() != nil || network != networkID() {
		return nil
	}
	connection.current.Tunnel = true
	connection.samples = samples
	transfer = true
	return connection
}
