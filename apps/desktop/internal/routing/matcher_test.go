package routing

import "testing"

func compile(t *testing.T, raw string, kind Kind) Rule {
	t.Helper()
	rule, err := Parse(raw, kind)
	if err != nil {
		t.Fatalf("Parse(%q) returned error: %v", raw, err)
	}
	return rule
}

func TestMatcherReturnsFirstMatchInOrder(t *testing.T) {
	matcher := NewMatcher([]Rule{
		compile(t, "example.com", KindExact),
		compile(t, "example.com", KindSubtree),
	})

	match, ok := matcher.Match("www.example.com")
	if !ok {
		t.Fatal("expected a match for www.example.com")
	}
	if match.Index != 1 {
		t.Fatalf("index = %d, want 1 (the subtree rule)", match.Index)
	}
	if match.Rule.Kind != KindSubtree {
		t.Fatalf("matched kind = %v, want subtree", match.Rule.Kind)
	}
}

func TestMatcherReportsNoMatch(t *testing.T) {
	matcher := NewMatcher([]Rule{compile(t, "example.com", KindSubtree)})
	if _, ok := matcher.Match("unrelated.org"); ok {
		t.Fatal("expected no match for unrelated.org")
	}
	if _, ok := matcher.Match("com"); ok {
		t.Fatal("expected no match for a public-suffix hostname")
	}
}

func TestMatcherDiscardsBlankRules(t *testing.T) {
	matcher := NewMatcher([]Rule{{Domain: "", Kind: KindExact}})
	if got := len(matcher.Rules()); got != 0 {
		t.Fatalf("Rules() length = %d, want 0", got)
	}
}

func TestNewMatcherDoesNotMutateInput(t *testing.T) {
	input := []Rule{compile(t, "example.com", KindSubtree)}
	NewMatcher(input)
	input[0].Domain = "changed.example"
	if input[0].Domain != "changed.example" {
		t.Fatal("matcher construction unexpectedly prevented input reuse")
	}
}
