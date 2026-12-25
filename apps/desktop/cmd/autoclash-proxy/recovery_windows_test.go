package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"autoclash/apps/desktop/internal/storage"
)

func TestRecoveryBridge(t *testing.T) {
	secret := "fixture-" + newRequestID()
	sources := []source{{ID: "test", URL: "https://example.invalid/test"}}
	file := storage.UserSecretFile{Path: filepath.Join(t.TempDir(), "cache.dpapi"), MaxBytes: recoveryLimit}
	bridge := &recoveryBridge{file: file}
	network := networkID()
	now := time.Now()
	snapshot := &recoverySnapshot{
		Version: recoveryVersion, Network: network, SourceKey: recoverySourceKey(sources), FetchedAt: now,
		Nodes: []recoveryNode{{
			Name: "Test node", SourceIDs: []string{"test"},
			Fields: map[string]any{"type": "trojan", "server": "1.1.1.1", "port": 443, "password": secret},
		}},
	}
	id, restored := bridge.begin(sources, network)
	if id == "" || restored != nil {
		t.Fatal("new profile must request a snapshot without cached nodes")
	}

	var serviceStream, ui bytes.Buffer
	writeRecovery(json.NewEncoder(&serviceStream), id, snapshot)
	_ = json.NewEncoder(&serviceStream).Encode(state{State: "direct"})
	bridge.receiveStates(&serviceStream, json.NewEncoder(&ui))
	if strings.Contains(ui.String(), secret) || !strings.Contains(ui.String(), "\"state\":\"direct\"") {
		t.Fatal("UI should receive state only")
	}
	disk, err := os.ReadFile(file.Path)
	if err != nil || bytes.Contains(disk, []byte(secret)) {
		t.Fatal("snapshot file must contain ciphertext")
	}
	reopened := &recoveryBridge{file: file}
	started := time.Now()
	_, restored = reopened.begin(sources, network)
	if restored == nil {
		t.Fatal("new helper instance failed to load same-user snapshot")
	}
	groups, outbounds, _ := recoverNodes(context.Background(), restored, sources, network, now)
	t.Logf("metric dpapi_restore_us %d", time.Since(started).Microseconds())
	if len(groups) != 1 || len(groups[0].Nodes) != 1 || len(outbounds) != 1 {
		t.Fatal("service did not restore a valid outbound")
	}
	if len(cachedCandidates(restored, groups, network, id, now)) != 0 {
		t.Fatal("legacy snapshot must not qualify for quick start")
	}
	restored.Nodes[0].HTTPS = &recoveryHTTPS{At: now, Latency: 100, SuccessRate: 1}
	if results := cachedCandidates(restored, groups, network, id, now); len(results) != 1 || results[0].ID != outbounds[0].Name {
		t.Fatal("fresh HTTPS evidence must qualify the same outbound")
	}
	if len(cachedCandidates(restored, groups, network, id, now.Add(recoveryMaxAge+time.Second))) != 0 {
		t.Fatal("expired HTTPS evidence must not qualify")
	}
	restored.Nodes[0].SourceIDs = []string{"disabled"}
	_, outbounds, _ = recoverNodes(context.Background(), restored, sources, network, now)
	if len(outbounds) != 0 {
		t.Fatal("service accepted a node from a disabled source")
	}
	for _, changed := range [][]source{nil, {{ID: "test", URL: "https://example.invalid/replaced"}}} {
		if _, stale := reopened.begin(changed, network); stale != nil {
			t.Fatal("helper reused cache after sources changed")
		}
	}
	if _, stale := reopened.begin(sources, "different-network"); stale != nil {
		t.Fatal("helper reused cache on another network")
	}
	if snapshot.matches(network, snapshot.SourceKey, now.Add(recoveryMaxAge+time.Second)) {
		t.Fatal("expired cache was accepted")
	}

	_, _ = reopened.begin(sources, network)
	writeRecovery(json.NewEncoder(&serviceStream), id, &recoverySnapshot{
		Version: recoveryVersion, Network: network, SourceKey: snapshot.SourceKey, FetchedAt: now,
	})
	reopened.receiveStates(&serviceStream, json.NewEncoder(&ui))
	if _, old := reopened.begin(sources, network); old == nil {
		t.Fatal("a stale reply overwrote the cache")
	}
	newID, _ := reopened.begin(sources, network)
	snapshot.Nodes[0].Name = strings.Repeat("x", recoveryLimit)
	writeRecovery(json.NewEncoder(&serviceStream), newID, snapshot)
	reopened.receiveStates(&serviceStream, json.NewEncoder(&ui))
	if _, oversized := reopened.begin(sources, network); oversized != nil {
		t.Fatal("oversized snapshot should invalidate the old snapshot as a unit")
	}

	if err := os.WriteFile(file.Path, []byte("corrupted fixture"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, broken := reopened.begin(sources, network); broken != nil {
		t.Fatal("corrupted ciphertext was accepted")
	}
}
