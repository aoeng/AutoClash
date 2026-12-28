package main

import (
	"reflect"
	"time"
)

// A reliable ordered pipe has one baseline per start. A missing list means
// empty unless reuse_nodes is set. Progress never repeats an old report.
type statusStream struct {
	lastProgress time.Time
	lastStage    string
	enabled      bool
	details      bool
	previous     state
	inventory    *measurement
}

// Never throttle terminal reports, selections, rule acknowledgements or
// source revisions. Only transient probe counters enter this path.
func (s *statusStream) allowProgress(m measurement, light bool, now time.Time) bool {
	if m.Sources == nil && m.Tests == nil && m.Stage == s.lastStage && !s.lastProgress.IsZero() {
		if light || m.Completed != int64(m.Total) && now.Sub(s.lastProgress) < 150*time.Millisecond {
			return false
		}
	}
	s.lastProgress, s.lastStage = now, m.Stage
	return true
}

// Keep the last inventory separate from the short-lived probe counters.
// Opening the nodes page during a scan must not wait for the next full round.
func (s *statusStream) detailsFor(m *measurement) *measurement {
	if m == nil || s.inventory == nil || m.Sources != nil {
		return m
	}
	full := *m
	full.Sources, full.Nodes = s.inventory.Sources, s.inventory.Nodes
	return &full
}

func (s *statusStream) progress(current state) state {
	s.previous.Background = current.Background
	if current.Background != nil && current.Background.Sources != nil {
		s.inventory = current.Background
	}
	if !s.details && current.Background != nil {
		summary := *current.Background
		summary.Nodes, summary.Tests = nil, nil
		current.Background = &summary
	}
	return state{State: current.State, Grouped: current.Grouped, Tunnel: current.Tunnel,
		SourceRevision: current.SourceRevision, ProgressOnly: true, Background: current.Background}
}

func (s *statusStream) frame(next state) state {
	if !s.enabled {
		return next
	}
	previous := s.previous
	s.previous = next
	if next.SourceRevision != previous.SourceRevision || next.State == "stopped" {
		s.inventory = nil
	}
	if next.Background != nil && next.Background.Sources != nil {
		s.inventory = next.Background
	}
	if next.State != "running" && next.State != "direct" {
		return next
	}
	if next.Background == previous.Background {
		next.Background = nil
	} else if next.Background != nil && !s.details {
		report := *next.Background
		report.Nodes, report.Tests = nil, nil
		next.Background = &report
	}
	same := (previous.State == "running" || previous.State == "direct") &&
		previous.Grouped == next.Grouped && len(previous.Groups) == len(next.Groups) &&
		previous.SourceRevision == next.SourceRevision
	if same && next.Grouped {
		for i, group := range next.Groups {
			old := previous.Groups[i]
			if old.Group != group.Group || !reflect.DeepEqual(group.Nodes, old.Nodes) {
				same = false
				break
			}
		}
	} else if same {
		same = reflect.DeepEqual(next.Nodes, previous.Nodes)
	}
	if next.Grouped || same {
		next.Nodes = nil
	}
	if same {
		next.ReuseNodes = true
		next.Groups = append([]groupState(nil), next.Groups...)
		for i := range next.Groups {
			next.Groups[i].Nodes = nil
		}
	}
	return next
}
