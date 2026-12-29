package main

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"autoclash/apps/desktop/internal/routing"
)

func TestServiceHandshakeBeforeCommands(t *testing.T) {
	commands := make(chan command)
	close(commands)
	var output bytes.Buffer
	serve(context.Background(), commands, json.NewEncoder(&output), "", "", nil, nil, true)
	if got := readGreeting(&output); got.Status != "ready" || got.Version != serviceBuild {
		t.Fatalf("unexpected greeting: %+v", got)
	}
	for _, tc := range []struct {
		name   string
		change func(*serviceInfo)
	}{
		{"protocol", func(s *serviceInfo) { s.Protocol-- }},
		{"engine", func(s *serviceInfo) { s.Engine = "old" }},
		{"build", func(s *serviceInfo) { s.Version = "old" }},
		{"missing feature", func(s *serviceInfo) { s.Features = s.Features[:2] }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := localServiceInfo()
			tc.change(s)
			raw, _ := json.Marshal(state{State: "stopped", Service: s})
			if readGreeting(bytes.NewReader(raw)).Status != "upgrade" {
				t.Fatal("accepted incompatible service")
			}
		})
	}
	if readGreeting(strings.NewReader(`{"state":"stopped"}`)).Status != "upgrade" {
		t.Fatal("legacy service not detected")
	}
	if readGreeting(strings.NewReader(`{"state":"running"}`)).Status != "unavailable" {
		t.Fatal("accepted busy pipe")
	}
}

func TestRuleRollbackRequiresConfirmation(t *testing.T) {
	for _, tc := range []struct {
		first, second, safe bool
		calls               int
	}{{true, false, true, 1}, {false, true, true, 2}, {false, false, false, 2}} {
		calls := 0
		applied, safe := applyWithRollback(nil, []routing.Rule{{}}, func(rules []routing.Rule) bool {
			calls++
			if len(rules) != 2-calls {
				t.Fatal("unexpected order")
			}
			if calls == 1 {
				return tc.first
			}
			return tc.second
		})
		if calls != tc.calls || applied != tc.first || safe != tc.safe {
			t.Fatalf("unexpected rollback outcome for %+v", tc)
		}
	}
}

func TestBridgePreservesRevisionAndRecoverySignals(t *testing.T) {
	var commands, responses bytes.Buffer
	b := &recoveryBridge{}
	b.sendCommands(strings.NewReader("{\"action\":\"rules\",\"revision\":17}\n"), &commands)
	var request command
	if json.NewDecoder(&commands).Decode(&request) != nil || request.Revision != 17 {
		t.Fatal("lost revision before service")
	}
	var wire bytes.Buffer
	encoder := json.NewEncoder(&wire)
	_ = encoder.Encode(state{State: "direct", Tunnel: true, Grouped: true, RuleAck: &ruleAck{Revision: request.Revision, Applied: true}})
	_ = encoder.Encode(state{State: "failed", Retry: "resume"})
	b.receiveStates(&wire, json.NewEncoder(&responses))
	decoder := json.NewDecoder(&responses)
	var active, failed state
	if decoder.Decode(&active) != nil || active.RuleAck == nil || !active.RuleAck.Applied || active.RuleAck.Revision != request.Revision {
		t.Fatal("dropped rule acknowledgement")
	}
	if decoder.Decode(&failed) != nil || failed.Retry != "resume" {
		t.Fatal("dropped recovery reason")
	}
}

func TestUplinkIgnoresUnrelatedAdapters(t *testing.T) {
	a := uplink{index: 2, metric: 15, gateway: 1, addresses: []string{"192.0.2.1", "192.0.2.2"}, dns: []string{"192.0.2.3"}}
	b := uplink{index: 3, metric: 25, gateway: 2, addresses: []string{"198.51.100.1"}}
	if got := chooseUplink([]uplink{b, {index: 4}, a}); got.identity() != a.identity() {
		t.Fatal("wrong default route")
	}
	original := a.identity()
	a.addresses[0], a.addresses[1] = a.addresses[1], a.addresses[0]
	if a.identity() != original {
		t.Fatal("address order changed network")
	}
	a.gateway++
	if a.identity() == original {
		t.Fatal("gateway change missed")
	}
	b.metric = 1
	if chooseUplink([]uplink{a, b}).identity() != b.identity() {
		t.Fatal("metric switch missed")
	}
	if chooseUplink(nil).identity() != "" {
		t.Fatal("empty network must not match")
	}
}

func TestWaitForStableRouteAndCancel(t *testing.T) {
	a := uplink{index: 1, gateway: 2, addresses: []string{"192.0.2.1"}, dns: []string{"192.0.2.2"}}
	b := a
	b.dns = []string{"192.0.2.3"}
	incomplete := a
	incomplete.gateway = 0
	for _, tc := range []struct {
		name string
		seq  []uplink
		want uplink
	}{
		{"fast", []uplink{a, a, a}, a},
		{"dns-change", []uplink{a, a, b, b}, b},
		{"reconnect", []uplink{{}, a, b, b}, b},
		{"incomplete", []uplink{incomplete, incomplete}, incomplete},
	} {
		t.Run(tc.name, func(t *testing.T) {
			i := 0
			got := waitForStableUplink(t.Context(), func() uplink { i++; return tc.seq[i-1] }, time.Millisecond, 2*time.Millisecond, time.Second)
			if got != tc.want.identity() || i != len(tc.seq) {
				t.Fatal("route was not stable")
			}
		})
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if waitForStableUplink(ctx, func() uplink { t.Fatal("sample after stop"); return a }, time.Millisecond, time.Millisecond, time.Second) != "" {
		t.Fatal("ignored stop")
	}
	if waitForStableUplink(t.Context(), func() uplink { return uplink{} }, time.Millisecond, time.Millisecond, 5*time.Millisecond) != "" {
		t.Fatal("empty route accepted")
	}
	// The fast path cannot be re-armed by two equal samples after a flap.
	i := 0
	got := waitForStableUplink(t.Context(), func() uplink {
		i++
		if i == 1 {
			return a
		}
		return b
	}, time.Millisecond, time.Second, 20*time.Millisecond)
	if got != "" {
		t.Fatal("accepted changed DNS without full quiet period")
	}
}

func TestResumeInvalidatesPreviousSession(t *testing.T) {
	var counter atomic.Uint64
	ctx := context.WithValue(context.Background(), powerKey{}, &counter)
	before := resumeGeneration(ctx)
	for _, event := range []uint32{4, 6, 7, 18, 10} {
		if isResumeEvent(event) {
			counter.Add(1)
		}
	}
	if resumeGeneration(ctx) != before+3 || resumeGeneration(context.Background()) != 0 {
		t.Fatal("unexpected power change")
	}
}
