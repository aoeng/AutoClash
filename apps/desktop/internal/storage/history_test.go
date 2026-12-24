package storage

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"autoclash/apps/desktop/internal/probe"
)

func TestHistoryStoreRoundTrips(t *testing.T) {
	path := filepath.Join(t.TempDir(), "history.json")

	store, err := OpenHistoryStore(path)
	if err != nil {
		t.Fatalf("OpenHistoryStore: %v", err)
	}

	now := time.Now()
	snapshot := map[string][]probe.Sample{
		"wifi\x00fp": {
			{Succeeded: true, LatencyMillis: 15, At: now},
			{Succeeded: false, LatencyMillis: 30, At: now.Add(time.Millisecond)},
		},
	}
	if err := store.Save(snapshot); err != nil {
		t.Fatalf("Save: %v", err)
	}

	reopened, err := OpenHistoryStore(path)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	got := reopened.Snapshot()
	if len(got["wifi\x00fp"]) != 2 || got["wifi\x00fp"][0].LatencyMillis != 15 {
		t.Fatalf("reopened snapshot = %#v", got)
	}
}

func TestHistoryStoreMissingFileStartsEmpty(t *testing.T) {
	path := filepath.Join(t.TempDir(), "does-not-exist", "history.json")

	store, err := OpenHistoryStore(path)
	if err != nil {
		t.Fatalf("OpenHistoryStore: %v", err)
	}
	if len(store.Snapshot()) != 0 {
		t.Fatal("missing file should produce an empty snapshot")
	}
}

func TestHistoryStoreRejectsUnknownVersion(t *testing.T) {
	path := filepath.Join(t.TempDir(), "history.json")
	if err := os.WriteFile(path, []byte(`{"version":99,"samples":{}}`), 0o600); err != nil {
		t.Fatalf("write fixture: %v", err)
	}

	if _, err := OpenHistoryStore(path); !errors.Is(err, ErrUnsupportedHistoryVersion) {
		t.Fatalf("OpenHistoryStore error = %v, want ErrUnsupportedHistoryVersion", err)
	}
}

func TestHistoryStoreWithoutPathIsMemoryOnly(t *testing.T) {
	store, err := OpenHistoryStore("")
	if err != nil {
		t.Fatalf("OpenHistoryStore: %v", err)
	}
	if err := store.Save(map[string][]probe.Sample{"wifi\x00fp": {{Succeeded: true}}}); err != nil {
		t.Fatalf("Save: %v", err)
	}
	if len(store.Snapshot()) != 1 {
		t.Fatal("memory-only store should retain saved samples")
	}
}
