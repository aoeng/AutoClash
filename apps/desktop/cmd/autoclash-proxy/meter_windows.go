package main

import (
	"autoclash/apps/desktop/internal/core"
	"time"
)

// Reuse /connections counters already read for scheduling. Never poll from
// Flutter or expose connection metadata, destinations or raw byte counters.
type sessionMeter struct {
	started, at time.Time
	up, down    int64
	last        rateFrame
}
type rateFrame struct {
	Up      int64 `json:"up"`
	Down    int64 `json:"down"`
	Elapsed int64 `json:"elapsed"`
	Valid   bool  `json:"valid"`
}

func (m *sessionMeter) observe(sample core.Activity, now time.Time, ok bool) {
	if !ok {
		m.at = time.Time{}
		m.last = rateFrame{}
		return
	}
	delta := now.Sub(m.at)
	if !m.at.IsZero() && delta < time.Second {
		return
	}
	m.last = rateFrame{}
	if !m.at.IsZero() && delta <= 8*time.Second && sample.Upload >= m.up && sample.Download >= m.down {
		m.last = rateFrame{Valid: true, Up: int64(float64(sample.Upload-m.up) / delta.Seconds()), Down: int64(float64(sample.Download-m.down) / delta.Seconds())}
	}
	m.at, m.up, m.down = now, sample.Upload, sample.Download
}
func (m sessionMeter) frame(now time.Time) *rateFrame {
	v := m.last
	if !m.started.IsZero() {
		v.Elapsed = max(0, int64(now.Sub(m.started)/time.Second))
	}
	if now.Sub(m.at) > 8*time.Second {
		v.Valid = false
	}
	return &v
}
