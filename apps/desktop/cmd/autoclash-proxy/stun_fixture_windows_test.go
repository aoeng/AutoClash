package main

import (
	"bytes"
	"context"
	"encoding/binary"
	"os"
	"sync/atomic"
	"testing"
	"time"

	"autoclash/apps/desktop/internal/core"
)

// Test the real authenticated mixed listener and route selection independently
// of remote UDP service availability. This fixture cannot relay public traffic.
func TestProbeSTUNControl(t *testing.T) {
	binaryPath := os.Getenv("AUTOCLASH_SMOKE_ENGINE")
	if binaryPath == "" || os.Getenv("GITHUB_ACTIONS") != "true" ||
		os.Getenv("AUTOCLASH_RUNNER") != "github-hosted" || os.Getenv("GITHUB_REPOSITORY") != "aoeng/AutoClash" {
		t.Skip("requires the isolated hosted Windows integration runner")
	}

	const host = "198.51.100.17"
	const port = 3478
	const cookie = 0x2112a442
	target := []byte{0, 0, 0, 1, 198, 51, 100, 17, port >> 8, port & 255}
	var received atomic.Int32
	var stale atomic.Bool
	localPort := socksUDPResponder(t, func(b []byte) []byte {
		if !bytes.HasPrefix(b, target) {
			return nil
		}
		request := b[len(target):]
		if len(request) != 20 || binary.BigEndian.Uint16(request) != 1 ||
			binary.BigEndian.Uint16(request[2:]) != 0 || binary.BigEndian.Uint32(request[4:]) != cookie {
			return nil
		}
		received.Add(1)
		// Binding success with XOR-MAPPED-ADDRESS 192.0.2.1:45678.
		reply := make([]byte, len(target)+32)
		copy(reply, b)
		payload := reply[len(target):]
		binary.BigEndian.PutUint16(payload, 0x0101)
		binary.BigEndian.PutUint16(payload[2:], 12)
		if stale.Load() {
			payload[8] ^= 0x01
		}
		binary.BigEndian.PutUint16(payload[20:], 0x0020)
		binary.BigEndian.PutUint16(payload[22:], 8)
		payload[25] = 1
		binary.BigEndian.PutUint16(payload[26:], 45678^(cookie>>16))
		binary.BigEndian.PutUint32(payload[28:], 0xc0000201^cookie)
		return reply
	})
	node := func(id string, udp bool) core.Outbound {
		return core.Outbound{Name: id, Fields: map[string]any{
			"type": "socks5", "server": "127.0.0.1", "port": localPort, "udp": udp,
		}}
	}
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	engine, err := core.Launch(ctx, binaryPath, t.TempDir(), core.Config{
		ProbeOnly: true, SelectorName: groupName,
		Outbounds: []core.Outbound{node("udp-fixture", true), node("tcp-only", false)},
	})
	if err != nil {
		t.Fatal("could not start the packaged probe engine")
	}
	defer engine.Close()
	if engine.ProbeKey == "" || engine.Proxy == "" {
		t.Fatal("probe endpoint not configured")
	}
	if engine.Client.SelectUDP(ctx, groupName, "tcp-only") {
		t.Fatal("TCP-only outbound admitted for UDP testing")
	}
	if !engine.Client.SelectUDP(ctx, groupName, "udp-fixture") {
		t.Fatal("could not select the UDP fixture")
	}
	if selected, err := engine.Client.SelectedProxy(ctx, groupName); err != nil || selected != "udp-fixture" {
		t.Fatal("incorrect active selector")
	}
	auth, stop := context.WithTimeout(ctx, 2*time.Second)
	_, conn, err := openProbeUDP(auth, &core.Process{Proxy: engine.Proxy, ProbeKey: "invalid"})
	stop()
	if err == nil {
		conn.Close()
		t.Fatal("mixed listener accepted invalid probe authentication")
	}
	valid := measureSTUNAt(ctx, engine, host, port, time.Second)
	if valid == nil || valid.Received != stunProbeSamples || int(received.Load()) != stunProbeSamples {
		t.Fatalf("authenticated STUN control failed, requests received %d", received.Load())
	}
	stale.Store(true)
	invalid := measureSTUNAt(ctx, engine, host, port, 250*time.Millisecond)
	if invalid == nil || invalid.Received != 0 || int(received.Load()) != 2*stunProbeSamples || ctx.Err() != nil {
		t.Fatalf("transaction validation failed, requests received %d", received.Load())
	}
	t.Logf("metric stun_control_replies %d", valid.Received)
	t.Logf("metric stun_stale_accepted %d", invalid.Received)
}
