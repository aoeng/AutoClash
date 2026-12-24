// Package storage persists bounded, non-sensitive application state to local
// files. It deliberately stores only aggregates and never credentials, node
// configurations or full subscription content.
package storage

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sync"

	"autoclash/apps/desktop/internal/probe"
)

// historySchemaVersion identifies the on-disk schema.
const historySchemaVersion = 1

// ErrUnsupportedHistoryVersion reports a history file written by a newer or
// incompatible schema. The store refuses to load it rather than misread it.
var ErrUnsupportedHistoryVersion = errors.New("unsupported history schema version")

type historyDocument struct {
	Version int                       `json:"version"`
	Samples map[string][]probe.Sample `json:"samples"`
}

// HistoryStore loads and saves probe history samples through a JSON file. It
// is safe for concurrent use and applies an atomic replace on write.
type HistoryStore struct {
	mu   sync.Mutex
	path string
	doc  historyDocument
}

// OpenHistoryStore loads the file at path, or starts empty when the file does
// not exist. An empty path disables persistence and keeps the store in memory.
func OpenHistoryStore(path string) (*HistoryStore, error) {
	store := &HistoryStore{
		path: path,
		doc: historyDocument{
			Version: historySchemaVersion,
			Samples: map[string][]probe.Sample{},
		},
	}
	if err := store.load(); err != nil {
		return nil, err
	}
	return store, nil
}

// Snapshot returns a copy of the stored samples.
func (s *HistoryStore) Snapshot() map[string][]probe.Sample {
	s.mu.Lock()
	defer s.mu.Unlock()
	return cloneSamples(s.doc.Samples)
}

// Save replaces the stored samples and writes them to disk. Saving is a no-op
// when the store was opened without a path.
func (s *HistoryStore) Save(snapshot map[string][]probe.Sample) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.doc.Samples = cloneSamples(snapshot)
	return s.write()
}

func (s *HistoryStore) load() error {
	if s.path == "" {
		return nil
	}
	data, err := os.ReadFile(s.path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if err := json.Unmarshal(data, &s.doc); err != nil {
		return err
	}
	if s.doc.Version != historySchemaVersion {
		return ErrUnsupportedHistoryVersion
	}
	if s.doc.Samples == nil {
		s.doc.Samples = map[string][]probe.Sample{}
	}
	return nil
}

func (s *HistoryStore) write() error {
	if s.path == "" {
		return nil
	}
	data, err := json.MarshalIndent(s.doc, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(s.path), 0o700); err != nil {
		return err
	}
	tmp := s.path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, s.path)
}

func cloneSamples(source map[string][]probe.Sample) map[string][]probe.Sample {
	cloned := make(map[string][]probe.Sample, len(source))
	for key, window := range source {
		cloned[key] = append([]probe.Sample(nil), window...)
	}
	return cloned
}
