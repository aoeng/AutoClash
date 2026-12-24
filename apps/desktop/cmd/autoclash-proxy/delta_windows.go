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
}

// Never throttle terminal reports, selections, rule acknowledgements or
// source revisions. Only transient probe counters enter this path.
func (s *statusStream) allowProgress(m measurement, light bool, now time.Time) bool {
	if m.Stage == s.lastStage && !s.lastProgress.IsZero() {
		if light || m.Completed != int64(m.Total) && now.Sub(s.lastProgress) < 150*time.Millisecond {
			return false
		}
	}
	s.lastProgress, s.lastStage = now, m.Stage
	return true
}

func (s *statusStream) progress(current state) state {
	s.previous.Background = current.Background
	return state{State: current.State, Grouped: current.Grouped, Tunnel: current.Tunnel,
		SourceRevision: current.SourceRevision, ProgressOnly: true, Background: current.Background}
}

func (s *statusStream) frame(next state) state {
	if !s.enabled {
		return next
	}
	previous := s.previous
	s.previous = next
	if next.State != "running" && next.State != "direct" {
		return next
	}
	if next.Background == previous.Background {
		next.Background = nil
	} else if next.Background != nil && !s.details {
		report := *next.Background
		report.Nodes = nil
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
