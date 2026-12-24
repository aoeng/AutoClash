package main

import (
	"autoclash/apps/desktop/internal/routing"
	"slices"
	"time"
)

type temporaryRule struct {
	Host  string    `json:"host"`
	Until time.Time `json:"until"`
}

// Suggestions are limited to normalized hosts actually observed in this
// session. Never generate requests to failed domains on the user's behalf.
func suggestTemporary(current state, host string, now time.Time) []temporaryRule {
	if current.Node == nil || len(current.Temporary) >= 32 || !slices.ContainsFunc(current.Failures, func(f failure) bool { return f.Host == host && f.Count >= 2 }) {
		return nil
	}
	rule, err := routing.Parse(host, routing.KindExact)
	if err != nil || rule.Kind != routing.KindExact || rule.Domain != host {
		return nil
	}
	if slices.ContainsFunc(current.Temporary, func(r temporaryRule) bool { return r.Host == host }) {
		return nil
	}
	return append(slices.Clone(current.Temporary), temporaryRule{host, now.Add(30 * time.Minute)})
}
func effectiveRules(base []routing.Rule, temporary []temporaryRule, now time.Time) ([]routing.Rule, []temporaryRule) {
	if len(temporary) == 0 {
		return base, nil
	}
	rules := slices.Clone(base)
	var retained []temporaryRule
	matcher := routing.NewMatcher(base)
	for _, item := range temporary {
		if !item.Until.After(now) {
			continue
		}
		if _, covered := matcher.Match(item.Host); covered {
			continue
		}
		rule, err := routing.Parse(item.Host, routing.KindExact)
		if err != nil || rule.Kind != routing.KindExact {
			continue
		}
		rule.Group = routing.GroupProxy
		rules = append(rules, rule)
		retained = append(retained, item)
	}
	return rules, retained
}
