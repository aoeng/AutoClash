package portable

import (
	"context"
	"crypto/rand"
	"errors"
	"net/http"
	"net/netip"
	"testing"
	"time"

	"autoclash/apps/desktop/internal/subscription"
)

type feedTransport func(*http.Request) (*http.Response, error)

func (f feedTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestRefreshStreamsAndReconcilesSources(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
	defer cancel()
	slow, fast := Source{ID: "s", URL: "https://slow.example.org/"}, Source{ID: "f", URL: "https://fast.example.org/"}
	sources := []Source{slow, fast}
	entered, release := make(chan struct{}), make(chan struct{})
	feed := func(name string) string {
		return "  - {name: " + name + ", type: trojan, server: node.example.org, port: 443, password: '" + rand.Text() + "'}\n"
	}
	shared := feed("shared")
	data := body("proxies:\n" + shared + feed("old"))
	opts := subscription.FetchOptions{LookupHost: func(context.Context, string) ([]netip.Addr, error) {
		return []netip.Addr{netip.MustParseAddr("1.1.1.1")}, nil
	}}
	opts.Transport = feedTransport(func(r *http.Request) (*http.Response, error) {
		deadline, ok := r.Context().Deadline()
		if !ok || time.Until(deadline) > 60*time.Second || time.Until(deadline) < 55*time.Second {
			t.Error("expected a 60s source deadline")
		}
		if r.URL.Hostname() == "slow.example.org" {
			close(entered)
			select {
			case <-release:
			case <-ctx.Done():
				return nil, ctx.Err()
			}
			return body("proxies:\n" + shared).RoundTrip(r)
		}
		return data.RoundTrip(r)
	})
	views := make(chan View, 4)
	done := make(chan RefreshResult, 1)
	early := make(chan RefreshResult, 1)
	go func() {
		done <- RefreshStaged(ctx, sources, opts, nil, func(v View) { views <- v }, func(batch RefreshResult) { early <- batch })
	}()
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("slow feed not started")
	}
	select {
	case v := <-views:
		if len(v.Nodes) != 2 || v.Progress.Completed != 1 || v.Progress.Total != 2 || v.Progress.Stage != "subscriptions" {
			t.Fatal("fast source not visible")
		}
		var s State
		s.Show(v)
		if len(s.Nodes) != 0 || s.Summary().Count != 2 || s.Page(s.Version, 0).Nodes[0].ProbeStatus != "queued" {
			t.Fatal("pending rows unavailable or selectable")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("fast feed waited on slow feed")
	}
	select {
	case batch := <-early:
		if !batch.Early || len(batch.Outbounds) != 2 || batch.Feeds != nil || len(batch.Groups) != 1 || batch.Groups[0].SourceID != "f" {
			t.Fatal("first available source was not pinned independently")
		}
		for _, out := range batch.Outbounds {
			if out.Fields["server"] != "1.1.1.1" {
				t.Fatal("unresolved preview outlet")
			}
		}
	case <-time.After(5 * time.Second):
		t.Fatal("slow source delayed the first pinned outlets")
	}
	close(release)
	first := <-done
	if first.Incomplete || len(first.Outbounds) != 2 {
		t.Fatal("deduplication failed")
	}
	opts.Transport = feedTransport(func(r *http.Request) (*http.Response, error) {
		if r.URL.Hostname() == "slow.example.org" {
			return nil, errors.New("offline")
		}
		return body("proxies:\n" + feed("new")).RoundTrip(r)
	})
	second := Refresh(ctx, sources, opts, first.Feeds, nil)
	if !second.Incomplete || len(second.Outbounds) != 2 || len(second.Feeds[slow].nodes) != 1 || len(second.Feeds[fast].nodes) != 1 || second.Feeds[fast].nodes[0].Node.Name != "new" || len(first.Feeds[fast].nodes) != 2 {
		t.Fatal("failed feed lost, stale membership retained or previous snapshot mutated")
	}
	cancel()
	stopped := Refresh(ctx, sources, opts, second.Feeds, func(View) { t.Fatal("published after cancellation") })
	if !stopped.Incomplete || stopped.Feeds != nil {
		t.Fatal("cancelled refresh committed")
	}
}
