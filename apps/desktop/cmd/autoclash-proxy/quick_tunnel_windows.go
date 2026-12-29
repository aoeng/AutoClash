package main

import (
	"context"
	"slices"
	"time"

	"autoclash/apps/desktop/internal/core"
	"autoclash/apps/desktop/internal/routing"
	"autoclash/apps/desktop/internal/selection"
	"autoclash/apps/desktop/internal/session"
	"autoclash/apps/desktop/internal/subscription"
)

func (check *recoveryHTTPS) usable(now time.Time) bool {
	return check != nil && freshSample(check.At, now) && check.Latency >= 0 && check.SuccessRate > 0 && check.SuccessRate <= 1
}

// A saved choice is only a ranking hint. Never carry a session's manual
// override, a failing outlet, or a DIRECT fallback across launches.
func lastAutomaticSelections(groups []groupState, health map[string]healthSample, now time.Time) map[routing.Group]string {
	selected := make(map[routing.Group]string)
	for _, group := range groups {
		if group.Manual || group.Node == nil {
			continue
		}
		id := group.Node.ID
		sample := health[id]
		if sample.tries == 0 && sample.check.usable(now) {
			selected[group.Group] = id
		}
	}
	return selected
}

// The normal group planner has already applied blocking, HTTPS, UDP and
// download requirements. Changed region/favorite preferences take priority.
func preferLastSelection(plan groupPlan, request command) {
	for i := range plan.states {
		state := &plan.states[i]
		if state.Node == nil {
			continue
		}
		last := request.Recovery.LastSelected[state.Group]
		best := request.Policy.rank(state.Group, request.GameRegion, *state.Node)
		for j, candidate := range state.Nodes {
			if candidate.ID == last && request.Policy.rank(state.Group, request.GameRegion, candidate) == best {
				state.Node = &state.Nodes[j]
				break
			}
		}
	}
}

// At most three primaries and two backups per group. Resolve concurrently
// and stop waiting for slow backups as soon as all primaries are ready.
func pinQuickCandidates(ctx context.Context, plan groupPlan, rows map[string]recoveryCandidate,
	pin func(context.Context, subscription.RuntimeNode) bool) []core.Outbound {
	// Each selected group must have a verified, pinned option. A single
	// backup cannot cover an unrelated game or download group.
	type choices struct {
		primary string
		hot     []string
	}
	var groups []choices
	ids := make(map[string]bool)
	for _, state := range plan.states {
		if state.Node == nil {
			continue
		}
		p := poolFor(state)
		hot := p.hot[:min(2, len(p.hot))]
		groups = append(groups, choices{p.primary, hot})
		ids[p.primary] = true
		for _, id := range hot {
			ids[id] = true
		}
	}
	budget, cancel := context.WithTimeout(ctx, 750*time.Millisecond)
	defer cancel()
	ready := make(chan core.Outbound, len(ids))
	for id := range ids {
		node := rows[id].node
		go func() {
			if pin(budget, node) {
				ready <- core.Outbound{Name: id, Fields: node.Fields}
			} else {
				ready <- core.Outbound{}
			}
		}()
	}
	var pinned []core.Outbound
	var grace <-chan time.Time
	var timer *time.Timer
	defer func() {
		if timer != nil {
			timer.Stop()
		}
	}()
	available := make(map[string]bool, len(ids))
	for range ids {
		select {
		case item := <-ready:
			if item.Name == "" {
				continue
			}
			pinned = append(pinned, item)
			if timer != nil {
				continue
			}
			available[item.Name] = true
			covered, allPrimary := true, true
			for _, group := range groups {
				if available[group.primary] {
					continue
				}
				allPrimary = false
				if !slices.ContainsFunc(group.hot, func(id string) bool { return available[id] }) {
					covered = false
					break
				}
			}
			if covered {
				// Give a preferred route a short head start if only backups resolved.
				duration := 150 * time.Millisecond
				if allPrimary {
					duration = 75 * time.Millisecond
				}
				timer = time.NewTimer(duration)
				grace = timer.C
			}
		case <-budget.Done():
			return pinned
		case <-grace:
			return pinned
		}
	}
	return pinned
}

func quickRecoveryPlan(ctx context.Context, request command, rules []routing.Rule, network string, now time.Time) groupPlan {
	groups, candidates, _ := validateRecovery(ctx, request.Recovery, request.Sources, network, now, true)
	if len(candidates) == 0 || ctx.Err() != nil {
		return planGroups(nil, nil, nil, rules, request.round, request.GameRegion, now, request.proxyOnly)
	}
	// Rank only verified rows. The full, unmodified inventory is handed to
	// newAdaptive for ongoing checks, including nodes outside the hot set.
	cache := *request.Recovery
	cache.Nodes = make([]recoveryNode, 0, len(candidates))
	rows := make(map[string]recoveryCandidate, len(candidates))
	eligible := make([]core.Outbound, 0, len(candidates))
	for _, row := range candidates {
		id := row.node.Node.Fingerprint
		rows[id] = row
		cache.Nodes = append(cache.Nodes, row.cached)
		eligible = append(eligible, core.Outbound{Name: id})
	}
	rank := func(outbounds []core.Outbound, at time.Time) groupPlan {
		plan := planGroups(&cache, groups, outbounds, rules, request.round, request.GameRegion, at, request.proxyOnly, request.Policy)
		preferLastSelection(plan, request)
		return plan
	}
	pinned := pinQuickCandidates(ctx, rank(eligible, now), rows, pinServer)
	// Recheck eligibility at application time. Never launch name-only
	// placeholders, expired measurements, or hosts which failed to pin.
	cache.Nodes = cache.Nodes[:0]
	for _, item := range pinned {
		cache.Nodes = append(cache.Nodes, rows[item.Name].cached)
	}
	return rank(pinned, time.Now())
}

func cachedCandidates(snapshot *recoverySnapshot, nodes []session.SourceNodes, network, round string, now time.Time) []selection.Candidate {
	if snapshot == nil {
		return nil
	}
	// Compute the IDs from the canonical fields so display aliases cannot
	// associate a sample with the wrong outbound.
	samples := make(map[string]*recoveryHTTPS, len(snapshot.Nodes))
	for _, node := range snapshot.Nodes {
		if !node.HTTPS.usable(now) {
			continue
		}
		if id, ok := recoveryFingerprint(node); ok {
			samples[id] = node.HTTPS
		}
	}
	var candidates []selection.Candidate
	for _, item := range session.Aggregate(nodes) {
		node := item.Node
		check := samples[node.Fingerprint]
		if check == nil {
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

func prepareQuickSession(ctx context.Context, request command, rules []routing.Rule, binary, directory string, tun bool, stableNetwork string) prepared {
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
	if network == "" || stableNetwork != "" && stableNetwork != network {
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
	request.round = newRequestID()
	plan := quickRecoveryPlan(ctx, request, rules, network, now)
	outbounds := plan.outbounds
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
		// Do not take over the routes if the uplink changed while the private
		// controller started. No TUN has been enabled on this process yet.
		if ctx.Err() != nil || networkID() != network {
			engine.Close()
			return retry("network")
		}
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
