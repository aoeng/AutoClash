package main

import (
	"bytes"
	"context"
	"encoding/binary"
	"io"
	"net"
	"net/netip"
	"os"
	"testing"
	"time"

	"autoclash/apps/desktop/internal/core"
	"autoclash/apps/desktop/internal/routing"
)

// Terminate SOCKS5 UDP associations locally. The responder never forwards
// a datagram and ignores any destination other than its synthetic fixture.
func socksUDPResponder(t *testing.T, respond func([]byte) []byte) int {
	t.Helper()
	tcp, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = tcp.Close() })
	udp, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = udp.Close() })
	go func() {
		for {
			conn, err := tcp.Accept()
			if err != nil {
				return
			}
			go func() {
				defer conn.Close()
				_ = conn.SetDeadline(time.Now().Add(20 * time.Second))
				var b [256]byte
				if _, err := io.ReadFull(conn, b[:2]); err != nil || b[0] != 5 {
					return
				}
				if _, err := io.ReadFull(conn, b[:int(b[1])]); err != nil {
					return
				}
				_, _ = conn.Write([]byte{5, 0})
				if _, err := io.ReadFull(conn, b[:4]); err != nil || b[0] != 5 || b[1] != 3 {
					return
				}
				length := map[byte]int{1: 6, 4: 18}[b[3]]
				if length == 0 {
					return
				}
				if _, err := io.ReadFull(conn, b[:length]); err != nil {
					return
				}
				reply := []byte{5, 0, 0, 1, 127, 0, 0, 1, 0, 0}
				binary.BigEndian.PutUint16(reply[8:], uint16(udp.LocalAddr().(*net.UDPAddr).Port))
				_, _ = conn.Write(reply)
				_, _ = io.Copy(io.Discard, conn)
			}()
		}
	}()
	go func() {
		var b [1500]byte
		for {
			n, from, err := udp.ReadFromUDP(b[:])
			if err != nil {
				return
			}
			if reply := respond(b[:n]); len(reply) > 0 {
				_, _ = udp.WriteToUDP(reply, from)
			}
		}
	}()
	return tcp.Addr().(*net.TCPAddr).Port
}

func gameResponder(t *testing.T) (int, []byte) {
	t.Helper()
	target := []byte{0, 0, 0, 1, 198, 51, 100, 17, 0x69, 0x87}
	port := socksUDPResponder(t, func(b []byte) []byte {
		if len(b) != len(target)+96 || !bytes.Equal(b[:len(target)], target) {
			return nil
		}
		seq := b[len(target)]
		switch {
		case seq == 5 || seq == 10 || seq == 11 || seq == 12:
			return nil
		case seq >= 1 && seq <= 10:
			time.Sleep(time.Duration(40+40*(seq%2)) * time.Millisecond)
		}
		b[len(b)-1] = 0x7e
		return b
	})
	return port, target
}

func TestGameUDPWeakLink(t *testing.T) {
	binaryPath := os.Getenv("AUTOCLASH_SMOKE_ENGINE")
	if binaryPath == "" {
		t.Skip("requires packaged Mihomo")
	}
	port, target := gameResponder(t)
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	engine, err := core.Launch(ctx, binaryPath, t.TempDir(), core.Config{
		SelectorName: groupName,
		Grouped:      true,
		Rules: []routing.Rule{{
			Kind: routing.KindCIDR, Prefix: netip.MustParsePrefix("198.51.100.17/32"), Group: routing.GroupGame,
		}},
		Outbounds: []core.Outbound{{Name: "fixture", Fields: map[string]any{
			"type": "socks5", "server": "127.0.0.1", "port": port, "udp": true,
		}}},
		GroupMembers: map[routing.Group][]string{routing.GroupGame: {"fixture"}},
	})
	if err != nil {
		t.Fatal("cannot start the packaged engine")
	}
	defer engine.Close()
	selector := core.SelectorName(routing.GroupGame, groupName)
	if err := engine.Client.SelectProxy(ctx, selector, "fixture"); err != nil {
		t.Fatal("game selector not available")
	}
	conn, err := net.Dial("udp4", engine.Proxy)
	if err != nil {
		t.Fatal("cannot open mixed UDP port")
	}
	defer conn.Close()
	// One flow, normal packet, 20% loss with jitter, outage, then recovery.
	var received, total, jitter, previous int64
	for seq := byte(0); seq <= 14; seq++ {
		body := bytes.Repeat([]byte{seq}, 96)
		start := time.Now()
		timeout := 500 * time.Millisecond
		if seq == 0 {
			timeout = 2 * time.Second
		}
		_ = conn.SetDeadline(start.Add(timeout))
		if _, err := conn.Write(append(bytes.Clone(target), body...)); err != nil {
			t.Fatal("game write failed")
		}
		var buffer [1500]byte
		n, err := conn.Read(buffer[:])
		if seq == 5 || seq == 10 || seq == 11 || seq == 12 {
			if !os.IsTimeout(err) {
				t.Fatal("simulated loss must expire without a reply")
			}
			continue
		}
		body[len(body)-1] = 0x7e
		if err != nil || !bytes.Equal(socksPayload(buffer[:n]), body) {
			t.Fatalf("missing or stale game response at sequence %d", seq)
		}
		rtt := time.Since(start).Milliseconds()
		if seq >= 1 && seq <= 10 {
			if rtt < 35 {
				t.Fatal("packet bypassed delay fixture")
			}
			if received > 0 {
				jitter += max(rtt-previous, previous-rtt)
			}
			received++
			previous, total = rtt, total+rtt
		}
	}
	if received != 8 {
		t.Fatal("unexpected packet-loss distribution")
	}
	t.Logf("metric game_weak_rtt_ms %d", total/received)
	t.Logf("metric game_weak_jitter_ms %d", jitter/(received-1))
	t.Logf("metric game_weak_loss_pct %d", (10-received)*10)
}
