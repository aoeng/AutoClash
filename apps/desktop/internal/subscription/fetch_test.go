package subscription

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"testing"
)

func TestFetchDownloadsAndParsesSubscription(t *testing.T) {
	t.Parallel()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("trojan://password@example.com:443#东京\n"))
	}))
	defer server.Close()

	fetched, err := Fetch(context.Background(), server.URL, FetchOptions{
		Transport:  server.Client().Transport,
		LookupHost: publicLookup,
	})
	if err != nil {
		t.Fatal(err)
	}
	if fetched.Format != FormatText {
		t.Fatalf("format = %v, want text", fetched.Format)
	}
	if len(fetched.Nodes) != 1 || fetched.Nodes[0].Name != "东京" {
		t.Fatalf("nodes = %#v", fetched.Nodes)
	}
}

func TestControlledHTTPSRefresh(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/unavailable" {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		w.Header().Set("ETag", `"sample"`)
		if r.Header.Get("If-None-Match") == `"sample"` {
			w.WriteHeader(http.StatusNotModified)
			return
		}
		_, _ = w.Write([]byte("proxies:\n" +
			"  - &node {name: fixture, type: trojan, server: test.example.org, port: 443, password: sample}\n" +
			"  - *node\n" +
			"rules: [MATCH,DIRECT]\n"))
	}))
	defer server.Close()
	opts := FetchOptions{Transport: server.Client().Transport, LookupHost: publicLookup}
	nodes, initial, same, err := RefreshRuntime(t.Context(), server.URL, opts, Validators{})
	if err != nil || same || len(nodes) != 1 || initial.ETag == "" {
		t.Fatal("controlled HTTPS import did not produce one deduplicated node and a validator")
	}
	if _, _, _, err := RefreshRuntime(t.Context(), server.URL+"/unavailable", opts, initial); err == nil {
		t.Fatal("HTTP 503 was accepted")
	}
	nodes, _, same, err = RefreshRuntime(t.Context(), server.URL, opts, initial)
	if err != nil || !same || len(nodes) != 0 {
		t.Fatal("recovered subscription did not reuse the existing snapshot")
	}
}

func TestRefreshRuntimeSkipsUnchangedBodyOnSameResourceOnly(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("proxies: []\n"))
	}))
	defer server.Close()
	opts := FetchOptions{Transport: server.Client().Transport, LookupHost: publicLookup}
	_, first, same, err := RefreshRuntime(t.Context(), server.URL+"/one", opts, Validators{})
	if err != nil || same || first.Digest == "" {
		t.Fatal("first download was not parsed")
	}
	_, _, same, err = RefreshRuntime(t.Context(), server.URL+"/one", opts, first)
	if err != nil || !same {
		t.Fatal("same content was reparsed")
	}
	_, _, same, err = RefreshRuntime(t.Context(), server.URL+"/two", opts, first)
	if err != nil || same {
		t.Fatal("digest crossed resource boundary")
	}
}

func TestFetchRejectsForbiddenAndInvalidURLs(t *testing.T) {
	t.Parallel()

	t.Run("forbidden host", func(t *testing.T) {
		t.Parallel()
		_, err := Fetch(context.Background(), "https://example.com/sub", FetchOptions{
			LookupHost: privateLookup,
		})
		if !errors.Is(err, ErrForbiddenFetchHost) {
			t.Fatalf("error = %v, want ErrForbiddenFetchHost", err)
		}
	})

	t.Run("unsupported scheme", func(t *testing.T) {
		t.Parallel()
		_, err := Fetch(context.Background(), "file:///etc/passwd", FetchOptions{
			LookupHost: publicLookup,
		})
		if !errors.Is(err, ErrInvalidFetchURL) {
			t.Fatalf("error = %v, want ErrInvalidFetchURL", err)
		}
	})
}

func TestFetchRejectsOversizedBody(t *testing.T) {
	t.Parallel()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write(make([]byte, 2048))
	}))
	defer server.Close()

	_, err := Fetch(context.Background(), server.URL, FetchOptions{
		Transport:  server.Client().Transport,
		LookupHost: publicLookup,
		MaxBytes:   512,
	})
	if !errors.Is(err, ErrOversized) {
		t.Fatalf("error = %v, want ErrOversized", err)
	}
}

func TestFetchLimitsRedirects(t *testing.T) {
	t.Parallel()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/next", http.StatusFound)
	}))
	defer server.Close()

	_, err := Fetch(context.Background(), server.URL, FetchOptions{
		Transport:  server.Client().Transport,
		LookupHost: publicLookup,
	})
	if !errors.Is(err, ErrTooManyRedirects) {
		t.Fatalf("error = %v, want ErrTooManyRedirects", err)
	}
}

func publicLookup(_ context.Context, _ string) ([]netip.Addr, error) {
	return []netip.Addr{netip.MustParseAddr("93.184.216.34")}, nil
}

func privateLookup(_ context.Context, _ string) ([]netip.Addr, error) {
	return []netip.Addr{netip.MustParseAddr("10.0.0.1")}, nil
}
