package mobile

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"net/url"
	"path/filepath"
	"runtime"
	"slices"
	"sync"
	"time"

	"autoclash/apps/desktop/internal/core"
	"autoclash/apps/desktop/internal/portable"
	"autoclash/apps/desktop/internal/probe"
	"autoclash/apps/desktop/internal/routing"
	"autoclash/apps/desktop/internal/selection"
	"autoclash/apps/desktop/internal/session"
	"autoclash/apps/desktop/internal/subscription"
	"github.com/metacubex/mihomo/tunnel"
)

// Mihomo has one process-wide executor. Start and Stop must complete in order
// even when the OS creates a replacement VPN service during a network change.
var lifecycle sync.Mutex
var current *connection

type connection struct {
	mu           sync.Mutex
	workers      sync.WaitGroup
	network      *network
	networkID    string
	sources      []portable.Source
	feeds        portable.Feeds
	previous     []selection.Candidate
	history      *probe.History
	state        portable.State
	best         string
	round        string
	cancel       context.CancelFunc
	monitor      *portable.Monitor
	early        bool
	fields       map[string]map[string]any
	stopMonitor  context.CancelFunc
	cancelReview context.CancelFunc
}

const wireLimit = 1 << 20

func decode(raw string) (portable.Command, bool) {
	var req portable.Command
	if len(raw) > wireLimit || json.Unmarshal([]byte(raw), &req) != nil || len(req.Sources) > 128 ||
		(req.Group != "" && req.Group != routing.GroupProxy) {
		return portable.Command{}, false
	}
	seen := map[string]bool{}
	for _, s := range req.Sources {
		parsed, err := url.Parse(s.URL)
		if s.ID == "" || seen[s.ID] || err != nil || parsed.Scheme != "https" || parsed.Hostname() == "" || parsed.User != nil {
			return portable.Command{}, false
		}
		seen[s.ID] = true
	}
	return req, true
}

func encode(state portable.State) string {
	for {
		data, err := json.Marshal(state)
		if err != nil || len(data) > wireLimit && len(state.Nodes) == 0 {
			return `{"state":"failed","tunnel":false,"message":"无法读取隧道状态"}`
		}
		if len(data) <= wireLimit {
			return string(data)
		}
		// Retain the real selection and keep the extension message bounded.
		state.Nodes = state.Nodes[:len(state.Nodes)/2]
		state.Message = "节点较多，仅显示部分测速结果"
	}
}

func failed() string {
	return encode(portable.State{State: "failed", Message: "无法启动转发引擎，请检查订阅、规则和 VPN 授权"})
}

// Start takes a borrowed descriptor. It returns only after Mihomo has
// accepted the tunnel. Fetching and probing are asynchronous, initially DIRECT.
func Start(fd int64, home, request string, protector Protector) string {
	return start(fd, 0, home, request, protector)
}

func start(fd int64, port int, home, request string, protector Protector) string {
	lifecycle.Lock()
	defer lifecycle.Unlock()
	stopLocked()
	req, ok := decode(request)
	if !ok || req.Action != "start" || !filepath.IsAbs(home) || (runtime.GOOS == "android" && protector == nil) {
		return failed()
	}
	rules, ok := portable.ParseRules(req.Rules)
	n := &network{protector: protector}
	if !ok || !openEngine(fd, port, home, n, rules) {
		return failed()
	}
	c := &connection{network: n, networkID: rand.Text(), sources: req.Sources, history: probe.NewHistory(10), state: portable.State{State: "direct", Tunnel: port == 0, SystemProxy: port != 0}}
	current = c
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(req.Sources) > 0 && (runtime.GOOS == "android" || runtime.GOOS == "darwin") {
		ctx, cancel := context.WithCancel(context.Background())
		c.stopMonitor = cancel
		c.workers.Go(func() { c.monitorLoop(ctx) })
	}
	c.refresh(req.NoCDN, false)
	return encode(c.state.Summary())
}

// Status returns only the active network's display state.
func Status() string {
	lifecycle.Lock()
	defer lifecycle.Unlock()
	if current == nil {
		return encode(portable.State{State: "stopped"})
	}
	current.mu.Lock()
	defer current.mu.Unlock()
	return encode(current.state.Summary())
}

func (c *connection) invalidate() {
	if c.cancel != nil {
		c.cancel()
	}
	c.cancel = nil
	c.round = ""
	c.state.Measuring = false
	c.state.Progress = nil
	c.previous = nil
	c.early = false
}

func stopLocked() {
	if current == nil {
		return
	}
	c := current
	current = nil
	c.mu.Lock()
	if c.stopMonitor != nil {
		c.stopMonitor()
	}
	c.invalidate()
	c.mu.Unlock()
	activeNetwork.Store(nil)
	c.workers.Wait()
	closeEngine()
}

// Stop is safe to call after startup failure, withdrawal or a previous Stop.
func Stop() {
	lifecycle.Lock()
	defer lifecycle.Unlock()
	stopLocked()
}

// Command changes only this session. Subscription changes require a new Start.
func Command(request string) string {
	lifecycle.Lock()
	defer lifecycle.Unlock()
	c := current
	if c == nil {
		return encode(portable.State{State: "stopped"})
	}
	req, ok := decode(request)
	if ok && req.Action == "stop" {
		stopLocked()
		return encode(portable.State{State: "stopped"})
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if !ok || len(req.Sources) != 0 {
		return c.reject("命令无效，配置未更改")
	}
	switch req.Action {
	case "nodes":
		return encode(c.state.Page(req.Version, req.Offset))
	case "rules":
		rules, valid := portable.ParseRules(req.Rules)
		if !valid || !replaceRules(rules) {
			return c.reject("规则无效，仍在使用上一次配置")
		}
	case "select", "auto":
		if c.cancelReview != nil {
			c.cancelReview()
		}
		id := c.best
		if req.Action == "select" {
			id = req.NodeID
		}
		i := slices.IndexFunc(c.state.Nodes, func(n selection.Candidate) bool { return n.ID == id })
		if i < 0 || !setChoice(tunnel.Proxies(), id) {
			return c.reject("该节点已不可用")
		}
		c.state.Node = &c.state.Nodes[i]
		c.state.Manual = req.Action == "select"
	case "initialize":
		if len(c.sources) == 0 {
			return c.reject("请先启用订阅")
		}
		c.refresh(req.NoCDN, true)
	case "cancel":
		if c.cancel != nil {
			c.restoreCheckpoint()
		}
		c.invalidate()
		c.state.Message = "已取消测速"
	case "status", "clear_failures":
	default:
		return c.reject("无法识别命令")
	}
	return encode(c.state.Summary())
}

func (c *connection) reject(message string) string {
	state := c.state
	state.Message = message
	return encode(state.Summary())
}

func (c *connection) refresh(noCDN, manual bool) {
	if c.cancel != nil || len(c.sources) == 0 {
		return
	}
	if c.cancelReview != nil {
		c.cancelReview()
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	c.cancel = cancel
	round := rand.Text()
	c.round = round
	c.state.Measuring = true
	c.state.Message = "正在刷新订阅"
	c.previous = c.state.Inventory
	previous := c.feeds
	plan := portable.ScanPlan{Manual: manual, Previous: c.state.Sources}
	show := func(view portable.View) {
		c.mu.Lock()
		defer c.mu.Unlock()
		if c.round != round || ctx.Err() != nil {
			return
		}
		c.state.Show(view)
		if view.Progress.Stage == "https" {
			c.state.Message = "正在测速"
		}
	}
	history := probe.NewHistory(10)
	history.Restore(c.history.Snapshot())
	c.workers.Go(func() {
		defer cancel()
		options := c.network.fetchOptions()
		options.NoCDN = noCDN
		early, stopEarly := context.WithCancel(ctx)
		var preview sync.WaitGroup
		var warm func(portable.RefreshResult)
		if !manual && c.stopMonitor != nil {
			warm = func(batch portable.RefreshResult) {
				preview.Go(func() { c.preview(early, round, batch) })
			}
		}
		batch := portable.RefreshStaged(ctx, c.sources, options, previous, show, warm)
		stopEarly()
		preview.Wait()
		groups, outbounds, incomplete := batch.Groups, batch.Outbounds, batch.Incomplete
		fields := make(map[string]map[string]any, len(outbounds))
		for _, out := range outbounds {
			fields[out.Name] = out.Fields
		}
		c.mu.Lock()
		accepted := c.installBatch(ctx, round, batch, fields)
		if accepted && c.state.Node != nil {
			plan.Priority = c.state.Node.ID
		}
		c.mu.Unlock()
		if !accepted {
			return
		}
		show(batch.View)
		tester := portable.Watch(httpsProbe{fields: fields}, batch.View, show)
		var prober probe.Prober = tester
		if runtime.GOOS == "android" || runtime.GOOS == "darwin" {
			prober = &portable.FirstVerified{Prober: tester, Network: c.networkID, Round: round, Ready: func(n selection.Candidate) {
				c.mu.Lock()
				defer c.mu.Unlock()
				c.acceptFirst(ctx, n, groups, fields)
			}}
		}
		if manual && c.stopMonitor != nil {
			plan.Guard = &portable.SweepGuard{
				Probe: httpsProbe{fields: fields},
				Active: func() string {
					c.mu.Lock()
					defer c.mu.Unlock()
					if c.round != round || c.state.Node == nil {
						return ""
					}
					return c.state.Node.ID
				},
				Switch: func(call context.Context, old string, n selection.Candidate) {
					c.mu.Lock()
					defer c.mu.Unlock()
					c.installVerified(call, n, groups, fields, old)
				},
			}
		}
		plan.Failed = batch.View.Failed
		result, report, err := portable.Scan(ctx, groups, session.Params{NetworkID: c.networkID, RoundID: round, Concurrency: 6}, history, prober, plan)
		c.mu.Lock()
		defer c.mu.Unlock()
		if c.round != round {
			return
		}
		c.finishRound(ctx, err, result, history, outbounds, incomplete)
		if c.history == history {
			c.state.ApplyReport(report)
			c.monitor = portable.NewMonitor(c.networkID, groups, c.state, time.Now())
			c.fields = fields
		}
	})
}

// Commit membership before testing. A failed download already carries
// forward its previous feed. Only authorized, successfully pinned nodes
// may remain selectable while a long manual sweep runs.
func (c *connection) installBatch(ctx context.Context, round string, batch portable.RefreshResult, fields map[string]map[string]any) bool {
	if c.round != round || !c.state.Measuring || batch.Early {
		return false
	}
	if ctx.Err() != nil || batch.Feeds == nil {
		c.restoreCheckpoint()
		c.invalidate()
		c.state.Message = "刷新未完成，保留当前出口"
		return false
	}
	authorized := make(map[string]bool, len(fields))
	for _, group := range batch.Groups {
		for _, node := range group.Nodes {
			if fields[node.Fingerprint] != nil {
				authorized[node.Fingerprint] = true
			}
		}
	}
	if c.state.Node != nil && !authorized[c.state.Node.ID] {
		if !replaceNodes(nil, "DIRECT") {
			c.invalidate()
			c.state = portable.State{State: "failed", Message: "无法确认直连出口"}
			return false
		}
		c.state.State, c.state.Node, c.state.Nodes, c.state.Manual = "direct", nil, nil, false
		c.best = ""
	} else {
		c.state.Nodes = slices.DeleteFunc(slices.Clone(c.state.Nodes), func(n selection.Candidate) bool { return !authorized[n.ID] })
		if c.state.Node != nil && !authorized[c.best] {
			c.best = c.state.Node.ID
		}
	}
	c.feeds, c.fields = batch.Feeds, fields
	c.monitor = portable.NewMonitor(c.networkID, batch.Groups, c.state, time.Now())
	if c.monitor == nil {
		c.state.Inventory, c.state.Sources = nil, nil
	}
	c.state.Version = rand.Text()
	c.early = true
	return true
}

// The preview can run while another subscription or DNS request is pending.
// It owns no shared history and cannot overwrite a later full scan.
func (c *connection) preview(ctx context.Context, round string, batch portable.RefreshResult) {
	fields := make(map[string]map[string]any, len(batch.Outbounds))
	for _, item := range batch.Outbounds {
		fields[item.Name] = item.Fields
	}
	history := probe.NewHistory(1)
	first := &portable.FirstVerified{Network: c.networkID, Round: round,
		Prober: portable.WithProbeHints(httpsProbe{fields: fields}, history, c.networkID, true),
		Ready: func(n selection.Candidate) {
			c.mu.Lock()
			defer c.mu.Unlock()
			c.acceptFirst(ctx, n, batch.Groups, fields)
		}}
	_, _ = session.Run(ctx, batch.Groups, session.Params{NetworkID: c.networkID, RoundID: round, Concurrency: 6, FirstSuccessWindow: 100 * time.Millisecond}, history, first)
}

// Called with c.mu held. Never replace an existing exit during a refresh.
func (c *connection) acceptFirst(ctx context.Context, n selection.Candidate, groups []session.SourceNodes, fields map[string]map[string]any) {
	c.installVerified(ctx, n, groups, fields, "")
}

func (c *connection) installVerified(ctx context.Context, n selection.Candidate, groups []session.SourceNodes, fields map[string]map[string]any, replaces string) {
	old := ""
	if c.state.Node != nil {
		old = c.state.Node.ID
	}
	if ctx.Err() != nil || n.NetworkID != c.networkID || n.RoundID != c.round || !c.state.Measuring || old != replaces || !n.ProbeSucceeded || fields[n.ID] == nil {
		return
	}
	authorized := slices.ContainsFunc(groups, func(g session.SourceNodes) bool {
		return slices.ContainsFunc(g.Nodes, func(node subscription.Node) bool { return node.Fingerprint == n.ID })
	})
	if !authorized || !replaceNodes([]core.Outbound{{Name: n.ID, Fields: fields[n.ID]}}, n.ID) {
		return
	}
	c.state.State, c.state.Node, c.state.Nodes, c.state.Version = "running", &n, []selection.Candidate{n}, rand.Text()
	c.best = n.ID
	c.state.Manual = false
	// The early exit is live. Keep its exact authorized snapshot ready even
	// if the remaining DNS/HTTPS work times out or the user cancels it.
	c.monitor = portable.NewMonitor(c.networkID, groups, c.state, time.Now())
	c.fields = fields
	c.early = true
}

func (c *connection) restoreCheckpoint() {
	if c.early {
		c.state = c.monitor.Checkpoint(c.state)
		return
	}
	c.state.Inventory, c.state.Version = c.previous, rand.Text()
}

// The source list and physical network are immutable for this connection.
// Commit only a complete, current round, including its private history.
func (c *connection) finishRound(ctx context.Context, err error, result session.Outcome, history *probe.History, outbounds []core.Outbound, incomplete bool) {
	defer c.invalidate()
	if err != nil || ctx.Err() != nil {
		c.restoreCheckpoint()
		c.state.Message = "测速未完成，保留当前出口"
		return
	}
	next := portable.Selection(c.state, result)
	if incomplete {
		next.Message = "部分来源或节点未能载入"
	}
	best, id := "", "DIRECT"
	if result.Found {
		best, id = result.Selected.ID, next.Node.ID
	}
	valid := make(map[string]bool, len(next.Nodes))
	for _, n := range next.Nodes {
		valid[n.ID] = true
	}
	outbounds = slices.DeleteFunc(outbounds, func(out core.Outbound) bool { return !valid[out.Name] })
	if !replaceNodes(outbounds, id) {
		if !replaceNodes(nil, "DIRECT") {
			c.state = portable.State{State: "failed", Message: "无法确认直连出口"}
			return
		}
		next = portable.State{State: "direct", Tunnel: true, Message: "节点加载失败，已恢复直连"}
		best = ""
	}
	next.FinishView(c.state)
	next.SystemProxy = c.state.SystemProxy
	next.Tunnel = !next.SystemProxy
	c.history, c.state, c.best = history, next, best
}
