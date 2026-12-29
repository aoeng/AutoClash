package portable

import (
	"context"
	"crypto/rand"
	"maps"
	"slices"
	"time"

	"autoclash/apps/desktop/internal/probe"
	"autoclash/apps/desktop/internal/selection"
	"autoclash/apps/desktop/internal/session"
	"autoclash/apps/desktop/internal/subscription"
)

// A monitor belongs to a single committed feed snapshot. Each check starts
// with a copy. Only the owning connection may accept the resulting update.
type Monitor struct {
	network                  string
	nodes                    map[string]session.AggregatedNode
	order                    []string
	next, expand             time.Time
	cursor, attempts, missed int
	primary, challenger      string
	held                     time.Time
	gains                    int
}

func NewMonitor(network string, groups []session.SourceNodes, state State, now time.Time) *Monitor {
	m := &Monitor{network: network, nodes: make(map[string]session.AggregatedNode), expand: now.Add(4 * time.Minute)}
	// Round-robin by source so large feeds do not hide smaller ones.
	var queues [][]string
	for _, g := range groups {
		var ids []string
		for _, n := range g.Nodes {
			if n.Fingerprint == "" {
				continue
			}
			if _, ok := m.nodes[n.Fingerprint]; !ok {
				m.nodes[n.Fingerprint] = session.AggregatedNode{Node: n}
				ids = append(ids, n.Fingerprint)
			}
		}
		queues = append(queues, ids)
	}
	for _, item := range session.Aggregate(groups) {
		m.nodes[item.Node.Fingerprint] = item
	}
	for len(m.order) < len(m.nodes) {
		for i, q := range queues {
			if len(q) > 0 {
				m.order = append(m.order, q[0])
				queues[i] = q[1:]
			}
		}
	}
	if network == "" || len(m.order) == 0 {
		return nil
	}
	if state.Node != nil {
		m.primary = state.Node.ID
		m.held = now
	}
	m.schedule(state, now)
	return m
}

// Checkpoint publishes only already-installed, verified choices. Discard
// progress from an interrupted scan without reviving members of an older
// snapshot. Other pinned candidates remain available for subsequent checks.
func (m *Monitor) Checkpoint(s State) State {
	s.Measuring = false
	s.Progress = nil
	s.Version = rand.Text()
	if m == nil {
		return s
	}
	s.Inventory = make([]selection.Candidate, 0, len(m.order))
	status := make(map[string]SourceStatus)
	for _, id := range m.order {
		item := m.nodes[id]
		n := item.Node
		row := selection.Candidate{ID: id, Name: n.Name, Country: n.Country, City: n.City, ProbeStatus: "deferred"}
		if s.Node != nil && s.Node.ID == id && s.Node.ProbeSucceeded {
			row = *s.Node
			row.ProbeStatus = "passed"
		}
		s.Inventory = append(s.Inventory, row)
		for _, owner := range item.SourceIDs {
			q := status[owner]
			q.Review = s.Sources[owner].Review
			q.Reduced = q.Review.Reduced()
			q.Count++
			if row.ProbeSucceeded {
				q.Passed++
				q.Tested++
				q.Average = row.LatencyMillis
			}
			status[owner] = q
		}
	}
	s.Sources = status
	return s
}

func (m *Monitor) schedule(s State, now time.Time) {
	if s.Node != nil {
		m.attempts = 0
		m.next = now.Add(30 * time.Second)
		if m.missed > 0 {
			m.next = now.Add(6 * time.Second)
		}
		return
	}
	delays := [...]time.Duration{2 * time.Second, 6 * time.Second, 15 * time.Second, 5 * time.Minute}
	m.next = now.Add(delays[min(m.attempts, len(delays)-1)])
	m.attempts++
}

func (m *Monitor) Due(s State, now time.Time) bool {
	return m != nil && !s.Measuring && (s.State == "direct" || s.State == "running") && !now.Before(m.next)
}

// Primary plus three hot standbys. Borrow additional candidates only when
// the pool is thin or when slower rotation is due. No full inventory sweeps.
func (m *Monitor) batch(s State, now time.Time) []subscription.Node {
	seen := map[string]bool{}
	var nodes []subscription.Node
	add := func(key string) {
		if item, ok := m.nodes[key]; ok && !seen[key] {
			nodes = append(nodes, item.Node)
			seen[key] = true
		}
	}
	if s.Node != nil {
		add(s.Node.ID)
	}
	for _, n := range s.Nodes {
		if len(nodes) >= 4 {
			break
		}
		add(n.ID)
	}
	limit := 4
	if s.Node == nil {
		limit = 16
	} else if !now.Before(m.expand) {
		limit = 12
		m.expand = now.Add(4 * time.Minute)
	}
	// Unmeasured nodes first, then rotate over previously measured nodes.
	if len(nodes) < limit {
		pending := make(map[string]string)
		for _, n := range s.Inventory {
			if n.ProbeStatus == "deferred" || n.ProbeStatus == "queued" {
				pending[n.ID] = n.ProbeStatus
			}
		}
		// Previously working exits displaced by a shared outage get the
		// first rescue slots, ahead of deferred and failed candidates.
		for _, status := range []string{"queued", "deferred", ""} {
			if len(nodes) >= limit {
				break
			}
			for range m.order {
				key := m.order[m.cursor]
				m.cursor = (m.cursor + 1) % len(m.order)
				if status == "" || pending[key] == status {
					add(key)
				}
				if len(nodes) >= limit {
					break
				}
			}
		}
	}
	return nodes
}

type Review struct {
	owner *Monitor
	state State
	next  Monitor
	nodes []subscription.Node
	round string
}

type Update struct {
	State   State
	Best    selection.Candidate
	History *probe.History
	Monitor *Monitor
}

func (m *Monitor) Prepare(s State, now time.Time) *Review {
	if !m.Due(s, now) {
		return nil
	}
	r := &Review{owner: m, state: s, next: *m, round: rand.Text()}
	r.nodes = r.next.batch(s, now)
	return r
}

func (r *Review) Current(m *Monitor, s State, network string) bool {
	if r == nil || m == nil || r.owner != m || m.network != network || s.Measuring ||
		r.state.Version != s.Version || r.state.Manual != s.Manual || r.state.State != s.State {
		return false
	}
	if r.state.Node == nil || s.Node == nil {
		return r.state.Node == s.Node
	}
	return r.state.Node.ID == s.Node.ID
}

// Run never mutates a live state, source, history or selector. Host-side
// cancellation plus Current are required before applying a completed round.
func (r *Review) Run(ctx context.Context, h *probe.History, tester probe.Prober) *Update {
	ctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	if ctx.Err() != nil || len(r.nodes) == 0 {
		return nil
	}
	history := probe.NewHistory(10)
	history.Restore(h.Snapshot())
	params := session.Params{NetworkID: r.next.network, RoundID: r.round, Concurrency: 6}
	worker := WithProbeHints(tester, history, params.NetworkID, r.state.Node == nil || r.next.missed > 0)
	result, err := session.Run(ctx, []session.SourceNodes{{Nodes: r.nodes}}, params, history, worker)
	if err != nil || ctx.Err() != nil || Rank(&result, history, params.NetworkID, r.round, time.Now()) != nil {
		return nil
	}
	return r.merge(result, history, time.Now())
}

func (r *Review) merge(result session.Outcome, history *probe.History, now time.Time) *Update {
	m := r.next
	next := r.state
	observed := make(map[string]selection.Candidate, len(result.Candidates))
	for _, n := range result.Candidates {
		if n.NetworkID != m.network || n.RoundID != r.round {
			return nil
		}
		observed[n.ID] = n
	}
	best := result.Selected
	if next.Node != nil {
		id := next.Node.ID
		if m.primary != id {
			m.missed, m.gains, m.held = 0, 0, now
		}
		m.primary = id
		n, checked := observed[id]
		if !checked {
			return nil
		}
		if n.ProbeSucceeded {
			m.missed = 0
			// A marginal or one-off win does not move live traffic.
			next.Node = &n
			if !next.Manual && best.ID != id && n.StabilityScore > 0 && best.StabilityScore >= n.StabilityScore+5 {
				if m.challenger != best.ID {
					m.challenger, m.gains = best.ID, 0
				}
				m.gains++
				if m.gains >= 2 && now.Sub(m.held) >= 2*time.Minute {
					next.Node = &best
				}
			} else {
				m.gains = 0
			}
		} else {
			m.missed++
			m.gains = 0
			if !result.Found && m.missed < 2 {
				// A brief device outage is not evidence for a better exit.
				m.schedule(next, now)
				return &Update{State: next, Best: *next.Node, History: history, Monitor: &m}
			}
			next.Node = nil
			next.Manual = false
		}
	}
	if next.Node == nil {
		m.missed = 0
		if result.Found {
			next.Node = &best
		}
	}
	if next.Node == nil {
		next.State = "direct"
	} else {
		next.State = "running"
		if next.Node.ID != m.primary {
			m.primary, m.gains, m.held = next.Node.ID, 0, now
		}
	}
	verified := Selection(State{}, result).Nodes
	for _, old := range next.Nodes {
		if _, checked := observed[old.ID]; !checked && next.Node != nil {
			verified = append(verified, old)
		}
	}
	next.Nodes = verified
	next.Inventory = slices.Clone(next.Inventory)
	next.Sources = maps.Clone(next.Sources)
	for i, old := range next.Inventory {
		n, ok := observed[old.ID]
		if !ok {
			if next.Node == nil && old.ProbeSucceeded {
				// DIRECT makes a previous grant stale. No probe was sent for
				// this candidate, so it is neither a success nor a failure.
				next.Inventory[i] = selection.Candidate{ID: old.ID, Name: old.Name, Country: old.Country, City: old.City, ProbeStatus: "queued"}
			}
			continue
		}
		n.ProbeStatus = "failed"
		if n.ProbeSucceeded {
			n.ProbeStatus = "passed"
		}
		next.Inventory[i] = n
	}
	m.updateSources(&next, observed, now)
	next.Version = rand.Text()
	m.schedule(next, now)
	return &Update{State: next, Best: best, History: history, Monitor: &m}
}

// Rechecks affect displayed availability, never the source-quality streak.
func (m *Monitor) updateSources(s *State, observed map[string]selection.Candidate, now time.Time) {
	for id, q := range s.Sources {
		q.Passed, q.Tested, q.Average = 0, 0, 0
		s.Sources[id] = q
	}
	for _, n := range s.Inventory {
		if n.ProbeStatus != "passed" && n.ProbeStatus != "failed" {
			continue
		}
		for _, id := range m.nodes[n.ID].SourceIDs {
			q, ok := s.Sources[id]
			if !ok {
				continue
			}
			q.Tested++
			if n.ProbeSucceeded {
				q.Passed++
				q.Average += n.LatencyMillis
				if _, ok := observed[n.ID]; ok {
					q.LastSuccess = now
				}
			}
			s.Sources[id] = q
		}
	}
	for id, q := range s.Sources {
		if q.Passed > 0 {
			q.Average /= q.Passed
		}
		s.Sources[id] = q
	}
}
