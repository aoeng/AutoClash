package portable

import (
	"autoclash/apps/desktop/internal/selection"
	"encoding/json"
	"strings"
	"testing"
)

func TestPagedStatus(t *testing.T) {
	s := State{State: "running", Tunnel: true, Version: "current", Nodes: make([]selection.Candidate, 4096)}
	for i := range s.Nodes {
		s.Nodes[i].Name = strings.Repeat("n", 220)
	}
	s.Node = &s.Nodes[0]
	raw, _ := json.Marshal(s.Summary())
	if len(raw) > 1024 || s.Summary().Count != 4096 || s.Summary().Node == nil {
		t.Fatal("summary must stay small")
	}
	all := 0
	for all < 4096 {
		page := s.Page(s.Version, all)
		if page.Offset == nil || *page.Offset != all || len(page.Nodes) != 128 {
			t.Fatal("invalid cursor")
		}
		all += len(page.Nodes)
	}
	if s.Page("stale", 0).Nodes != nil || s.Page("current", -1).Nodes != nil || s.Page("current", 4096).Nodes != nil {
		t.Fatal("accepted stale or invalid cursor")
	}
	t.Logf("4096 candidates: summary=%d bytes, pages=%d", len(raw), all/128)
}
