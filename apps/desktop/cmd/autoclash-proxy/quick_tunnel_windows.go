package main

import (
	"context"
	"time"

	"autoclash/apps/desktop/internal/core"
	"autoclash/apps/desktop/internal/routing"
	"autoclash/apps/desktop/internal/selection"
	"autoclash/apps/desktop/internal/session"
)

func cachedCandidates(snapshot *recoverySnapshot, nodes []session.SourceNodes, network, round string, now time.Time) []selection.Candidate {
	if snapshot == nil {
		return nil
	}
	// Compute the IDs from the canonical fields so display aliases cannot
	// associate a sample with the wrong outbound.
	samples := make(map[string]*recoveryHTTPS, len(snapshot.Nodes))
	for _, node := range snapshot.Nodes {
		if id, ok := recoveryFingerprint(node); ok {
			samples[id] = node.HTTPS
		}
	}
	var candidates []selection.Candidate
	for _, item := range session.Aggregate(nodes) {
		node := item.Node
		check := samples[node.Fingerprint]
		if check == nil || !freshSample(check.At, now) || check.Latency < 0 || check.SuccessRate <= 0 || check.SuccessRate > 1 {
			continue
		}
		candidates = append(candidates, selection.Candidate{
			ID: node.Fingerprint, Name: node.Name, Country: node.Country, City: node.City,
			NetworkID: network, RoundID: round, ProbeSucceeded: true,
			LatencyMillis: check.Latency, RecentSuccessRate: check.SuccessRate,
		})
	}
	return candidates
}

func prepareQuickSession(ctx context.Context, request command, rules []routing.Rule, binary, directory string, tun bool) prepared {
	fail := func(message string) prepared {
		return prepared{result: state{State: "failed", Message: message}}
	}
	// Capture identity and physical DNS from the same route enumeration.
	uplink := primaryUplink()
	network, now := uplink.identity(), time.Now()
	path := physicalFor(uplink)
	retry := func(reason string) prepared {
		return prepared{result: state{State: "failed", Message: "等待重新连接", Retry: reason}}
	}
	if network == "" {
		return retry("network")
	}
	if path != nil {
		ctx = context.WithValue(ctx, physicalKey{}, path)
	}
	if !tun {
		// System proxy sessions run under the current user, without a service
		// bridge. Never accept recovery data supplied by the UI.
		_, request.Recovery = userRecoveryBridge().begin(request.Sources, network)
		request.proxyOnly = true
		rules = ordinaryRules(rules)
	}
	recoveryCtx, cancel := context.WithTimeout(ctx, 4*time.Second)
	nodes, outbounds, _ := recoverNodes(recoveryCtx, request.Recovery, request.Sources, network, now)
	cancel()
	request.round = newRequestID()
	plan := planGroups(request.Recovery, nodes, outbounds, rules, request.round, request.GameRegion, time.Now(), request.proxyOnly, request.Policy)
	if ctx.Err() != nil || networkID() != network {
		return retry("network")
	}
	config := core.Config{
		SelectorName: groupName, Rules: rules, Outbounds: plan.outbounds, GroupMembers: plan.members,
		Grouped: true,
	}
	if tun {
		config.TunnelDevice = core.WindowsTunnelDevice
	}
	engine, err := core.Launch(ctx, binary, directory, config)
	if err != nil && len(plan.outbounds) > 0 && ctx.Err() == nil {
		plan = planGroups(nil, nil, nil, rules, request.round, request.GameRegion, now, request.proxyOnly)
		outbounds = nil
		config.Outbounds, config.GroupMembers = nil, plan.members
		engine, err = core.Launch(ctx, binary, directory, config)
	}
	if err != nil {
		if request.Recovering && ctx.Err() == nil {
			return retry("engine")
		}
		return fail("Mihomo 启动失败")
	}
	closeEngine := func() error {
		if tun {
			return engine.CloseTunnel()
		}
		engine.Close()
		return nil
	}
	if tun {
		err = engine.StartTunnel(ctx)
	}
	if err != nil {
		if closeEngine() != nil {
			return prepared{cleanupFailed: true}
		}
		if networkID() != network {
			return retry("network")
		}
		if request.Recovering && ctx.Err() == nil {
			return retry("engine")
		}
		return fail(err.Error())
	}
	if ctx.Err() != nil || networkID() != network {
		if closeEngine() != nil {
			return prepared{cleanupFailed: true}
		}
		return retry("network")
	}
	result := state{Proxy: engine.Proxy, Grouped: true}
	assignCtx, stop := context.WithTimeout(ctx, 4*time.Second)
	err = assignGroups(assignCtx, engine.Client, plan.states)
	stop()
	if err != nil {
		fallback := planGroups(nil, nil, nil, rules, request.round, request.GameRegion, now, request.proxyOnly)
		reset, stopReset := context.WithTimeout(ctx, 4*time.Second)
		err = engine.ApplyGrouped(reset, rules, fallback.outbounds, fallback.members)
		if err == nil {
			err = assignGroups(reset, engine.Client, fallback.states)
		}
		stopReset()
		if err != nil {
			if closeEngine() != nil {
				return prepared{cleanupFailed: true}
			}
			return fail("无法确认缓存节点出口，请重新启用")
		}
		plan, outbounds = fallback, nil
		result.Message = "缓存节点未能应用，已开启直连"
	}
	if networkID() != network {
		if closeEngine() != nil {
			return prepared{cleanupFailed: true}
		}
		return retry("network")
	}
	updateGroupState(&result, plan.states)
	adaptive := newAdaptive(request, rules, path, network, outbounds, plan, now)
	return prepared{process: engine, result: result, adaptive: adaptive}
}
