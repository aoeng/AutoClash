package main

import (
	"encoding/binary"
	"io"
	"net"
	"slices"
	"testing"
	"time"

	"autoclash/apps/desktop/internal/core"
)

func TestUDPShortlistPrioritiesAndBudget(t *testing.T) {
	nodes := map[string]core.Outbound{
		"off":      {Fields: map[string]any{"type": "ss", "server": "a", "udp": false}},
		"alias":    {Fields: map[string]any{"type": "trojan", "server": "a", "udp": true}},
		"same":     {Fields: map[string]any{"type": "vless", "server": "b", "udp": true}},
		"distinct": {Fields: map[string]any{"type": "vmess", "server": "c", "udp": true}},
		"implicit": {Fields: map[string]any{"type": "hysteria2", "server": "d"}},
		"current":  {Fields: map[string]any{"type": "vless", "server": "a", "udp": true}},
	}
	ranked := []string{"off", "alias", "same", "distinct", "distinct", "implicit", "current"}
	before := slices.Clone(ranked)
	active := map[string]bool{"off": true, "current": true}
	want := []string{"current", "distinct", "implicit", "same", "alias"}
	for _, limit := range []int{-1, 0, 1, 3, 4, len(ranked)} {
		got := udpShortlist(ranked, nodes, active, limit)
		if !slices.Equal(got, want[:min(max(limit, 0), len(want))]) {
			t.Fatalf("unexpected UDP order for budget %d: %v", limit, got)
		}
	}
	if !slices.Equal(ranked, before) {
		t.Fatal("UDP selection changed the HTTPS ranking")
	}
	if got := udpShortlist(ranked, nodes, nil, 2); !slices.Equal(got, []string{"alias", "same"}) {
		t.Fatalf("without an active route, distinct candidates should retain rank: %v", got)
	}
	if got := udpShortlist([]string{"off", "off"}, nodes, active, 6); len(got) != 0 {
		t.Fatal("an explicitly TCP-only node occupied the UDP budget")
	}
}

func bindingReplyForTest(request []byte, attributes ...[]byte) []byte {
	reply := slices.Clone(request)
	binary.BigEndian.PutUint16(reply, 0x0101)
	for _, attribute := range attributes {
		reply = append(reply, attribute...)
	}
	binary.BigEndian.PutUint16(reply[2:], uint16(len(reply)-20))
	return reply
}

func TestValidSTUNResponseFramingAndIdentity(t *testing.T) {
	request := []byte{0, 1, 0, 0, 0x21, 0x12, 0xa4, 0x42, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12}
	xorIPv4 := []byte{0, 0x20, 0, 8, 0, 1, 0x71, 0x60, 0xe1, 0x12, 0xa6, 0x43}
	mappedIPv6 := []byte{0, 1, 0, 20, 0, 2, 0x50, 0x72, 0x20, 1, 0x0d, 0xb8, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 1}
	software := []byte{0x80, 0x22, 0, 3, 'a', 'b', 'c', 0}
	valid := bindingReplyForTest(request, xorIPv4)
	for _, payload := range [][]byte{valid, bindingReplyForTest(request, software, mappedIPv6)} {
		if !validSTUNResponse(payload, request) {
			t.Fatal("well-formed binding response rejected")
		}
	}
	for _, offset := range []int{1, 3, 4, 8, 19, 23, 25} {
		payload := slices.Clone(valid)
		payload[offset] ^= 1
		if validSTUNResponse(payload, request) {
			t.Fatalf("corruption at byte %d was accepted", offset)
		}
	}
	wrongFamily := slices.Clone(xorIPv4)
	wrongFamily[5] = 2
	for name, payload := range map[string][]byte{
		"short header":      valid[:19],
		"missing address":   bindingReplyForTest(request, software),
		"wrong family size": bindingReplyForTest(request, wrongFamily),
		"empty address":     bindingReplyForTest(request, []byte{0, 1, 0, 0}),
		"short attribute":   bindingReplyForTest(request, xorIPv4, []byte{0, 1, 0}),
		"oversize length":   bindingReplyForTest(request, xorIPv4, []byte{0, 1, 255, 255}),
		"missing padding":   bindingReplyForTest(request, xorIPv4, software[:7]),
	} {
		if validSTUNResponse(payload, request) {
			t.Errorf("accepted malformed STUN response: %s", name)
		}
	}
	if validSTUNResponse(valid, request[:19]) {
		t.Fatal("a truncated request matched a response")
	}
}

// Each in-memory exchange returns a valid reply from the wrong port, a
// previous transaction's reply and finally the current reply. No socket is used.
type scriptedSTUNConn struct {
	net.Conn
	packets [][]byte
}

func (c *scriptedSTUNConn) SetDeadline(time.Time) error { return nil }
func (c *scriptedSTUNConn) Close() error                { return nil }

func (c *scriptedSTUNConn) Write(packet []byte) (int, error) {
	if len(packet) < 22 {
		return 0, io.ErrShortWrite
	}
	start := len(packet) - 20
	reply := bindingReplyForTest(packet[start:], []byte{0, 1, 0, 8, 0, 1, 0x50, 0x72, 192, 0, 2, 1})
	valid := slices.Concat(packet[:start], reply)
	wrongPort, stale := slices.Clone(valid), slices.Clone(valid)
	wrongPort[start-1] ^= 1
	stale[start+8] ^= 1
	c.packets = [][]byte{wrongPort, stale, valid}
	return len(packet), nil
}

func (c *scriptedSTUNConn) Read(buf []byte) (int, error) {
	if len(c.packets) == 0 {
		return 0, io.EOF
	}
	n := copy(buf, c.packets[0])
	c.packets = c.packets[1:]
	return n, nil
}

func TestExchangeSTUNDiscardsUnrelatedReplies(t *testing.T) {
	const port = 3478
	for _, header := range [][]byte{
		{0, 0, 0, 1, 192, 0, 2, 1},
		{0, 0, 0, 3, 4, 't', 'e', 's', 't'},
		append([]byte{0, 0, 0, 4}, make([]byte, 16)...),
	} {
		header = binary.BigEndian.AppendUint16(header, port)
		var trace stunTrace
		result := exchangeSTUN(t.Context(), &scriptedSTUNConn{}, header, port, time.Second, &trace)
		if result.Received != stunProbeSamples || trace.invalid != 2*stunProbeSamples ||
			trace.packets != 3*stunProbeSamples || trace.sent != stunProbeSamples {
			t.Fatalf("unexpected reply accounting for SOCKS address type %d: %+v", header[3], trace)
		}
	}
}
