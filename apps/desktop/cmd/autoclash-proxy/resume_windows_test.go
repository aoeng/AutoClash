package main

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"os"
	"sync/atomic"
	"testing"
	"time"

	"autoclash/apps/desktop/internal/core"
	"autoclash/apps/desktop/internal/probe"
	"autoclash/apps/desktop/internal/selection"
)

func TestWakeInvalidatesPendingMeasurements(t *testing.T) {
	now := time.Now()
	src := source{ID: "one"}
	a := newAdaptive(command{Sources: []source{src}, round: "before"}, nil, nil, "a", nil, groupPlan{}, now)
	current := state{Grouped: true, Tunnel: true, Groups: []groupState{{}}}
	if !a.canResume(current, "a", now) || a.canResume(current, "b", now) || a.canResume(current, "", now) {
		t.Fatal("invalid uplink accepted")
	}
	current.Groups[0].Node = &selection.Candidate{ID: "stale"}
	if a.canResume(current, "a", now) {
		t.Fatal("unverified outlet accepted")
	}
	current.Groups[0].Node = nil
	a.forcedRunning = true
	if a.canResume(current, "a", now) {
		t.Fatal("manual sweep should use normal recovery")
	}
	a.forcedRunning = false
	scan, cancel := context.WithCancel(t.Context())
	defer cancel()
	a.cancel = cancel
	a.ready = make(chan backgroundResult, 1)
	srcCtx, stop := context.WithCancel(t.Context())
	defer stop()
	job := &sourceJob{src: src, cancel: stop}
	a.pool.running = map[string]*sourceJob{src.ID: job}
	a.restartAfterWake(current.Groups, now)
	if a.round == "" || a.round == "before" || scan.Err() == nil || srcCtx.Err() == nil || a.ready != nil || a.pool.accept(sourceResult{job: job}) {
		t.Fatal("pre-wake work survived the new round")
	}
}

// Inject the same power notification that the SCM forwards. This exercises
// the real controller, Wintun and fake DNS on a disposable host, not sleep.
func TestHostedSameUplinkWake(t *testing.T) {
	binary := os.Getenv("AUTOCLASH_SMOKE_ENGINE")
	if binary == "" || os.Getenv("AUTOCLASH_SMOKE_TUN") != "1" || os.Getenv("GITHUB_ACTIONS") != "true" ||
		os.Getenv("AUTOCLASH_RUNNER") != "github-hosted" || os.Getenv("GITHUB_REPOSITORY") != "aoeng/AutoClash" {
		t.Skip("requires disposable GitHub-hosted tunnel test")
	}
	if core.TunnelReady() {
		t.Fatal("existing route")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	wake := make(chan struct{}, 1)
	var power atomic.Uint64
	ctx = context.WithValue(ctx, powerKey{}, &power)
	ctx = context.WithValue(ctx, wakeKey{}, (<-chan struct{})(wake))
	ctx, release := core.WithTunnelStandby(ctx, func() (string, uint64) { return networkID(), power.Load() })
	defer release()
	commands := make(chan command, 1)
	reader, writer := io.Pipe()
	stopRead := context.AfterFunc(ctx, func() { _ = reader.Close() })
	defer stopRead()
	done := make(chan struct{})
	dir := t.TempDir()
	go func() {
		defer close(done)
		defer writer.Close()
		serve(ctx, commands, json.NewEncoder(writer), dir, binary, probe.NewHistory(20), nil, true)
	}()
	defer func() { cancel(); _ = reader.Close(); <-done }()
	decoder := json.NewDecoder(reader)
	read := func(want string) state {
		t.Helper()
		var next state
		if decoder.Decode(&next) != nil || next.State != want {
			t.Fatalf("expected %s state", want)
		}
		return next
	}
	read("stopped")
	commands <- command{Action: "start", QuickStart: true}
	read("connecting")
	if !read("direct").Tunnel {
		t.Fatal("tunnel not active")
	}
	nic, err := net.InterfaceByName(core.WindowsTunnelDevice)
	if err != nil {
		t.Fatal("missing adapter")
	}
	start := time.Now()
	power.Add(1)
	wake <- struct{}{}
	resumed := read("direct")
	elapsed := time.Since(start)
	after, err := net.InterfaceByName(core.WindowsTunnelDevice)
	if !resumed.Tunnel || resumed.TunnelStartup != nil || err != nil || nic.Index != after.Index || !core.TunnelReady() {
		t.Fatal("healthy adapter did not survive wake")
	}
	t.Logf("metric tun_same_uplink_wake_ms %d", elapsed.Milliseconds())
	commands <- command{Action: "stop"}
	if read("stopped").Tunnel || core.TunnelReady() {
		t.Fatal("stop left tunnel active")
	}
	if _, err := net.InterfaceByName(core.WindowsTunnelDevice); err == nil {
		t.Fatal("kept stale pre-wake adapter")
	}
}
