package portable

import (
	"context"
	"crypto/rand"
	"slices"
	"sync"
	"time"

	"autoclash/apps/desktop/internal/core"
	"autoclash/apps/desktop/internal/probe"
	"autoclash/apps/desktop/internal/selection"
	"autoclash/apps/desktop/internal/session"
	"autoclash/apps/desktop/internal/subscription"
)

// Source includes both the opaque ID and the exact URL. Never serialize this
// cache. It belongs to one connection, network and enabled source set.
type Feeds map[Source]Feed
type Feed struct {
	nodes      []subscription.RuntimeNode
	validators subscription.Validators
}

type RefreshResult struct {
	Early      bool
	Feeds      Feeds
	Groups     []session.SourceNodes
	Outbounds  []core.Outbound
	Incomplete bool
	View       View
}

type Progress struct {
	Stage     string `json:"stage"`
	Completed int    `json:"completed"`
	Total     int    `json:"total"`
}

type View struct {
	Failed   map[string]bool
	Nodes    []selection.Candidate
	Progress Progress
}

func collectFeeds(sources []Source, feeds Feeds) ([]session.SourceNodes, map[string]subscription.RuntimeNode, bool) {
	originals := make(map[string]subscription.RuntimeNode)
	var groups []session.SourceNodes
	incomplete := false
	for _, src := range sources {
		nodes := feeds[src].nodes
		if len(nodes) == 0 {
			incomplete = true
			continue
		}
		group := session.SourceNodes{SourceID: src.ID}
		for _, node := range nodes {
			id := node.Node.Fingerprint
			if _, ok := originals[id]; !ok {
				if len(originals) >= 4096 {
					incomplete = true
					continue
				}
				originals[id] = node
			}
			group.Nodes = append(group.Nodes, node.Node)
		}
		groups = append(groups, group)
	}
	return groups, originals, incomplete
}

func NewView(groups []session.SourceNodes, stage string, completed, total int) View {
	v := View{Progress: Progress{Stage: stage, Completed: completed, Total: total}}
	for _, item := range session.Aggregate(groups) {
		n := item.Node
		v.Nodes = append(v.Nodes, selection.Candidate{ID: n.Fingerprint, Name: n.Name, Country: n.Country, City: n.City, ProbeStatus: "queued"})
	}
	return v
}

func (s State) displayNodes() []selection.Candidate {
	if s.Inventory != nil {
		return s.Inventory
	}
	return s.Nodes
}

// For push-based (Linux) transports only. Paged hosts use Summary and Page.
func (s State) Display() State {
	s.Nodes = s.displayNodes()
	s.Version = ""
	return s
}

func (s *State) Show(view View) {
	s.Version = rand.Text()
	s.Inventory = view.Nodes
	s.Progress = &view.Progress
}

func (s *State) FinishView(previous State) {
	s.Version = rand.Text()
	s.Inventory = previous.Inventory
	s.Progress = nil
	if len(s.Inventory) == 0 {
		return
	}
	verified := make(map[string]selection.Candidate, len(s.Nodes))
	for _, n := range s.Nodes {
		verified[n.ID] = n
	}
	for i, n := range s.Inventory {
		if okNode, ok := verified[n.ID]; ok {
			okNode.ProbeStatus = "passed"
			s.Inventory[i] = okNode
		} else {
			s.Inventory[i].ProbeStatus = "failed"
			s.Inventory[i].ProbeSucceeded = false
		}
	}
}

// Watch reports bounded, immutable display snapshots. No result reaches the
// active selector here. That requires a live round and host confirmation.
func Watch(tester probe.Prober, view View, publish func(View)) probe.Prober {
	index := make(map[string]int, len(view.Nodes))
	view.Nodes = slices.Clone(view.Nodes)
	for i, n := range view.Nodes {
		index[n.ID] = i
	}
	return &watcher{Prober: tester, view: view, index: index, publish: publish}
}

type watcher struct {
	probe.Prober
	mu      sync.Mutex
	index   map[string]int
	view    View
	last    time.Time
	publish func(View)
}

func (w *watcher) update(ctx context.Context, id, status string, latency int) {
	w.mu.Lock()
	defer w.mu.Unlock()
	i, ok := w.index[id]
	if !ok || ctx.Err() != nil {
		return
	}
	n := &w.view.Nodes[i]
	n.ProbeStatus = status
	n.LatencyMillis = latency
	if status != "testing" {
		w.view.Progress.Completed++
	}
	if w.view.Progress.Completed != w.view.Progress.Total && time.Since(w.last) < 500*time.Millisecond {
		return
	}
	w.last = time.Now()
	w.publish(View{Nodes: slices.Clone(w.view.Nodes), Progress: w.view.Progress})
}

func (w *watcher) Probe(ctx context.Context, node subscription.Node) probe.Outcome {
	w.update(ctx, node.Fingerprint, "testing", 0)
	result := w.Prober.Probe(ctx, node)
	status := "failed"
	if result.Succeeded && result.LatencyMillis >= 0 {
		status = "passed"
	}
	w.update(ctx, node.Fingerprint, status, result.LatencyMillis)
	return result
}
