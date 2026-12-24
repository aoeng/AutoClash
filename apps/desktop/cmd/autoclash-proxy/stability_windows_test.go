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
	values := []string{"", "a", "b", "b"}
	i := 0
	if !waitForStableUplink(context.Background(), func() string { i++; return values[i-1] }, time.Millisecond, time.Second) || i != 4 {
		t.Fatal("route was not stable")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if waitForStableUplink(ctx, func() string { return "a" }, time.Millisecond, time.Second) {
		t.Fatal("ignored stop")
	}
	if waitForStableUplink(context.Background(), func() string { return "" }, time.Millisecond, 5*time.Millisecond) {
		t.Fatal("empty route accepted")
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
