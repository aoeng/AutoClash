package probe

import (
	"sync"
	"time"
)

// Sample is one completed probe record for a node on a network.
type Sample struct {
	Succeeded     bool      `json:"succeeded"`
	LatencyMillis int       `json:"latency_ms"`
	At            time.Time `json:"at"`
}

// History stores a bounded window of recent samples keyed by network and node
// fingerprint. It intentionally keeps only aggregate statistics and never the
// credentials or full node configuration.
type History struct {
	mu         sync.Mutex
	maxSamples int
	samples    map[string][]Sample
}

// NewHistory returns a history that keeps at most maxSamples recent records
// per node and network.
func NewHistory(maxSamples int) *History {
	if maxSamples < 1 {
		maxSamples = 20
	}
	return &History{maxSamples: maxSamples, samples: make(map[string][]Sample)}
}

func (h *History) Record(
	networkID, fingerprint string,
	ok bool,
	latencyMillis int,
	at time.Time,
) {
	h.mu.Lock()
	defer h.mu.Unlock()

	key := networkID + "\x00" + fingerprint
	window := append(h.samples[key], Sample{
		Succeeded:     ok,
		LatencyMillis: latencyMillis,
		At:            at,
	})
	if len(window) > h.maxSamples {
		window = window[len(window)-h.maxSamples:]
	}
	h.samples[key] = window
}

// RecentSuccessRate returns the success ratio over the retained window. An
// absent history returns zero.
func (h *History) RecentSuccessRate(networkID, fingerprint string) float64 {
	h.mu.Lock()
	defer h.mu.Unlock()

	window := h.samples[networkID+"\x00"+fingerprint]
	if len(window) == 0 {
		return 0
	}
	successes := 0
	for _, sample := range window {
		if sample.Succeeded {
			successes++
		}
	}
	return float64(successes) / float64(len(window))
}

// RecentQuality only schedules a probe. History is never a live selection.
func (h *History) RecentQuality(networkID, id string, now time.Time) (rate float64, latency int, ok bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	var count, success, total int
	for _, sample := range h.samples[networkID+"\x00"+id] {
		if sample.At.After(now) || now.Sub(sample.At) > 24*time.Hour {
			continue
		}
		count++
		if sample.Succeeded && sample.LatencyMillis >= 0 {
			success++
			total += sample.LatencyMillis
		}
	}
	if success == 0 {
		return 0, 0, false
	}
	return float64(success) / float64(count), total / success, true
}

// Samples returns a single node's bounded window, oldest first. Ranking
// a shortlist should not require copying the entire subscription history.
func (h *History) Samples(networkID, fingerprint string) []Sample {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]Sample(nil), h.samples[networkID+"\x00"+fingerprint]...)
}

// Snapshot returns a copy of the retained samples keyed by network and node
// fingerprint. It never returns the internal buffer.
func (h *History) Snapshot() map[string][]Sample {
	h.mu.Lock()
	defer h.mu.Unlock()

	snapshot := make(map[string][]Sample, len(h.samples))
	for key, window := range h.samples {
		snapshot[key] = append([]Sample(nil), window...)
	}
	return snapshot
}

// Restore replaces the retained samples with the supplied snapshot. Each
// window is re-bounded to the history's configured maxSamples so restored data
// cannot exceed the configured memory bound.
func (h *History) Restore(snapshot map[string][]Sample) {
	h.mu.Lock()
	defer h.mu.Unlock()

	h.samples = make(map[string][]Sample, len(snapshot))
	for key, window := range snapshot {
		copied := append([]Sample(nil), window...)
		if len(copied) > h.maxSamples {
			copied = copied[len(copied)-h.maxSamples:]
		}
		h.samples[key] = copied
	}
}
