package core

import (
	"slices"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	"autoclash/apps/desktop/internal/routing"
)

func TestProbeOnlyRejectsUnmatchedTraffic(t *testing.T) {
	data, err := Generate(Config{SelectorName: "sample", ProbeOnly: true, SystemProxyPort: 12345})
	if err != nil {
		t.Fatal(err)
	}
	var cfg document
	if yaml.Unmarshal(data, &cfg) != nil || !slices.Equal(cfg.Rules, []string{"MATCH,sample", "MATCH,REJECT"}) {
		t.Fatal("an unsupported probe could fall back to DIRECT")
	}
}

func TestGenerateGroupedDomainRules(t *testing.T) {
	data, err := Generate(Config{
		SelectorName: "AutoClash", Grouped: true,
		Rules: []routing.Rule{
			{Domain: "game.example.com", Kind: routing.KindExact, Group: routing.GroupGame},
			{Domain: "cdn.example.com", Kind: routing.KindSubtree, Group: routing.GroupDownload},
			{Domain: "example.com", Kind: routing.KindSubtree},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	var cfg document
	if err := yaml.Unmarshal(data, &cfg); err != nil {
		t.Fatal(err)
	}
	if len(cfg.ProxyGroups) != 3 || cfg.Profile["store-selected"] {
		t.Fatal("expected three selectors with persisted engine selection disabled")
	}
	for _, group := range cfg.ProxyGroups {
		if group.Type != "select" || !slices.Equal(group.Proxies, []string{"DIRECT"}) {
			t.Fatalf("unexpected empty selector: %v", group)
		}
	}
	want := []string{
		"DOMAIN,game.example.com,AutoClash-Game",
		"DOMAIN-SUFFIX,cdn.example.com,AutoClash-Download",
		"DOMAIN-SUFFIX,example.com,AutoClash",
		"MATCH,DIRECT",
	}
	if len(cfg.Rules) <= len(want) || !strings.HasSuffix(cfg.Rules[0], ",DIRECT,no-resolve") ||
		!slices.Equal(cfg.Rules[len(cfg.Rules)-len(want):], want) {
		t.Fatalf("unexpected rule order: %v", cfg.Rules)
	}
}

func TestGenerateProcessRule(t *testing.T) {
	rule, err := routing.ParseProcessRule("Game.EXE", "*.example.com", routing.KindExact, "udp", 27015)
	if err != nil {
		t.Fatal(err)
	}
	rule.Group = routing.GroupGame
	data, err := Generate(Config{Grouped: true, SelectorName: "AutoClash", TunnelDevice: "test", Rules: []routing.Rule{rule}})
	if err != nil {
		t.Fatal(err)
	}
	var cfg document
	if err := yaml.Unmarshal(data, &cfg); err != nil {
		t.Fatal(err)
	}
	want := "AND,((PROCESS-NAME,game.exe),(DOMAIN-REGEX,^.+\\.example\\.com$),(NETWORK,udp),(DST-PORT,27015)),AutoClash-Game"
	if cfg.FindProcessMode != "strict" || !slices.Contains(cfg.Rules, want) {
		t.Fatalf("unexpected process matching configuration: %s, %v", cfg.FindProcessMode, cfg.Rules)
	}
	if _, err := routing.ParseProcessRule("game,exe", "", routing.KindExact, "", 0); err == nil {
		t.Fatal("executable name with a rule delimiter was accepted")
	}
}

func TestGenerateEmitsTunAndSelectorGroup(t *testing.T) {
	data, err := Generate(Config{
		Controller:   "127.0.0.1:9090",
		SelectorName: "proxy",
		Outbounds: []Outbound{
			{
				Name: "东京",
				Fields: map[string]any{
					"type":   "trojan",
					"server": "tokyo.example",
					"port":   443,
				},
			},
		},
	})
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}

	var doc map[string]any
	if err := yaml.Unmarshal(data, &doc); err != nil {
		t.Fatalf("unmarshal generated yaml: %v", err)
	}

	tun, ok := doc["tun"].(map[string]any)
	if !ok || tun["enable"] != true {
		t.Fatalf("tun block = %#v", doc["tun"])
	}
	if doc["external-controller"] != "127.0.0.1:9090" {
		t.Fatalf("external-controller = %#v", doc["external-controller"])
	}

	groups := doc["proxy-groups"].([]any)
	group := groups[0].(map[string]any)
	if group["type"] != "select" {
		t.Fatalf("proxy group type = %#v", group["type"])
	}
	proxies := group["proxies"].([]any)
	if proxies[0] != "DIRECT" {
		t.Fatalf("first group proxy = %#v, want DIRECT", proxies[0])
	}
}

func TestGenerateCompilesRuleKinds(t *testing.T) {
	exact, _ := routing.Parse("www.example.com", routing.KindExact)
	subtree, _ := routing.Parse("example.com", routing.KindSubtree)
	subdomains, _ := routing.Parse("*.example.com", routing.KindExact)

	data, err := Generate(Config{
		SelectorName: "proxy",
		Rules:        []routing.Rule{exact, subtree, subdomains},
	})
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	text := string(data)

	if !strings.Contains(text, "DOMAIN,www.example.com,proxy") {
		t.Fatalf("missing exact rule:\n%s", text)
	}
	if !strings.Contains(text, "DOMAIN-SUFFIX,example.com,proxy") {
		t.Fatalf("missing subtree rule:\n%s", text)
	}
	if !strings.Contains(text, "DOMAIN-REGEX,^.+\\.example\\.com$,proxy") {
		t.Fatalf("missing subdomain regex rule:\n%s", text)
	}
	if !strings.HasSuffix(strings.TrimSpace(text), "MATCH,DIRECT") {
		t.Fatalf("missing MATCH,DIRECT tail:\n%s", text)
	}
}

func TestGenerateWithoutOutboundsStillTerminatesDirect(t *testing.T) {
	data, err := Generate(Config{SelectorName: "proxy"})
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}

	var doc map[string]any
	if err := yaml.Unmarshal(data, &doc); err != nil {
		t.Fatalf("unmarshal generated yaml: %v", err)
	}
	groups := doc["proxy-groups"].([]any)
	proxies := groups[0].(map[string]any)["proxies"].([]any)
	if len(proxies) != 1 || proxies[0] != "DIRECT" {
		t.Fatalf("proxy group = %#v, want DIRECT only", proxies)
	}
}

func TestGenerateEmitsControllerSecretInFile(t *testing.T) {
	data, err := Generate(Config{Secret: "s3cr3t"})
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	if !strings.Contains(string(data), "s3cr3t") {
		t.Fatalf("secret must reach the engine via the config file:\n%s", data)
	}
}
