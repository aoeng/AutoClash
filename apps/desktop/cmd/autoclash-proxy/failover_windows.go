package main

import (
	"slices"

	"autoclash/apps/desktop/internal/selection"
)

// A confirmed standby is already installed in the running engine. Change
// selectors first, retaining the physical member list for the next safe
// reload. Only still-eligible, installed nodes can be selected in the interim.
func (a *adaptiveSession) selectorFailover(desired groupPlan, move checkResult) (groupPlan, bool) {
	live := a.plan
	live.states = slices.Clone(desired.states)
	live.scores = desired.scores
	switched := false
	for i := range live.states {
		slot := &live.states[i]
		previous := a.plan.states[i]
		loaded := a.plan.members[slot.Group] // sorted by planGroups
		nodes := make([]selection.Candidate, 0, min(len(slot.Nodes), len(loaded)))
		for _, candidate := range slot.Nodes {
			if _, ok := slices.BinarySearch(loaded, candidate.ID); ok {
				nodes = append(nodes, candidate)
			}
		}
		slot.Nodes = nodes
		position := func(id string) int {
			return slices.IndexFunc(nodes, func(n selection.Candidate) bool { return n.ID == id })
		}
		if previous.Node == nil {
			// An unrelated group gaining its first node can wait for reload.
			slot.Node = nil
			continue
		}
		if j := position(previous.Node.ID); j >= 0 {
			slot.Node, slot.Manual = &nodes[j], previous.Manual
			continue
		}
		if j := position(move.replacement); previous.Node.ID == move.primary && j >= 0 {
			slot.Node, slot.Manual = &nodes[j], false
			switched = switched || slot.Group == move.group
			continue
		}
		// A second group lost its selection and needs an outlet outside
		// the installed set. Fall back to a normal atomic reconfiguration.
		if slot.Node != nil && position(slot.Node.ID) < 0 {
			return desired, false
		}
	}
	if !switched {
		return desired, false
	}
	return live, true
}
