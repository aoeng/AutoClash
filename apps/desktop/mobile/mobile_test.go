package mobile

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"autoclash/apps/desktop/internal/core"
	"autoclash/apps/desktop/internal/portable"
	"autoclash/apps/desktop/internal/probe"
	"autoclash/apps/desktop/internal/selection"
	"autoclash/apps/desktop/internal/session"
	C "github.com/metacubex/mihomo/constant"
	"github.com/metacubex/mihomo/log"
	"github.com/metacubex/mihomo/tunnel"
)

func TestEngineConfig(t *testing.T) {
	log.SetLevel(log.SILENT)
	C.SetHomeDir(t.TempDir())
	rules, ok := portable.ParseRules([]portable.DomainRule{{Domain: "example.org", Kind: "subtree"}})
	if !ok {
		t.Fatal("rule rejected")
	}
	cfg, err := engineConfig(rules, nil)
	if err != nil {
		t.Fatal(err)
	}
	tun := cfg.General.Tun
	if tun.Enable || tun.AutoRoute || tun.AutoDetectInterface || tun.RecvMsgX || tun.SendMsgX || tun.MTU != 1500 || tun.Stack != C.TunGvisor ||
		tun.Inet4Address[0].String() != "172.19.0.1/30" || tun.Inet6Address[0].String() != "fdfe:dcba:9876::1/126" {
		t.Fatal("inconsistent host interface")
	}
	if cfg.Profile.StoreSelected || cfg.Profile.StoreFakeIP || !cfg.DNS.Enable || !cfg.DNS.IPv6 || !setChoice(cfg.Proxies, "DIRECT") ||
		len(cfg.Rules) != 2 || cfg.Rules[0].Adapter() != selectorName || cfg.Rules[1].Adapter() != "DIRECT" {
		t.Fatal("unexpected DNS, persistence, selector or routing mode")
	}
}

func TestBundledGFWListLoadsIntoMihomo(t *testing.T) {
	log.SetLevel(log.SILENT)
	C.SetHomeDir(t.TempDir())
	list := portable.DomainRule{Domain: "gfwlist.invalid", Kind: "gfwlist"}
	if _, ok := portable.ParseRules([]portable.DomainRule{list, list}); ok {
		t.Fatal("duplicate list expansion allowed")
	}
	rules, ok := portable.ParseRules([]portable.DomainRule{{Domain: "example.org", Kind: "exact"}, list})
	if !ok {
		t.Fatal("built-in rules rejected")
	}
	cfg, err := engineConfig(rules, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg.Rules) < 4000 || cfg.Rules[0].Adapter() != selectorName || cfg.Rules[1].Adapter() != "DIRECT" || cfg.Rules[len(cfg.Rules)-2].Adapter() != selectorName || cfg.Rules[len(cfg.Rules)-1].Adapter() != "DIRECT" {
		t.Fatal("user, exceptions, proxy domains and fallback out of order")
	}
}

func TestInvalidStartAndStop(t *testing.T) {
	for _, raw := range []string{
		`{"action":"start","sources":[{"id":"a","url":"http://example.org"}]}`,
		`{"action":"start","sources":[{"id":"a","url":"https://example.org"},{"id":"a","url":"https://example.net"}]}`,
		`{"action":"start","group":"game"}`, strings.Repeat(" ", wireLimit+1),
	} {
		if _, ok := decode(raw); ok {
			t.Fatal("accepted invalid command")
		}
	}
	for _, raw := range []string{`{"action":"start"}`, `{"action":"start","rules":[{"domain":"com"}]}`, `{"action":"start","sources":[{"id":"x","url":"https://example.org/private"}]}`} {
		result := Start(-1, t.TempDir(), raw, nil)
		if !strings.Contains(result, `"state":"failed"`) || strings.Contains(result, "private") {
			t.Fatal("invalid descriptor or credential leak")
		}
	}
	Stop()
	Stop()
	if !strings.Contains(Status(), `"state":"stopped"`) || activeNetwork.Load() != nil {
		t.Fatal("stale session")
	}
}

func TestEarlyExitRespectsSession(t *testing.T) {
	log.SetLevel(log.SILENT)
	C.SetHomeDir(t.TempDir())
	defer tunnel.UpdateProxies(nil, nil)
	c := &connection{networkID: "one", round: "current", state: portable.State{State: "direct", Tunnel: true, Measuring: true}}
	fields := map[string]any{"type": "http", "server": "example.org", "port": 8443}
	n := selection.Candidate{ID: "first", NetworkID: "one", RoundID: "old", ProbeSucceeded: true}
	c.acceptFirst(t.Context(), n, fields)
	n.NetworkID, n.RoundID = "other", "current"
	c.acceptFirst(t.Context(), n, fields)
	n.NetworkID = "one"
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	c.acceptFirst(ctx, n, fields)
	if c.state.Node != nil {
		t.Fatal("invalid first exit accepted")
	}
	c.acceptFirst(t.Context(), n, fields)
	if c.state.Node == nil || !c.state.Measuring || c.state.Version == "" || c.best != "first" {
		t.Fatal("missing provisional choice")
	}
	c.state.Manual = true
	n.ID = "other"
	c.acceptFirst(t.Context(), n, fields)
	if !c.state.Manual || c.state.Node.ID != "first" {
		t.Fatal("replaced manual choice")
	}
}

func TestApplyReviewRestoresVerifiedMobileOutlet(t *testing.T) {
	log.SetLevel(log.SILENT)
	C.SetHomeDir(t.TempDir())
	defer tunnel.UpdateProxies(nil, nil)
	fields := map[string]map[string]any{
		"a": {"type": "http", "server": "example.org", "port": 8443},
		"b": {"type": "http", "server": "example.org", "port": 8444},
	}
	direct := portable.State{State: "direct", Tunnel: true}
	nodes := []selection.Candidate{{ID: "a", ProbeSucceeded: true}, {ID: "b", ProbeSucceeded: true}}
	next := portable.State{State: "running", Tunnel: true, Nodes: nodes, Node: &nodes[0]}
	if applyReview(direct, next, nil) || !applyReview(direct, next, fields) {
		t.Fatal("rescue did not require a complete verified configuration")
	}
	backup := next
	backup.Node = &nodes[1]
	if !applyReview(next, backup, fields) || !applyReview(backup, direct, fields) {
		t.Fatal("selector could not move to standby or direct")
	}
}

func TestSelectionAndCancellation(t *testing.T) {
	log.SetLevel(log.SILENT)
	C.SetHomeDir(t.TempDir())
	c := &connection{networkID: "n", history: probe.NewHistory(10), state: portable.State{State: "direct", Tunnel: true}}
	current = c
	defer func() { current = nil; tunnel.UpdateProxies(nil, nil); tunnel.UpdateRules(nil, nil, nil) }()
	a := selection.Candidate{ID: "a", Name: "A", ProbeSucceeded: true, LatencyMillis: 40, NetworkID: "n", RoundID: "r"}
	b := selection.Candidate{ID: "b", Name: "B", ProbeSucceeded: true, LatencyMillis: 60, NetworkID: "n", RoundID: "r"}
	result := session.Outcome{Selected: a, Found: true, Candidates: []selection.Candidate{a, b}}
	var outbounds []core.Outbound
	for _, id := range []string{"a", "b"} {
		outbounds = append(outbounds, core.Outbound{Name: id, Fields: map[string]any{"type": "http", "server": "example.org", "port": 8443}})
	}
	c.round = "r"
	c.finishRound(context.Background(), nil, result, c.history, outbounds, false)
	if c.state.Node == nil || c.state.Node.ID != "a" || c.state.Manual {
		t.Fatal("automatic selection failed")
	}
	Command(`{"action":"select","node_id":"b"}`)
	Command(`{"action":"rules","rules":[{"domain":"example.org","kind":"exact"}]}`)
	if c.state.Node.ID != "b" || !c.state.Manual || len(tunnel.Rules()) != 2 {
		t.Fatal("manual selection lost")
	}
	Command(`{"action":"select","node_id":"missing"}`)
	if c.state.Node.ID != "b" {
		t.Fatal("invalid selection changed route")
	}
	Command(`{"action":"auto"}`)
	if c.state.Node.ID != "a" || c.state.Manual {
		t.Fatal("auto not restored")
	}
	ctx, cancel := context.WithCancel(context.Background())
	c.cancel = cancel
	c.round = "expired"
	Command(`{"action":"cancel"}`)
	previous := c.history
	c.finishRound(ctx, nil, session.Outcome{}, probe.NewHistory(10), nil, false)
	if c.history != previous || c.state.Node.ID != "a" || ctx.Err() == nil {
		t.Fatal("canceled result committed")
	}
	c.finishRound(context.Background(), nil, session.Outcome{}, c.history, nil, true)
	if c.state.Node != nil || c.state.State != "direct" || !c.state.Tunnel || tunnel.Proxies()["a"] != nil {
		t.Fatal("failed to restore DIRECT")
	}
}

type fakeConn struct{}

func (fakeConn) Control(fn func(uintptr)) error { fn(42); return nil }
func (fakeConn) Read(func(uintptr) bool) error  { panic("unexpected read") }
func (fakeConn) Write(func(uintptr) bool) error { panic("unexpected write") }

type testProtector bool

func (p testProtector) Protect(fd int64) bool { return bool(p) && fd == 42 }

func TestNetworkOwnership(t *testing.T) {
	defer activeNetwork.Store(nil)
	a := &network{protector: testProtector(true)}
	b := &network{protector: testProtector(false)}
	activeNetwork.Store(a)
	if a.control("tcp", "", fakeConn{}) != nil {
		t.Fatal("authorized socket blocked")
	}
	activeNetwork.Store(b)
	if a.control("udp", "", fakeConn{}) == nil || b.control("udp", "", fakeConn{}) == nil {
		t.Fatal("unprotected socket accepted")
	}
}

func TestBoundedWireSnapshot(t *testing.T) {
	state := portable.State{State: "running", Tunnel: true, Node: &selection.Candidate{ID: "selected"}}
	for range 4096 {
		state.Nodes = append(state.Nodes, selection.Candidate{Name: strings.Repeat("n", 220)})
	}
	data := encode(state)
	var decoded portable.State
	if len(data) > wireLimit || json.Unmarshal([]byte(data), &decoded) != nil || decoded.Node.ID != "selected" || decoded.Message == "" || len(state.Nodes) != 4096 {
		t.Fatal("wire snapshot not bounded")
	}
}

func TestStatusAndPageDoNotShareLargePayload(t *testing.T) {
	previous := current
	defer func() { current = previous }()
	current = &connection{state: portable.State{State: "running", Tunnel: true, Version: "round", Nodes: make([]selection.Candidate, 4096)}}
	current.state.Node = &current.state.Nodes[0]
	current.state.Nodes[4095].ID = "last"
	var summary, page, stale portable.State
	if json.Unmarshal([]byte(Status()), &summary) != nil || summary.Count != 4096 || summary.Nodes != nil || summary.Node == nil {
		t.Fatal("polling must not contain the inventory")
	}
	if json.Unmarshal([]byte(Command(`{"action":"nodes","nodes_version":"round","offset":3968}`)), &page) != nil ||
		len(page.Nodes) != 128 || page.Nodes[127].ID != "last" {
		t.Fatal("last page unreachable")
	}
	if json.Unmarshal([]byte(Command(`{"action":"nodes","nodes_version":"old","offset":0}`)), &stale) != nil || len(stale.Nodes) != 0 || stale.Version != "round" {
		t.Fatal("stale page must return current summary")
	}
}
