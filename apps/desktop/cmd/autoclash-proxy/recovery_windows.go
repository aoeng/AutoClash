package main

import (
	"bufio"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"golang.org/x/sys/windows"

	"autoclash/apps/desktop/internal/core"
	"autoclash/apps/desktop/internal/feedquality"
	"autoclash/apps/desktop/internal/routing"
	"autoclash/apps/desktop/internal/session"
	"autoclash/apps/desktop/internal/storage"
	"autoclash/apps/desktop/internal/subscription"
)

const (
	recoveryLimit   = 24 << 20
	reportLimit     = 24 << 20
	commandLimit    = recoveryLimit + (1 << 20)
	responseLimit   = recoveryLimit + reportLimit + (1 << 20)
	recoveryVersion = 1
	recoveryMaxAge  = time.Hour
)

type recoveryNode struct {
	Name      string         `json:"name"`
	SourceIDs []string       `json:"source_ids"`
	Fields    map[string]any `json:"fields"`
	HTTPS     *recoveryHTTPS `json:"https,omitempty"`
	Schedule  *probeSchedule `json:"schedule,omitempty"`
}

type probeSchedule struct {
	Tries   int                 `json:"tries"`
	Next    time.Time           `json:"next"`
	At      time.Time           `json:"at"`
	Failure string              `json:"failure,omitempty"`
	History []measurementSample `json:"history,omitempty"`
}

type sourceSchedule struct {
	Review     feedquality.Review      `json:"quality,omitzero"`
	SourceKey  string                  `json:"source_key,omitempty"`
	Failures   int                     `json:"failures,omitempty"`
	Reason     string                  `json:"reason,omitempty"`
	Updated    time.Time               `json:"updated"`
	Failed     time.Time               `json:"failed"`
	Next       time.Time               `json:"next"`
	Validators subscription.Validators `json:"validators"`
}

type recoveryHTTPS struct {
	UDPAt       time.Time       `json:"udp_at,omitempty"`
	At          time.Time       `json:"at"`
	Latency     int             `json:"latency_ms"`
	SuccessRate float64         `json:"success_rate"`
	UDP         *udpMeasurement `json:"udp,omitempty"`
	DownloadBPS int64           `json:"download_bps,omitempty"`
	DownloadAt  time.Time       `json:"download_at,omitempty"`
}

type recoverySnapshot struct {
	LastSelected map[routing.Group]string  `json:"last_selected,omitempty"`
	Version      int                       `json:"version"`
	FetchedAt    time.Time                 `json:"fetched_at"`
	Network      string                    `json:"network"`
	SourceKey    string                    `json:"source_key"`
	Nodes        []recoveryNode            `json:"nodes"`
	Sources      map[string]sourceSchedule `json:"sources,omitempty"`
}

type recoveryReply struct {
	Request  string            `json:"cache_request"`
	Snapshot *recoverySnapshot `json:"recovery"`
	Report   *measurement      `json:"report,omitempty"`
}

// Key the snapshot on the exact set of enabled source IDs and URLs. Changes
// to a URL invalidate its old nodes even if the display ID is reused.
func recoverySourceKey(sources []source) string {
	enabled := make(map[string]string, len(sources))
	for _, item := range sources {
		if item.ID == "" || item.URL == "" || enabled[item.ID] != "" {
			return ""
		}
		enabled[item.ID] = item.URL
	}
	data, _ := json.Marshal(enabled)
	sum := sha256.Sum256(data)
	clear(data)
	return hex.EncodeToString(sum[:])
}

func (s *recoverySnapshot) matches(network, sources string, now time.Time) bool {
	return s != nil && s.Version == recoveryVersion && network != "" && sources != "" &&
		s.Network == network && s.SourceKey == sources && !s.FetchedAt.After(now) &&
		now.Sub(s.FetchedAt) <= recoveryMaxAge
}

func newRecoveryScanner(input io.Reader) *bufio.Scanner {
	scanner := bufio.NewScanner(input)
	scanner.Buffer(make([]byte, 4096), commandLimit)
	return scanner
}

func newRequestID() string {
	var id [16]byte
	_, _ = rand.Read(id[:])
	return hex.EncodeToString(id[:])
}

func validRecoveryRequest(id string) bool {
	if len(id) != 32 {
		return false
	}
	_, err := hex.DecodeString(id)
	return err == nil
}

type recoveryCandidate struct {
	node   subscription.RuntimeNode
	cached recoveryNode
}

// Both startup paths validate the entire snapshot before any DNS request.
// The quick path only needs inventory rows with a successful, fresh check.
func validateRecovery(ctx context.Context, snapshot *recoverySnapshot, sources []source,
	network string, now time.Time, quick bool) ([]session.SourceNodes, []recoveryCandidate, map[string]map[string]any) {
	if !snapshot.matches(network, recoverySourceKey(sources), now) {
		return nil, nil, nil
	}
	positions := make(map[string]int, len(sources))
	groups := make([]session.SourceNodes, len(sources))
	for index, item := range sources {
		positions[item.ID] = index
		groups[index].SourceID = item.ID
	}
	var candidates []recoveryCandidate
	originals := make(map[string]map[string]any, len(snapshot.Nodes))
	for _, cached := range snapshot.Nodes {
		if ctx.Err() != nil {
			return nil, nil, nil
		}
		node, valid := subscription.RestoreRuntimeNode(cached.Name, cached.Fields)
		if !valid || len(cached.SourceIDs) == 0 || originals[node.Node.Fingerprint] != nil {
			return nil, nil, nil
		}
		originals[node.Node.Fingerprint] = cached.Fields
		checked := cached.HTTPS != nil && freshSample(cached.HTTPS.At, now)
		if quick && cached.Schedule != nil && cached.Schedule.Tries > 0 {
			checked = false
		}
		fresh := false
		for _, id := range cached.SourceIDs {
			index, enabled := positions[id]
			if !enabled {
				return nil, nil, nil
			}
			if quick && !checked || snapshot.Sources != nil && !freshSample(snapshot.Sources[id].Updated, now) {
				continue
			}
			fresh = true
			groups[index].Nodes = append(groups[index].Nodes, node.Node)
		}
		if fresh && (snapshot.Sources == nil || checked) {
			candidates = append(candidates, recoveryCandidate{node, cached})
		}
	}
	return groups, candidates, originals
}

func recoverNodes(ctx context.Context, snapshot *recoverySnapshot, sources []source,
	network string, now time.Time) ([]session.SourceNodes, []core.Outbound, map[string]map[string]any) {
	groups, rows, originals := validateRecovery(ctx, snapshot, sources, network, now, false)
	slices.SortStableFunc(rows, func(a, b recoveryCandidate) int {
		return compareChecks(a.cached.HTTPS, b.cached.HTTPS)
	})
	candidates := make([]subscription.RuntimeNode, len(rows))
	for i, row := range rows {
		candidates[i] = row.node
	}
	outbounds := pinCandidates(ctx, candidates)
	return groups, outbounds, originals
}

func compareChecks(a, b *recoveryHTTPS) int {
	switch {
	case a == nil && b == nil:
		return 0
	case b == nil:
		return -1
	case a == nil:
		return 1
	case a.SuccessRate > b.SuccessRate:
		return -1
	case a.SuccessRate < b.SuccessRate:
		return 1
	case a.Latency < b.Latency:
		return -1
	case a.Latency > b.Latency:
		return 1
	}
	return 0
}

// Keep deterministic ordering even when servers resolve out of order.
func pinCandidates(ctx context.Context, candidates []subscription.RuntimeNode) []core.Outbound {
	results := make([]core.Outbound, len(candidates))
	queue := make(chan int)
	var workers sync.WaitGroup
	for range min(8, len(candidates)) {
		workers.Go(func() {
			for i := range queue {
				node := candidates[i]
				call, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
				if pinServer(call, node) {
					results[i] = core.Outbound{Name: node.Node.Fingerprint, Fields: node.Fields}
				}
				cancel()
			}
		})
	}
send:
	for i := range candidates {
		select {
		case queue <- i:
		case <-ctx.Done():
			break send
		}
	}
	close(queue)
	workers.Wait()
	return slices.DeleteFunc(results, func(out core.Outbound) bool { return out.Name == "" })
}

func makeRecoverySnapshot(network, sourceKey string, fetchedAt time.Time,
	outcome session.Outcome, originals map[string]map[string]any, capabilitySets ...map[string]capabilities) *recoverySnapshot {
	snapshot := &recoverySnapshot{
		Version: recoveryVersion, Network: network, SourceKey: sourceKey, FetchedAt: fetchedAt,
	}
	passed := make(map[string]recoveryHTTPS, len(outcome.Candidates))
	for i, candidate := range outcome.Candidates {
		if candidate.ProbeSucceeded {
			check := recoveryHTTPS{
				At: outcome.Results[i].ProbedAt, Latency: candidate.LatencyMillis, SuccessRate: candidate.RecentSuccessRate,
			}
			if len(capabilitySets) != 0 {
				if measured, ok := capabilitySets[0][candidate.ID]; ok {
					check.UDP = measured.UDP
					if measured.UDP != nil {
						check.UDPAt = time.Now()
					}
					if measured.Download != nil {
						check.DownloadBPS = *measured.Download
						check.DownloadAt = time.Now()
					}
				}
			}
			passed[candidate.ID] = check
		}
	}
	for _, item := range outcome.Aggregated {
		if check, ok := passed[item.Node.Fingerprint]; ok && originals[item.Node.Fingerprint] != nil {
			fields := originals[item.Node.Fingerprint]
			// Check the same representation that the service will recover.
			if !cacheableNode(item.Node.Name, fields) {
				continue
			}
			snapshot.Nodes = append(snapshot.Nodes, recoveryNode{
				Name: item.Node.Name, SourceIDs: item.SourceIDs, Fields: fields, HTTPS: &check,
			})
		}
	}
	return snapshot
}

func cacheableNode(name string, fields map[string]any) bool {
	_, ok := recoveryFingerprint(recoveryNode{Name: name, Fields: fields})
	return ok
}

func recoveryFingerprint(node recoveryNode) (string, bool) {
	data, err := json.Marshal(node.Fields)
	defer clear(data)
	if err != nil {
		return "", false
	}
	normalized := make(map[string]any)
	if json.Unmarshal(data, &normalized) != nil {
		return "", false
	}
	restored, ok := subscription.RestoreRuntimeNode(node.Name, normalized)
	return restored.Node.Fingerprint, ok
}

type recoveryBridge struct {
	file storage.UserSecretFile
	mu   sync.Mutex
	id   string
	key  string
}

func userRecoveryBridge() *recoveryBridge {
	bridge := &recoveryBridge{}
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil || user.User.Sid.IsWellKnown(windows.WinLocalSystemSid) {
		return bridge
	}
	if local, err := windows.KnownFolderPath(windows.FOLDERID_LocalAppData, 0); err == nil {
		bridge.file = storage.UserSecretFile{
			Path: filepath.Join(local, "AutoClash", "node-recovery.dpapi"), MaxBytes: recoveryLimit,
		}
	}
	return bridge
}

func (b *recoveryBridge) sendCommands(input io.Reader, pipe io.Writer) {
	scanner := newRecoveryScanner(input)
	for scanner.Scan() {
		var request command
		if json.Unmarshal(scanner.Bytes(), &request) != nil {
			continue
		}
		// Only the helper can add recovery fields on the UI-facing side.
		request.CacheRequest, request.Recovery = "", nil
		switch request.Action {
		case "sources":
			b.mu.Lock()
			b.id, b.key = newRequestID(), recoverySourceKey(request.Sources)
			request.CacheRequest = b.id
			b.mu.Unlock()
		case "start":
			request.CacheRequest, request.Recovery = b.begin(request.Sources, networkID())
		case "stop":
			b.mu.Lock()
			b.id = ""
			b.mu.Unlock()
		}
		data, err := json.Marshal(request)
		if len(data)+1 >= commandLimit && request.Recovery != nil {
			clear(data)
			request.Recovery = nil
			data, err = json.Marshal(request)
		}
		if err != nil || len(data)+1 >= commandLimit {
			clear(data)
			return
		}
		data = append(data, '\n')
		_, err = pipe.Write(data)
		clear(data)
		if err != nil {
			return
		}
	}
}

func (b *recoveryBridge) begin(sources []source, network string) (string, *recoverySnapshot) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.id, b.key = "", recoverySourceKey(sources)
	if b.file.Path == "" || b.key == "" {
		return "", nil
	}
	b.id = newRequestID()
	recovered, err := b.file.Load()
	if err != nil {
		return b.id, nil
	}
	defer clear(recovered)
	var snapshot recoverySnapshot
	if json.Unmarshal(recovered, &snapshot) != nil ||
		!snapshot.matches(network, snapshot.SourceKey, time.Now()) || len(snapshot.Nodes) == 0 && len(snapshot.Sources) == 0 {
		return b.id, nil
	}
	if snapshot.SourceKey != b.key && !snapshot.retainSources(sources, b.key) {
		return b.id, nil
	}
	return b.id, &snapshot
}

// Reuse only the intersection of unchanged ID + URL pairs. This is done by
// the user-side bridge before crossing the service boundary. Old snapshots
// without per-source keys still require an exact match of the complete set.
func (s *recoverySnapshot) retainSources(sources []source, key string) bool {
	if key == "" {
		return false
	}
	keep := make(map[string]sourceSchedule)
	for _, src := range sources {
		if meta, ok := s.Sources[src.ID]; ok && meta.SourceKey == recoverySourceKey([]source{src}) {
			keep[src.ID] = meta
		}
	}
	if len(keep) == 0 {
		return false
	}
	nodes := s.Nodes[:0]
	for _, row := range s.Nodes {
		row.SourceIDs = slices.DeleteFunc(row.SourceIDs, func(id string) bool { _, ok := keep[id]; return !ok })
		if len(row.SourceIDs) > 0 {
			nodes = append(nodes, row)
		}
	}
	s.SourceKey, s.Sources, s.Nodes = key, keep, nodes
	return true
}

func (b *recoveryBridge) receiveStates(pipe io.Reader, output *json.Encoder) {
	scanner := bufio.NewScanner(pipe)
	scanner.Buffer(make([]byte, 4096), responseLimit)
	for scanner.Scan() {
		var reply recoveryReply
		if json.Unmarshal(scanner.Bytes(), &reply) != nil {
			continue
		}
		if reply.Request != "" || reply.Snapshot != nil {
			b.save(reply)
			continue
		}
		var snapshot state
		if json.Unmarshal(scanner.Bytes(), &snapshot) != nil || !isClientState(snapshot) {
			continue
		}
		if output.Encode(snapshot) != nil {
			return
		}
	}
}

func isClientState(next state) bool {
	switch next.State {
	case "stopped", "connecting", "direct", "failed", "running":
		return true
	}
	return false
}

func (b *recoveryBridge) save(reply recoveryReply) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.id == "" || reply.Request != b.id ||
		!reply.Snapshot.matches(networkID(), b.key, time.Now()) {
		return
	}
	data, err := json.Marshal(reply.Snapshot)
	defer clear(data)
	if err == nil {
		_ = b.file.Save(data)
	}
	if reply.Report != nil {
		record, err := json.Marshal(measurementRecord{Version: 1, SourceKey: b.key, Result: *reply.Report})
		defer clear(record)
		if err == nil {
			_ = measurementHistoryFile(b.file).Save(record)
		}
	}
}

func writeRecovery(output *json.Encoder, request string, snapshot *recoverySnapshot, reports ...*measurement) {
	if snapshot == nil || !validRecoveryRequest(request) {
		return
	}
	reply := recoveryReply{Request: request, Snapshot: snapshot}
	if len(reports) > 0 {
		reply.Report = reports[0]
	}
	data, err := json.Marshal(reply)
	defer clear(data)
	if err == nil && len(data) <= recoveryLimit {
		_ = output.Encode(json.RawMessage(data))
		return
	}
	if reply.Report != nil {
		nodesOnly, err := json.Marshal(snapshot)
		defer clear(nodesOnly)
		if err == nil && len(nodesOnly) <= recoveryLimit {
			if len(data) >= responseLimit {
				reply.Report = nil
			}
			_ = output.Encode(reply)
			return
		}
	}
	// Supersede the old file as a unit if the entire new snapshot cannot fit.
	empty := *snapshot
	empty.Nodes = nil
	empty.Sources = nil
	_ = output.Encode(recoveryReply{Request: request, Snapshot: &empty})
}
