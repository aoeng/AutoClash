package core

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"autoclash/apps/desktop/internal/routing"
)

func TestPassiveHintsOnlyContainKnownSelectors(t *testing.T) {
	for _, g := range []routing.Group{routing.GroupProxy, routing.GroupGame, routing.GroupDownload} {
		line := "[TCP] dial " + SelectorName(g, "AutoClash") + " (match Domain) local --> fixture.example:443 error: timeout"
		if got, ok := proxyFailureGroup(line, "AutoClash"); !ok || got != g {
			t.Fatal("missing group hint")
		}
	}
	for _, bad := range []string{"[TCP] dial DIRECT local --> fixture.example:443 error: timeout", "[TCP] dial AutoClash-Other local --> fixture.example:443 error: timeout", "[TCP] dial AutoClash local --> fixture.example:443"} {
		if _, ok := proxyFailureGroup(bad, "AutoClash"); ok {
			t.Fatal("non-proxy failure triggered review")
		}
	}
}

func TestActivityKeepsOnlyWatchedCounters(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"downloadTotal":88,"uploadTotal":12,"connections":[{"chains":["nodeA","game"],"download":5},{"chains":["nodeB"],"download":10},{"chains":["unrelated"],"download":73}]}`)
	}))
	defer server.Close()
	activity, err := NewControlClient(server.URL, "").Activity(t.Context(), "game", "nodeA", "nodeB")
	if err != nil || !activity.Game || activity.Bytes != 100 || len(activity.Received) != 2 || activity.Received["nodeB"] != 10 {
		t.Fatal("incorrect traffic attribution")
	}
}
