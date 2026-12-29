package main

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"sort"
	"strings"
	"time"

	"autoclash/apps/desktop/internal/core"
	"autoclash/apps/desktop/internal/routing"
	"autoclash/apps/desktop/internal/selection"
	"autoclash/apps/desktop/internal/session"
)

var routeGroups = [...]routing.Group{routing.GroupProxy, routing.GroupGame, routing.GroupDownload}

type groupState struct {
	Group  routing.Group         `json:"group"`
	Node   *selection.Candidate  `json:"node,omitempty"`
	Nodes  []selection.Candidate `json:"nodes,omitempty"`
	Manual bool                  `json:"manual,omitempty"`
	owners map[string][]string   // Shared, read-only source IDs for eligible standbys.
}

type groupPlan struct {
	states    []groupState
	members   map[routing.Group][]string
	outbounds []core.Outbound
	scores    map[string]float64
}

func planGroups(snapshot *recoverySnapshot, nodes []session.SourceNodes, outbounds []core.Outbound, rules []routing.Rule, round, gameRegion string, now time.Time, proxyOnly bool, policies ...nodePolicy) groupPlan {
	return planGroupsWithHealth(nil, snapshot, nodes, outbounds, rules, round, gameRegion, now, proxyOnly, policies...)
}

// A live session has the full recent history, even when the persisted
// checkpoint has room for only a couple of observations per node.
func planGroupsWithHealth(health map[string]healthSample, snapshot *recoverySnapshot, nodes []session.SourceNodes, outbounds []core.Outbound, rules []routing.Rule, round, gameRegion string, now time.Time, proxyOnly bool, policies ...nodePolicy) groupPlan {
	var policy nodePolicy
	if len(policies) > 0 {
		policy = policies[0]
	}
	plan := groupPlan{members: make(map[routing.Group][]string)}
	var candidates []selection.Candidate
	usable := make(map[string]bool)
	for _, item := range outbounds {
		usable[item.Name] = true
	}
	samples := make(map[string]*recoveryHTTPS)
	owners := make(map[string][]string)
	if snapshot != nil {
		candidates = cachedCandidates(snapshot, nodes, snapshot.Network, round, now)
		scores := make(map[string]float64, len(candidates))
		var hasHistory bool
		for _, node := range snapshot.Nodes {
			if node.HTTPS == nil || !freshSample(node.HTTPS.At, now) {
				continue
			}
			id, ok := recoveryFingerprint(node)
			if !ok || !usable[id] || policy.Blocked[id] {
				continue
			}
			samples[id], owners[id] = node.HTTPS, node.SourceIDs
			var history []measurementSample
			if sample, ok := health[id]; ok {
				history = sample.history
			} else if node.Schedule != nil {
				history = node.Schedule.History
			}
			score, known := stabilityScore(node.HTTPS, history, now)
			scores[id] = score
			hasHistory = hasHistory || known
		}
		// Compare every pair on the same scale, including new arrivals.
		if hasHistory {
			plan.scores = scores
		}
	}
	gameUDP := needsGameUDP(rules)
	used := make(map[string]bool)
	for _, group := range routeGroups {
		if proxyOnly && group != routing.GroupProxy {
			continue
		}
		state := groupState{Group: group, owners: owners}
		for _, candidate := range candidates {
			if !usable[candidate.ID] || policy.Blocked[candidate.ID] {
				continue
			}
			check := samples[candidate.ID]
			switch group {
			case routing.GroupGame:
				if gameUDP {
					if check.UDP == nil || check.UDP.Received < 2 || check.UDP.Received > stunProbeSamples || !freshSample(check.UDPAt, now) {
						continue
					}
					candidate.LatencyMillis = int(check.UDP.Latency)
				}
			case routing.GroupDownload:
				if check.DownloadBPS <= 0 || !freshSample(check.DownloadAt, now) {
					continue
				}
			}
			state.Nodes = append(state.Nodes, candidate)
			used[candidate.ID] = true
		}
		sort.Slice(state.Nodes, func(i, j int) bool {
			a, b := state.Nodes[i], state.Nodes[j]
			left, right := samples[a.ID], samples[b.ID]
			if x, y := policy.rank(group, gameRegion, a), policy.rank(group, gameRegion, b); x != y {
				return x > y
			}
			if group == routing.GroupGame && gameUDP {
				if left.UDP.Received != right.UDP.Received {
					return left.UDP.Received > right.UDP.Received
				}
				if left.UDP.Latency+left.UDP.Jitter != right.UDP.Latency+right.UDP.Jitter {
					return left.UDP.Latency+left.UDP.Jitter < right.UDP.Latency+right.UDP.Jitter
				}
			}
			if group == routing.GroupDownload && left.DownloadBPS != right.DownloadBPS {
				return left.DownloadBPS > right.DownloadBPS
			}
			if x, y := plan.scores[a.ID], plan.scores[b.ID]; x != y {
				return x > y
			}
			if a.RecentSuccessRate != b.RecentSuccessRate {
				return a.RecentSuccessRate > b.RecentSuccessRate
			}
			if a.LatencyMillis != b.LatencyMillis {
				return a.LatencyMillis < b.LatencyMillis
			}
			if aName, bName := strings.ToLower(a.Name), strings.ToLower(b.Name); aName != bName {
				return aName < bName
			}
			return a.ID < b.ID
		})
		for _, node := range state.Nodes {
			plan.members[group] = append(plan.members[group], node.ID)
		}
		sort.Strings(plan.members[group])
		if len(state.Nodes) > 0 {
			state.Node = &state.Nodes[0]
		}
		plan.states = append(plan.states, state)
	}
	for _, outbound := range outbounds {
		if used[outbound.Name] {
			plan.outbounds = append(plan.outbounds, outbound)
		}
	}
	sort.Slice(plan.outbounds, func(i, j int) bool { return plan.outbounds[i].Name < plan.outbounds[j].Name })
	return plan
}

func freshSample(at, now time.Time) bool {
	return !at.IsZero() && !at.After(now) && now.Sub(at) <= recoveryMaxAge
}

func needsGameUDP(rules []routing.Rule) bool {
	return slices.ContainsFunc(rules, func(rule routing.Rule) bool {
		return rule.Group == routing.GroupGame && rule.Network != "tcp"
	})
}

func nodeChoice(group groupState) string {
	if group.Node != nil {
		return group.Node.ID
	}
	return "DIRECT"
}

func updateGroupState(current *state, groups []groupState) {
	current.Groups, current.State = groups, "direct"
	current.Node, current.Nodes, current.Manual = groups[0].Node, groups[0].Nodes, groups[0].Manual
	for _, group := range groups {
		if group.Node != nil {
			current.State = "running"
		}
	}
}

func assignGroups(ctx context.Context, client *core.ControlClient, groups []groupState) error {
	for _, group := range groups {
		name, choice := core.SelectorName(group.Group, groupName), nodeChoice(group)
		// New groups default to DIRECT. Confirm it first and avoid a needless
		// selection change. Reloaded groups can still carry an older choice.
		if choice == "DIRECT" {
			if selected, err := client.SelectedProxy(ctx, name); err == nil && selected == choice {
				continue
			}
		}
		if err := client.SelectProxy(ctx, name, choice); err != nil {
			return err
		}
		if selected, err := client.SelectedProxy(ctx, name); err != nil || selected != choice {
			return errors.New("Mihomo selector did not confirm the requested outlet")
		}
	}
	return nil
}

func (a *adaptiveSession) needsReload(rules []routing.Rule, plan groupPlan) bool {
	return !reflect.DeepEqual(a.plan.outbounds, plan.outbounds) || !reflect.DeepEqual(a.plan.members, plan.members) || !slices.Equal(a.rules, rules)
}

func (a *adaptiveSession) apply(ctx context.Context, engine *core.Process, previous []groupState, rules []routing.Rule, plan groupPlan) (bool, bool) {
	reload := a.needsReload(rules, plan)
	applyCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	var changed []groupState
	for i, group := range plan.states {
		if reload || nodeChoice(group) != nodeChoice(previous[i]) {
			changed = append(changed, group)
		}
	}
	var err error
	if reload {
		err = engine.ApplyGrouped(applyCtx, rules, plan.outbounds, plan.members)
	}
	if err == nil {
		err = assignGroups(applyCtx, engine.Client, changed)
	}
	if err == nil {
		a.rules, a.plan = rules, plan
		return true, true
	}
	restore, stop := context.WithTimeout(ctx, 3*time.Second)
	defer stop()
	if reload && engine.ApplyGrouped(restore, a.rules, a.plan.outbounds, a.plan.members) != nil {
		return false, false
	}
	return false, assignGroups(restore, engine.Client, previous) == nil
}

func (a *adaptiveSession) selectGroup(ctx context.Context, engine *core.Process, current *state, request command) bool {
	if a.deferred || a.expired(current.Groups, time.Now()) {
		current.Message = "候选节点正在更新，请稍后切换"
		return true
	}
	group := request.Group
	if group == "" {
		group = routing.GroupProxy
	}
	groups := slices.Clone(current.Groups)
	for i, slot := range groups {
		if group != slot.Group {
			continue
		}
		groups[i].Node, groups[i].Manual = nil, false
		for _, node := range slot.Nodes {
			if request.Action == "auto" || node.ID == request.NodeID {
				groups[i].Node, groups[i].Manual = &node, request.Action == "select"
				break
			}
		}
		if groups[i].Node == nil && request.Action == "select" {
			current.Message = "所选节点已不可用"
			return true
		}
		plan := a.plan
		plan.states = groups
		ok, restored := a.apply(ctx, engine, current.Groups, a.rules, plan)
		if ok {
			updateGroupState(current, groups)
			a.holds[group] = groupHold{since: time.Now()}
			current.Message = ""
		} else {
			current.Message = "切换失败，请重试"
		}
		return restored
	}
	return true
}

func (a *adaptiveSession) choose(plan groupPlan, current []groupState, game bool, observed map[string]capabilities, now time.Time) (groupPlan, bool) {
	var invalid bool
	for i, previous := range current {
		next := &plan.states[i]
		if previous.Node == nil {
			continue
		}
		position := slices.IndexFunc(next.Nodes, func(candidate selection.Candidate) bool { return candidate.ID == previous.Node.ID })
		if position < 0 {
			invalid = true
			if move := a.confirmedReplacement; move.group == next.Group && move.primary == previous.Node.ID {
				for j := range next.Nodes {
					if next.Nodes[j].ID == move.replacement {
						next.Node = &next.Nodes[j]
						break
					}
				}
			}
			continue
		}
		incumbent := &next.Nodes[position]
		hold := a.holds[next.Group]
		if previous.Manual || next.Group == routing.GroupGame && game || !a.better(next.Group, next.Node, incumbent, plan.scores) {
			hold.challenger, hold.observations = "", 0
		} else if a.freshObservation(next.Group, next.Node.ID, observed) {
			if hold.challenger != next.Node.ID {
				hold.challenger, hold.observations = next.Node.ID, 0
			}
			hold.observations++
			if hold.observations == 1 {
				// Verify improvement at the end of the hold instead of waiting
				// for a full healthy probe interval. Never shorten failure backoff.
				recheck := hold.since.Add(minimumHold)
				if earliest := now.Add(30 * time.Second); recheck.Before(earliest) {
					recheck = earliest
				}
				for _, id := range []string{incumbent.ID, next.Node.ID} {
					sample := a.health[id]
					if sample.tries == 0 && sample.next.After(recheck) {
						sample.next = recheck
						a.health[id] = sample
					}
				}
			}
		} else if hold.challenger != next.Node.ID {
			hold.challenger, hold.observations = "", 0
		}
		a.holds[next.Group] = hold
		if previous.Manual || hold.observations < 2 || now.Sub(hold.since) < minimumHold {
			next.Node, next.Manual = incumbent, previous.Manual
		}
	}
	return plan, invalid
}

func (a *adaptiveSession) freshObservation(group routing.Group, id string, observed map[string]capabilities) bool {
	measured, ok := observed[id]
	if group == routing.GroupDownload {
		return measured.Download != nil
	}
	if group == routing.GroupGame && needsGameUDP(a.rules) {
		return measured.UDP != nil
	}
	return ok
}

func (a *adaptiveSession) better(group routing.Group, candidate, incumbent *selection.Candidate, scores map[string]float64) bool {
	if candidate == nil || candidate.ID == incumbent.ID {
		return false
	}
	left, right := a.health[candidate.ID].check, a.health[incumbent.ID].check
	if x, y := a.request.Policy.rank(group, a.request.GameRegion, *candidate), a.request.Policy.rank(group, a.request.GameRegion, *incumbent); x != y {
		return x > y
	}
	if group == routing.GroupDownload {
		return left.DownloadBPS > right.DownloadBPS+right.DownloadBPS/4
	}
	if group == routing.GroupGame && needsGameUDP(a.rules) && left.UDP != nil && right.UDP != nil {
		if left.UDP.Received != right.UDP.Received {
			return left.UDP.Received > right.UDP.Received
		}
		return left.UDP.Latency+left.UDP.Jitter+15 < right.UDP.Latency+right.UDP.Jitter
	}
	if scores != nil {
		return scores[candidate.ID] >= scores[incumbent.ID]+stabilityMargin
	}
	return candidate.RecentSuccessRate >= incumbent.RecentSuccessRate+0.15 ||
		candidate.RecentSuccessRate >= incumbent.RecentSuccessRate && candidate.LatencyMillis+25 < incumbent.LatencyMillis
}
