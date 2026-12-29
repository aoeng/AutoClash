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
	client *core.ControlClient
}

func (p *engineProbe) Probe(ctx context.Context, node subscription.Node) probe.Outcome {
	if node.Fingerprint == "" {
		return probe.Outcome{Err: "config"}
	}
	return portable.VerifyHTTPS(ctx, func(call context.Context, target string, timeout time.Duration) (int, bool) {
		ms, ok, err := p.client.Delay(call, "", node.Fingerprint, target, timeout)
		return ms, ok && err == nil
	})
}

func prepare(ctx context.Context, sources []portable.Source, rules []routing.Rule, noCDN bool, show func(portable.View)) *connection {
	network := networkID()
	if network == "" {
		return nil
	}
	// Keep slow feeds and the long DNS tail off the launch path. The host
	// owns this private stream until it accepts or cancels the full refresh.
	batches := make(chan portable.RefreshResult, 2)
	go func() {
		batches <- portable.RefreshStaged(ctx, sources, subscription.FetchOptions{NoCDN: noCDN}, nil, show, func(first portable.RefreshResult) { batches <- first })
	}()
	batch := <-batches
	if batch.Early {
		select {
		case full := <-batches:
			batch = full
		default:
		}
	}
	groups, outbounds, incomplete := batch.Groups, batch.Outbounds, batch.Incomplete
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
	c := &connection{engine: engine, network: network, groups: groups, current: state{State: "direct"}, sources: sources, feeds: batch.Feeds, view: batch.View}
	if batch.Early {
		c.initial = batches
	}
	c.current.Show(batch.View)
	if incomplete {
		c.current.Message = "部分来源或节点未能载入"
	}
	activate, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	if engine.Activate(activate, rules, c.choice()) != nil || ctx.Err() != nil || network != networkID() {
		return nil
	}
	c.current.Tunnel = true
	transfer = true
	return c
}

// A scan owns both its result channel and its private history. The service
// loop is the sole writer of the selector and discards canceled channels.
type scanEvent struct {
	replaces string
	accepted chan string
	stale    <-chan struct{}
	report   portable.ScanReport
	first    *selection.Candidate
	result   session.Outcome
	samples  *probe.History
	err      error
}

type linuxScan struct {
	updates chan scanEvent
	cancel  context.CancelFunc
	done    chan struct{}
}

func startScan(parent context.Context, network string, groups []session.SourceNodes, history *probe.History, tester probe.Prober, plan portable.ScanPlan) *linuxScan {
	ctx, cancel := context.WithTimeout(parent, 10*time.Minute)
	// At most one early exit, one outstanding switch and one final result.
	// Cancellation must not leave a worker waiting for the service loop.
	job := &linuxScan{updates: make(chan scanEvent, 3), cancel: cancel, done: make(chan struct{})}
	samples := probe.NewHistory(20)
	samples.Restore(history.Snapshot())
	round := rand.Text()
	go func() {
		defer close(job.done)
		defer cancel()
		primary := plan.Priority
		if plan.Guard != nil {
			guard := *plan.Guard
			guard.Active = func() string { return primary }
			guard.Switch = func(call context.Context, old string, n selection.Candidate) {
				ack := make(chan string, 1)
				select {
				case job.updates <- scanEvent{first: &n, replaces: old, accepted: ack, stale: call.Done()}:
				case <-call.Done():
					return
				}
				select {
				case primary = <-ack:
				case <-call.Done():
				}
			}
			plan.Guard = &guard
		}
		first := &portable.FirstVerified{Prober: tester, Network: network, Round: round, Ready: func(n selection.Candidate) {
			if primary == "" {
				primary = n.ID
			}
			job.updates <- scanEvent{first: &n}
		}}
		outcome, report, err := portable.Scan(ctx, groups, session.Params{NetworkID: network, RoundID: round, Concurrency: 16}, samples, first, plan)
		job.updates <- scanEvent{report: report, result: outcome, samples: samples, err: err}
	}()
	return job
}

func (s *linuxScan) stop() {
	s.cancel()
	<-s.done
}

// Bind monitoring to the installed membership before probing. Due waits
// while the scan is active and resumes on cancellation or timeout.
func (c *connection) beginScan(now time.Time) {
	c.monitor = portable.NewMonitor(c.network, c.groups, c.current, now)
	c.current.Show(c.view)
	c.current.Measuring = true
}

func (c *connection) applyScan(ctx context.Context, update scanEvent) bool {
	if ctx.Err() != nil || c.network != networkID() {
		return false
	}
	next := c.current
	best := c.best
	if n := update.first; n != nil {
		if update.replaces != "" {
			select {
			case <-update.stale:
				return true
			default:
			}
			if c.choice() != update.replaces || n.NetworkID != c.network || !n.ProbeSucceeded {
				return true
			}
			next.Manual = false
		} else if c.current.Node != nil {
			return true
		}
		next.Node = n
		next.Nodes = []selection.Candidate{*n}
		next.State = "running"
		best = *n
	} else if update.err != nil {
		c.current = c.monitor.Checkpoint(c.current)
		c.current.Message = "测速未完成，保留当前出口"
		return true
	} else {
		next = portable.Selection(c.current, update.result)
		next.FinishView(c.current)
		next.ApplyReport(update.report)
		next.Message = c.current.Message
		best = update.result.Selected
	}
	choice := "DIRECT"
	if next.Node != nil {
		choice = next.Node.ID
	}
	if choice != c.choice() {
		change, cancel := context.WithTimeout(ctx, 3*time.Second)
		defer cancel()
		if c.engine.Select(change, choice) != nil || c.network != networkID() {
			return false
		}
	}
	c.current, c.best = next, best
	return true
}
