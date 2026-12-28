package routing

import (
	"net/netip"
	"strings"
)

// Match is the result of a single Matcher evaluation.
type Match struct {
	Rule  Rule
	Index int
}

// Matcher holds an ordered set of rules and returns the first rule covering a
// hostname or IP address. Rule order is caller defined.
type Matcher struct {
	rules []Rule
}

// NewMatcher selects rules that can be evaluated with only a destination.
func NewMatcher(rules []Rule) *Matcher {
	compiled := make([]Rule, 0, len(rules))
	for _, rule := range rules {
		if rule.Process != "" || rule.Domain == "" && !rule.Prefix.IsValid() {
			continue
		}
		compiled = append(compiled, rule)
	}
	return &Matcher{rules: compiled}
}

// Rules returns the compiled rules in their evaluation order.
func (m *Matcher) Rules() []Rule {
	return append([]Rule(nil), m.rules...)
}

// Match returns the first rule covering host. It reports false when no rule
// matches or host cannot be normalized.
func (m *Matcher) Match(host string) (Match, bool) {
	if addr, err := netip.ParseAddr(strings.TrimSpace(host)); err == nil {
		for index, rule := range m.rules {
			if rule.Prefix.Contains(addr) {
				return Match{Rule: rule, Index: index}, true
			}
		}
		return Match{}, false
	}
	normalized, err := normalizeDestination(host)
	if err != nil {
		return Match{}, false
	}
	for index, rule := range m.rules {
		if rule.Kind == KindGFWList {
			if hit, direct := GFWListMatch(normalized); direct {
				return Match{}, false
			} else if hit {
				return Match{Rule: rule, Index: index}, true
			}
			continue
		}
		if rule.matchDomain(normalized) {
			return Match{Rule: rule, Index: index}, true
		}
	}
	return Match{}, false
}
