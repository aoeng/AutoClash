package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"autoclash/apps/desktop/internal/catalog"
	"autoclash/apps/desktop/internal/core"
	"autoclash/apps/desktop/internal/storage"
)

func TestReportDetailsRequireSavedHistory(t *testing.T) {
	sources := []source{{ID: "test", URL: "https://example.invalid/test"}}
	file := storage.UserSecretFile{Path: filepath.Join(t.TempDir(), "test.dpapi"), MaxBytes: recoveryLimit}
	snapshot := &recoverySnapshot{SourceKey: recoverySourceKey(sources)}
	result := measurement{Stage: "done", Total: 1, Completed: 1, Nodes: []measurementNode{{Name: "fixture"}}}
	saved := saveUserMeasurement(file, snapshot, result)
	loaded := loadMeasurementHistory(file, sources)
	if !saved.HistorySaved || !loaded.HistorySaved || len(loaded.Nodes) != 1 || loaded.Nodes[0].Name != "fixture" {
		t.Fatal("saved details could not be restored")
	}
	if loadMeasurementHistory(file, nil).HistorySaved {
		t.Fatal("a different source set must not receive saved details")
	}
	// Put a regular file in the place of the history directory.
	file.Path = filepath.Join(file.Path, "test.dpapi")
	failed := saveUserMeasurement(file, snapshot, saved)
	if failed.HistorySaved || len(failed.Nodes) != 1 {
		t.Fatal("failed persistence must keep the only copy in memory")
	}
}

func TestWindowsMeasurementSmoke(t *testing.T) {
	binary := os.Getenv("AUTOCLASH_SMOKE_MEASUREMENT_ENGINE")
	if binary == "" {
		t.Skip("set AUTOCLASH_SMOKE_MEASUREMENT_ENGINE to run HTTPS measurement on catalog nodes")
	}
	if core.TunnelReady() {
		t.Skip("this test verifies initialization with TUN inactive")
	}
	file, err := os.Open(filepath.Join("..", "..", "..", "..", "data", "sources", "catalog.json"))
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	seed, err := catalog.Read(file)
	if err != nil {
		t.Fatal(err)
	}
	var sources []source
	for _, item := range seed.Sources {
		sources = append(sources, source{ID: item.ID, URL: item.SubscriptionURL})
	}
	cache := storage.UserSecretFile{Path: filepath.Join(t.TempDir(), "nodes.dpapi"), MaxBytes: recoveryLimit}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()
	stages := make(map[string]bool)
	result := measureNodes(ctx, sources, binary, cache, func(current measurement) {
		stages[current.Stage] = true
	})
	if !stages["subscriptions"] || !stages["https"] || result.Stage != "done" ||
		result.Total == 0 || int(result.Completed) != len(result.Nodes) || core.TunnelReady() {
		t.Fatalf("unexpected measurement summary: %s, %d tested, %s", result.Stage, result.Total, result.Message)
	}
	history := loadMeasurementHistory(cache, sources)
	if history.Stage != "done" || len(history.Nodes) != len(result.Nodes) ||
		loadMeasurementHistory(cache, sources[1:]).Stage != "idle" {
		t.Fatal("saved results did not match the current source set")
	}
	passed := 0
	for _, node := range result.Nodes {
		if node.Passed {
			passed++
		}
	}
	t.Logf("%d unique nodes tested, %d passed HTTPS, history restored, TUN remained inactive", result.Total, passed)
	if os.Getenv("AUTOCLASH_SMOKE_TUN") != "1" {
		return
	}
	_, snapshot := (&recoveryBridge{file: cache}).begin(sources, networkID())
	if snapshot == nil {
		t.Fatal("initialization did not yield a recoverable node")
	}
	connection, err := connectService(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer connection.Close()
	if err := connection.SetDeadline(time.Now().Add(15 * time.Second)); err != nil {
		t.Fatal(err)
	}
	encoder, decoder := json.NewEncoder(connection), json.NewDecoder(connection)
	started := time.Now()
	if err := encoder.Encode(command{Action: "start", QuickStart: true, Sources: sources, Recovery: snapshot}); err != nil {
		t.Fatal(err)
	}
	for {
		var current state
		if err := decoder.Decode(&current); err != nil {
			t.Fatal(err)
		}
		if current.State == "stopped" || current.State == "connecting" {
			continue
		}
		if current.State != "running" || !current.Grouped || !current.Tunnel || current.Node == nil || !core.TunnelReady() {
			t.Fatalf("unexpected cached TUN startup: %s", current.State)
		}
		break
	}
	t.Logf("installed TUN service selected a verified cached node in %s", time.Since(started).Round(time.Millisecond))
	if err := encoder.Encode(command{Action: "stop"}); err != nil {
		t.Fatal(err)
	}
	var stopped state
	if err := decoder.Decode(&stopped); err != nil || stopped.State != "stopped" || core.TunnelReady() {
		t.Fatal("TUN routes did not recover after cached startup")
	}
}
