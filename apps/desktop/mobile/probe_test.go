package mobile

import (
	"testing"

	"autoclash/apps/desktop/internal/subscription"
)

func TestProbeDoesNotRewriteRetainedNode(t *testing.T) {
	fields := map[string]any{"type": "invalid"}
	p := httpsProbe{fields: map[string]map[string]any{"fixture": fields}}
	got := p.Probe(t.Context(), subscription.Node{Fingerprint: "fixture"})
	if got.Succeeded || got.Err != "config" {
		t.Fatal("configuration failure not isolated")
	}
	if _, ok := fields["name"]; ok {
		t.Fatal("probe wrote into shared runtime configuration")
	}
}
