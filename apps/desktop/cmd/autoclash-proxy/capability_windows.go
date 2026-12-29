package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/binary"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"slices"
	"sort"
	"sync/atomic"
	"time"

	"autoclash/apps/desktop/internal/core"
	"autoclash/apps/desktop/internal/session"
)

const downloadProbeBytes = 512 << 10
const stunProbeSamples = 3

type capabilities struct {
	UDP      *udpMeasurement `json:"udp,omitempty"`
	Download *int64          `json:"download_bps,omitempty"`
}

type udpMeasurement struct {
	Received int   `json:"received"`
	Latency  int64 `json:"latency_ms"`
	Jitter   int64 `json:"jitter_ms"`
}

type capabilitySchedule struct {
	active    map[string]bool
	health    map[string]healthSample
	heavy     *atomic.Bool
	outbounds map[string]core.Outbound
}

// Keep the active route first. Spend the rest of the finite UDP budget
// on different protocols and pinned servers before testing more aliases.
func udpShortlist(ranked []string, nodes map[string]core.Outbound, active map[string]bool, limit int) []string {
	seen, servers, protocols := map[string]bool{}, map[string]bool{}, map[string]bool{}
	var ids []string
	for pass := 0; pass < 4; pass++ {
		for _, id := range ranked {
			if len(ids) >= limit {
				return ids
			}
			if seen[id] {
				continue
			}
			n, found := nodes[id]
			if nodes != nil && !found {
				continue
			}
			if allowed, ok := n.Fields["udp"].(bool); ok && !allowed {
				continue
			}
			protocol, _ := n.Fields["type"].(string)
			host, _ := n.Fields["server"].(string)
			switch pass {
			case 0:
				if !active[id] {
					continue
				}
			case 1:
				if servers[host] || protocols[protocol] {
					continue
				}
			case 2:
				if servers[host] {
					continue
				}
			}
			seen[id], servers[host], protocols[protocol] = true, true, true
			ids = append(ids, id)
		}
	}
	return ids
}

func measureCapabilities(ctx context.Context, engine *core.Process, outcome session.Outcome, heavy bool, emit func(measurement), schedules ...capabilitySchedule) map[string]capabilities {
	candidates := slices.Clone(outcome.Candidates)
	var schedule capabilitySchedule
	if len(schedules) != 0 {
		schedule = schedules[0]
	}
	sort.SliceStable(candidates, func(i, j int) bool {
		a, b := candidates[i], candidates[j]
		if schedule.active[a.ID] != schedule.active[b.ID] {
			return schedule.active[a.ID]
		}
		return a.LatencyMillis < b.LatencyMillis
	})
	results := make(map[string]capabilities)
	var verified []string
	for _, candidate := range candidates {
		if candidate.ProbeSucceeded {
			verified = append(verified, candidate.ID)
		}
	}
	ids := udpShortlist(verified, schedule.outbounds, schedule.active, 6)
	for index, id := range ids {
		if ctx.Err() != nil {
			break
		}
		emit(measurement{Stage: "udp", Completed: int64(index), Total: len(ids)})
		probeCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
		if engine.Client.SelectUDP(probeCtx, groupName, id) {
			udp := measureSTUN(probeCtx, engine)
			results[id] = capabilities{UDP: udp}
		}
		cancel()
	}
	if heavy {
		downloadIDs := verified
		sort.SliceStable(downloadIDs, func(i, j int) bool {
			left, right := schedule.health[downloadIDs[i]].check, schedule.health[downloadIDs[j]].check
			var a, b time.Time
			if left != nil {
				a = left.DownloadAt
			}
			if right != nil {
				b = right.DownloadAt
			}
			return a.Before(b)
		})
		downloadIDs = downloadIDs[:min(3, len(downloadIDs))]
		for index, id := range downloadIDs {
			if ctx.Err() != nil || schedule.heavy != nil && !schedule.heavy.Load() {
				break
			}
			emit(measurement{Stage: "download", Completed: int64(index), Total: len(downloadIDs)})
			probeCtx, cancel := context.WithTimeout(ctx, 6*time.Second)
			var monitorDone chan struct{}
			if schedule.heavy != nil {
				monitorDone = make(chan struct{})
				go func() {
					defer close(monitorDone)
					ticker := time.NewTicker(200 * time.Millisecond)
					defer ticker.Stop()
					for {
						select {
						case <-probeCtx.Done():
							return
						case <-ticker.C:
							if !schedule.heavy.Load() {
								cancel()
								return
							}
						}
					}
				}()
			}
			if engine.Client.SelectProxy(probeCtx, groupName, id) == nil {
				result := results[id]
				rate := measureDownload(probeCtx, engine)
				if schedule.heavy == nil || schedule.heavy.Load() {
					result.Download = rate
					results[id] = result
				}
			}
			cancel()
			if monitorDone != nil {
				<-monitorDone
			}
		}
	}
	return results
}

func measureDownload(ctx context.Context, engine *core.Process) *int64 {
	proxyURL := &url.URL{Scheme: "http", Host: engine.Proxy, User: url.UserPassword("probe", engine.ProbeKey)}
	transport := &http.Transport{Proxy: http.ProxyURL(proxyURL), DisableCompression: true, DisableKeepAlives: true}
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://speed.cloudflare.com/__down?bytes=524288", nil)
	if err != nil {
		return nil
	}
	started := time.Now()
	response, err := client.Do(request)
	if err != nil {
		zero := int64(0)
		return &zero
	}
	defer response.Body.Close()
	rate := int64(0)
	if response.StatusCode == http.StatusOK {
		if n, err := io.CopyN(io.Discard, response.Body, downloadProbeBytes); err == nil {
			rate = int64(float64(n) / max(time.Since(started).Seconds(), 0.001))
		}
	}
	return &rate
}

const stunHost = "stun.cloudflare.com"
const stunPort = 3478
const stunTimeout = 650 * time.Millisecond

type stunTrace struct {
	associated, opened, sent, packets, invalid, readErrors, timeouts int
}

func measureSTUN(ctx context.Context, engine *core.Process) *udpMeasurement {
	return measureSTUNAt(ctx, engine, stunHost, stunPort, stunTimeout)
}

func measureSTUNAt(ctx context.Context, engine *core.Process, host string, port uint16, timeout time.Duration) *udpMeasurement {
	result, _ := probeSTUN(ctx, engine, host, port, timeout)
	return result
}

// The relay accepts both SOCKS domain and literal-address destinations.
// Keep control and data sockets paired and scoped to a single selector.
func probeSTUN(ctx context.Context, engine *core.Process, host string, port uint16, timeout time.Duration) (*udpMeasurement, stunTrace) {
	var trace stunTrace
	relay, control, err := openProbeUDP(ctx, engine)
	if err != nil {
		return &udpMeasurement{}, trace
	}
	trace.associated = 1
	defer control.Close()
	conn, err := (&net.Dialer{}).DialContext(ctx, "udp4", relay)
	if err != nil {
		return &udpMeasurement{}, trace
	}
	defer conn.Close()
	header := []byte{0, 0, 0}
	if addr, err := netip.ParseAddr(host); err == nil && addr.Is4() {
		header = append(header, 1)
		header = append(header, addr.AsSlice()...)
	} else {
		if len(host) == 0 || len(host) > 255 {
			return &udpMeasurement{}, trace
		}
		header = append(header, 3, byte(len(host)))
		header = append(header, host...)
	}
	header = binary.BigEndian.AppendUint16(header, port)
	result := exchangeSTUN(ctx, conn, header, port, timeout, &trace)
	return result, trace
}

func exchangeSTUN(ctx context.Context, conn net.Conn, header []byte, port uint16, timeout time.Duration, trace *stunTrace) *udpMeasurement {
	result := &udpMeasurement{}
	trace.opened = 1
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()
	var previous, jitterSum, latencySum int64
	var buffer [1500]byte
	for range stunProbeSamples {
		if ctx.Err() != nil {
			break
		}
		request := make([]byte, 20)
		binary.BigEndian.PutUint16(request, 1)
		binary.BigEndian.PutUint32(request[4:], 0x2112a442)
		if _, err := rand.Read(request[8:]); err != nil {
			break
		}
		started := time.Now()
		deadline := started.Add(timeout)
		if limit, ok := ctx.Deadline(); ok && limit.Before(deadline) {
			deadline = limit
		}
		if conn.SetDeadline(deadline) != nil {
			break
		}
		if _, err := conn.Write(append(append([]byte(nil), header...), request...)); err != nil {
			break
		}
		trace.sent++
		for {
			n, err := conn.Read(buffer[:])
			if err != nil {
				if ne, ok := err.(net.Error); ok && ne.Timeout() {
					trace.timeouts++
				} else {
					trace.readErrors++
				}
				break
			}
			trace.packets++
			payload := buffer[:n]
			if len(header) > 0 {
				payload = socksPayload(payload)
				start := n - len(payload)
				if payload == nil || start < 2 || binary.BigEndian.Uint16(buffer[start-2:start]) != port {
					trace.invalid++
					continue
				}
			}
			if !validSTUNResponse(payload, request) {
				trace.invalid++
				continue
			}
			latency := time.Since(started).Milliseconds()
			if result.Received > 0 {
				jitterSum += max(latency-previous, previous-latency)
			}
			previous, latencySum = latency, latencySum+latency
			result.Received++
			break
		}
	}
	if result.Received > 0 {
		result.Latency = latencySum / int64(result.Received)
	}
	if result.Received > 1 {
		result.Jitter = jitterSum / int64(result.Received-1)
	}
	return result
}

func validSTUNResponse(payload, request []byte) bool {
	if len(request) != 20 || len(payload) < 20 || binary.BigEndian.Uint16(payload) != 0x0101 ||
		int(binary.BigEndian.Uint16(payload[2:])) != len(payload)-20 || !bytes.Equal(payload[4:20], request[4:]) {
		return false
	}
	mapped := false
	for data := payload[20:]; len(data) > 0; {
		if len(data) < 4 {
			return false
		}
		kind, n := binary.BigEndian.Uint16(data), int(binary.BigEndian.Uint16(data[2:]))
		end := 4 + ((n + 3) &^ 3)
		if end > len(data) {
			return false
		}
		if kind == 0x0020 || kind == 1 {
			if !(n == 8 && data[5] == 1 || n == 20 && data[5] == 2) {
				return false
			}
			mapped = true
		}
		data = data[end:]
	}
	return mapped
}

func socksPayload(packet []byte) []byte {
	if len(packet) < 4 || packet[0] != 0 || packet[1] != 0 || packet[2] != 0 {
		return nil
	}
	var addressBytes int
	switch packet[3] {
	case 1:
		addressBytes = 4
	case 4:
		addressBytes = 16
	case 3:
		if len(packet) < 5 || packet[4] == 0 {
			return nil
		}
		addressBytes = int(packet[4]) + 1
	default:
		return nil
	}
	offset := 4 + addressBytes + 2
	if len(packet) < offset {
		return nil
	}
	return packet[offset:]
}

func openProbeUDP(ctx context.Context, engine *core.Process) (string, net.Conn, error) {
	conn, err := (&net.Dialer{}).DialContext(ctx, "tcp4", engine.Proxy)
	if err != nil {
		return "", nil, err
	}
	ok := false
	defer func() {
		if !ok {
			_ = conn.Close()
		}
	}()
	deadline, hasDeadline := ctx.Deadline()
	if hasDeadline {
		_ = conn.SetDeadline(deadline)
	}
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()
	exchange := func(request []byte, reply []byte) error {
		if _, err := conn.Write(request); err != nil {
			return err
		}
		_, err := io.ReadFull(conn, reply)
		return err
	}
	var reply [4]byte
	if err := exchange([]byte{5, 1, 2}, reply[:2]); err != nil || reply[0] != 5 || reply[1] != 2 {
		return "", nil, io.ErrUnexpectedEOF
	}
	login := append([]byte{1, 5, 'p', 'r', 'o', 'b', 'e', byte(len(engine.ProbeKey))}, engine.ProbeKey...)
	if err := exchange(login, reply[:2]); err != nil || reply[0] != 1 || reply[1] != 0 {
		return "", nil, io.ErrUnexpectedEOF
	}
	if err := exchange([]byte{5, 3, 0, 1, 0, 0, 0, 0, 0, 0}, reply[:]); err != nil || reply != [4]byte{5, 0, 0, 1} {
		return "", nil, io.ErrUnexpectedEOF
	}
	var address [6]byte
	if _, err := io.ReadFull(conn, address[:]); err != nil {
		return "", nil, err
	}
	ip := net.IP(address[:4])
	port := binary.BigEndian.Uint16(address[4:])
	if port == 0 || (!ip.IsLoopback() && !ip.IsUnspecified()) {
		return "", nil, io.ErrUnexpectedEOF
	}
	ok = true
	return (&net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: int(port)}).String(), conn, nil
}
