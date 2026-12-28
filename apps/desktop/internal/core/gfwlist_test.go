package core

import (
	"slices"
	"testing"

	"autoclash/apps/desktop/internal/routing"
)

func TestGFWListPriority(t *testing.T) {
	list, err := routing.Parse("gfwlist.invalid", routing.KindGFWList)
	if err != nil {
		t.Fatal(err)
	}
	for _, compile := range []func([]routing.Rule, string) []string{compileRules, compileGroupedRules} {
		rules := compile([]routing.Rule{list}, "AUTO")
		exception := slices.Index(rules, "DOMAIN-SUFFIX,dl.google.com,DIRECT")
		domain := slices.Index(rules, "DOMAIN-SUFFIX,github.com,AUTO")
		if exception < 0 || domain <= exception || rules[len(rules)-1] != "MATCH,DIRECT" {
			t.Fatal("GFWList exception, domain or default route missing")
		}
	}
	if proxy, direct := routing.GFWListMatch("api.github.com"); !proxy || direct {
		t.Fatal("proxy suffix lost")
	}
	if !list.Match("example.github.io") || !list.Match("github.io") {
		t.Fatal("hosting service dropped from built-in list")
	}
	if _, err := routing.Parse("github.io", routing.KindSubtree); err == nil {
		t.Fatal("ordinary rules must keep rejecting public suffixes")
	}
	if proxy, direct := routing.GFWListMatch("dl.google.com"); proxy || !direct {
		t.Fatal("direct exception lost")
	}
}
