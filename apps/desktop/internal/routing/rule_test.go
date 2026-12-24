package routing

import (
	"errors"
	"testing"
)

func TestParseNormalizesCaseAndTrailingDot(t *testing.T) {
	rule, err := Parse("  Example.COM.  ", KindSubtree)
	if err != nil {
		t.Fatalf("Parse returned error: %v", err)
	}
	if rule.Domain != "example.com" {
		t.Fatalf("domain = %q, want %q", rule.Domain, "example.com")
	}
	if rule.Kind != KindSubtree {
		t.Fatalf("kind = %v, want subtree", rule.Kind)
	}
}

func TestParseIDNToPunycode(t *testing.T) {
	rule, err := Parse("例子.测试", KindExact)
	if err != nil {
		t.Fatalf("Parse returned error: %v", err)
	}
	if rule.Domain != "xn--fsqu00a.xn--0zwm56d" {
		t.Fatalf("domain = %q, want punycode ASCII", rule.Domain)
	}
}

func TestParseWildcardSelectsSubdomains(t *testing.T) {
	for _, input := range []string{"*.example.com", "*example.com"} {
		rule, err := Parse(input, KindExact)
		if err != nil {
			t.Fatalf("Parse(%q) returned error: %v", input, err)
		}
		if rule.Kind != KindSubdomains {
			t.Fatalf("Parse(%q) kind = %v, want subdomains", input, rule.Kind)
		}
		if rule.Domain != "example.com" {
			t.Fatalf("Parse(%q) domain = %q, want example.com", input, rule.Domain)
		}
	}
}

func TestMatchExact(t *testing.T) {
	rule, err := Parse("www.example.com", KindExact)
	if err != nil {
		t.Fatalf("Parse returned error: %v", err)
	}
	if !rule.Match("www.example.com") {
		t.Fatal("expected exact match on apex hostname")
	}
	if rule.Match("a.www.example.com") {
		t.Fatal("exact rule must not match a subdomain")
	}
	if rule.Match("example.com") {
		t.Fatal("exact rule must not match the parent domain")
	}
}

func TestMatchSubtree(t *testing.T) {
	rule, err := Parse("example.com", KindSubtree)
	if err != nil {
		t.Fatalf("Parse returned error: %v", err)
	}
	for _, host := range []string{"example.com", "www.example.com", "a.b.example.com"} {
		if !rule.Match(host) {
			t.Fatalf("subtree rule must match %q", host)
		}
	}
	if rule.Match("fakeexample.com") {
		t.Fatal("subtree rule must not match a label suffix without a dot boundary")
	}
	if rule.Match("notexample.com") {
		t.Fatal("subtree rule must not match an unrelated domain")
	}
}

func TestMatchSubdomains(t *testing.T) {
	rule, err := Parse("*.example.com", KindExact)
	if err != nil {
		t.Fatalf("Parse returned error: %v", err)
	}
	for _, host := range []string{"www.example.com", "a.b.example.com"} {
		if !rule.Match(host) {
			t.Fatalf("subdomain rule must match %q", host)
		}
	}
	if rule.Match("example.com") {
		t.Fatal("subdomain rule must not match the apex domain")
	}
	if rule.Match("fakeexample.com") {
		t.Fatal("subdomain rule must respect label boundaries")
	}
}

func TestMatchNormalizesHost(t *testing.T) {
	rule, err := Parse("example.com", KindSubtree)
	if err != nil {
		t.Fatalf("Parse returned error: %v", err)
	}
	if !rule.Match("WWW.EXAMPLE.COM.") {
		t.Fatal("host matching must fold case and drop a trailing dot")
	}
	if !rule.Match("例子.测试.example.com") {
		t.Fatal("host matching must not fold the rule label anyway")
	}
}

func TestParseRejectsPublicSuffixOnly(t *testing.T) {
	for _, input := range []string{"com", "co.uk", "ac.cn", "*.com"} {
		if _, err := Parse(input, KindSubtree); !errors.Is(err, ErrPublicSuffixOnly) {
			t.Fatalf("Parse(%q) error = %v, want ErrPublicSuffixOnly", input, err)
		}
	}
}

func TestParseRejectsInvalid(t *testing.T) {
	for _, input := range []string{"", "  ", "..", ".example.com", "exa_mple.com"} {
		if _, err := Parse(input, KindExact); err == nil {
			t.Fatalf("Parse(%q) = nil error, want rejection", input)
		}
	}
}

func TestParseUnknownKind(t *testing.T) {
	if _, err := Parse("example.com", Kind(99)); !errors.Is(err, ErrUnknownKind) {
		t.Fatalf("Parse with unknown kind error = %v, want ErrUnknownKind", err)
	}
}

func TestParseKind(t *testing.T) {
	cases := map[string]Kind{
		"":         KindExact,
		"exact":    KindExact,
		"subtree":  KindSubtree,
		"suffix":   KindSubtree,
		"wildcard": KindSubdomains,
	}
	for input, want := range cases {
		got, err := ParseKind(input)
		if err != nil {
			t.Fatalf("ParseKind(%q) returned error: %v", input, err)
		}
		if got != want {
			t.Fatalf("ParseKind(%q) = %v, want %v", input, got, want)
		}
	}
}
