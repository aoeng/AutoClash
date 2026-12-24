package portable

import (
	"context"
	"crypto/rand"
	"io"
	"net/http"
	"net/netip"
	"strings"
	"testing"

	"autoclash/apps/desktop/internal/routing"
	"autoclash/apps/desktop/internal/session"
	"autoclash/apps/desktop/internal/subscription"
)

func TestOrdinaryRulesOnly(t *testing.T) {
	rules, ok := ParseRules([]DomainRule{{Domain: "Example.org.", Kind: "subtree"}, {Domain: "192.0.2.0/24", Kind: "cidr"}})
	if !ok || len(rules) != 2 || rules[0].Domain != "example.org" || rules[1].Kind != routing.KindCIDR {
		t.Fatal("domain and prefix not normalized")
	}
	for _, input := range []DomainRule{
		{Domain: "org", Kind: "subtree"}, {Domain: "example.org", Group: routing.GroupGame},
		{Domain: "example.org", Process: "app"}, {Domain: "example.org", Network: "udp"}, {Domain: "example.org", Port: 80},
	} {
		if _, ok := ParseRules([]DomainRule{input}); ok {
			t.Fatal("unsupported rule accepted")
		}
	}
}

type body string

func (b body) RoundTrip(r *http.Request) (*http.Response, error) {
	return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(string(b))), Header: make(http.Header), Request: r}, nil
}

func TestSourceDeduplicationAndPublicPinning(t *testing.T) {
	sources := []Source{{ID: "a", URL: "https://one.example.org/"}, {ID: "b", URL: "https://two.example.org/"}}
	options := subscription.FetchOptions{
		Transport: body("proxies:\n  - {name: test, type: trojan, server: node.example.org, port: 443, password: '" + rand.Text() + "'}\n"),
		LookupHost: func(_ context.Context, host string) ([]netip.Addr, error) {
			return []netip.Addr{netip.MustParseAddr("1.1.1.1")}, nil
		},
	}
	groups, outbounds, incomplete := LoadSources(t.Context(), sources, options)
	nodes := session.Aggregate(groups)
	if incomplete || len(outbounds) != 1 || len(nodes) != 1 || len(nodes[0].SourceIDs) != 2 || outbounds[0].Name != nodes[0].Node.Fingerprint {
		t.Fatal("source snapshot was not preserved during deduplication")
	}
	if outbounds[0].Fields["server"] != "1.1.1.1" || outbounds[0].Fields["sni"] != "node.example.org" {
		t.Fatal("public pin or TLS host missing")
	}
	options.LookupHost = func(_ context.Context, host string) ([]netip.Addr, error) {
		addr := "1.1.1.1"
		if host == "node.example.org" {
			addr = "127.0.0.1"
		}
		return []netip.Addr{netip.MustParseAddr(addr)}, nil
	}
	groups, outbounds, incomplete = LoadSources(t.Context(), sources, options)
	if !incomplete || len(outbounds) != 0 || len(session.Aggregate(groups)) != 0 {
		t.Fatal("private node address not rejected")
	}
}
