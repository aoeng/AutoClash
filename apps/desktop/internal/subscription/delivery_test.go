package subscription

import (
	"context"
	"crypto/rand"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"autoclash/apps/desktop/internal/catalog"
)

func TestOnlyExactBuiltInURLsHaveAlternateRoutes(t *testing.T) {
	f, err := os.Open(filepath.Join("..", "..", "..", "..", "data", "sources", "catalog.json"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	c, err := catalog.Read(f)
	if err != nil {
		t.Fatal(err)
	}
	rawCount := 0
	for _, src := range c.Sources {
		url := src.SubscriptionURL
		routes := publicRoutes(src.ID, url, false)
		if !strings.HasPrefix(url, rawOrigin) {
			if routes != nil || publicRoutes(src.ID, url, true) != nil {
				t.Fatal("a direct feed was sent to an alternate host")
			}
			continue
		}
		rawCount++
		if len(routes) != 3 || !strings.HasPrefix(routes[0], publicCDN) || routes[1] != url || !strings.HasPrefix(routes[2], contentsAPI) {
			t.Fatal("public route mismatch")
		}
		if publicRoutes("manual-1", url, false) != nil || publicRoutes(src.ID, url+"?extra=1", false) != nil || publicRoutes(src.ID, url+"/new", false) != nil {
			t.Fatal("unexpected third-party route")
		}
	}
	if rawCount != len(publicPaths) {
		t.Fatal("retired source remains in the CDN allowlist")
	}
}

type deliveryStub func(*http.Request) (*http.Response, error)

func (f deliveryStub) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestPublicFallbackIsBoundedAndDoesNotLeakValidators(t *testing.T) {
	const id = "pawdroid-free-servers-sub"
	address := rawOrigin + publicPaths[id]
	data := "proxies:\n  - {type: trojan, name: test, server: test.example.org, port: 443, password: '" + rand.Text() + "'}\n"
	for _, tc := range []struct {
		name    string
		disable bool
		want    int
		badHTML bool
	}{
		{"CDN success", false, 1, false}, {"fallback after deadline", false, 2, false}, {"invalid HTML and raw failure", false, 3, true}, {"CDN disabled", true, 2, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var calls int
			routes := publicRoutes(id, address, tc.disable)
			prior := Validators{URL: address, ETag: "old"}
			end := time.Now().Add(61 * time.Second)
			opts := FetchOptions{NoCDN: tc.disable, LookupHost: publicLookup, Transport: deliveryStub(func(r *http.Request) (*http.Response, error) {
				calls++
				if calls > tc.want || r.URL.String() != routes[calls-1] {
					t.Fatal("wrong route order")
				}
				if deadline, ok := r.Context().Deadline(); !ok || deadline.After(end) {
					t.Fatal("unbounded fallback")
				}
				if (r.URL.String() == address) != (r.Header.Get("If-None-Match") == "old") {
					t.Fatal("cross-origin validator")
				}
				if (r.URL.Host == "api.github.com") != (r.Header.Get("Accept") == "application/vnd.github.raw+json") {
					t.Fatal("raw contents header missing or leaked")
				}
				code, content := 200, data
				if calls < tc.want {
					if r.URL.Host == "gcore.jsdelivr.net" {
						if !tc.badHTML {
							return nil, context.DeadlineExceeded
						}
						content = "<html>unavailable</html>"
					} else {
						code = 503
					}
				}
				return &http.Response{Request: r, Body: io.NopCloser(strings.NewReader(content)), StatusCode: code, Header: make(http.Header)}, nil
			})}
			nodes, _, _, err := RefreshSource(t.Context(), id, address, opts, prior)
			if err != nil || len(nodes) != 1 || calls != tc.want {
				t.Fatal("subscription not recovered")
			}
		})
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, _, _, err := RefreshSource(ctx, id, address, FetchOptions{Transport: deliveryStub(func(r *http.Request) (*http.Response, error) {
		t.Fatal("cancelled request reached transport")
		return nil, nil
	})}, Validators{}); err != context.Canceled {
		t.Fatal("cancellation lost")
	}
}
