package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/binary"
	"io"
	"net"
	"net/http"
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
	active map[string]bool
	health map[string]healthSample
	heavy  *atomic.Bool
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
	var ids []string
	for _, candidate := range candidates {
		if candidate.ProbeSucceeded && len(ids) < 6 {
			ids = append(ids, candidate.ID)
		}
	}
	for index, id := range ids {
		if ctx.Err() != nil {
			break
		}
		emit(measurement{Stage: "udp", Completed: int64(index), Total: len(ids)})
		probeCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
		if engine.Client.SelectProxy(probeCtx, groupName, id) == nil {
			udp := measureSTUN(probeCtx, engine)
			results[id] = capabilities{UDP: udp}
		}
		cancel()
	}
	if heavy {
		var downloadIDs []string
		for _, candidate := range candidates {
			if candidate.ProbeSucceeded {
				downloadIDs = append(downloadIDs, candidate.ID)
			}
		}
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

func measureSTUN(ctx context.Context, engine *core.Process) *udpMeasurement {
	result := &udpMeasurement{}
	relay, control, err := openProbeUDP(ctx, engine)
	if err != nil {
		return result
	}
	defer control.Close()
	conn, err := (&net.Dialer{}).DialContext(ctx, "udp4", relay)
	if err != nil {
		return result
	}
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()
	const destination = "stun.cloudflare.com"
	header := append([]byte{0, 0, 0, 3, byte(len(destination))}, destination...)
	header = append(header, 0x0d, 0x96)
	var previous, jitterSum, latencySum int64
	var buffer [1500]byte
	for range stunProbeSamples {
		request := make([]byte, 20)
		binary.BigEndian.PutUint16(request, 1)
		binary.BigEndian.PutUint32(request[4:], 0x2112a442)
		_, _ = rand.Read(request[8:])
		_ = conn.SetDeadline(time.Now().Add(650 * time.Millisecond))
		started := time.Now()
		if _, err := conn.Write(append(append([]byte(nil), header...), request...)); err != nil {
			break
		}
		for {
			n, err := conn.Read(buffer[:])
			if err != nil {
				break
			}
			payload := socksPayload(buffer[:n])
			if len(payload) < 20 || binary.BigEndian.Uint16(payload) != 0x0101 || !bytes.Equal(payload[4:20], request[4:20]) {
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
		if len(packet) < 5 {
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
