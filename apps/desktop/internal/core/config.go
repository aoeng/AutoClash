// Package core generates Mihomo runtime configuration and talks to its local
// control API. It is the desktop service's adapter for the proxy data plane;
// it never starts or manages the operating-system VPN interface itself.
package core

import (
	"regexp"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"

	"autoclash/apps/desktop/internal/routing"
)

// Outbound is one proxy server to emit in the generated configuration.
// Fields carries the full Mihomo proxy object, including protocol-specific
// credentials. It is memory-only and must never be logged or persisted.
type Outbound struct {
	Name   string
	Fields map[string]any
}

// Config is the deterministic input for generated Mihomo configuration.
type Config struct {
	// SystemProxyPort selects a loopback HTTP/SOCKS proxy with TUN disabled.
	SystemProxyPort    int
	Controller         string
	ControllerPipe     string
	Secret             string
	TunnelDevice       string
	DisableTUN         bool
	Grouped            bool
	ProbeOnly          bool
	ProbeKey           string
	InterfaceName      string
	GroupMembers       map[routing.Group][]string
	SelectorName       string
	DefaultNameservers []string
	Outbounds          []Outbound
	Rules              []routing.Rule
}

type tunSection struct {
	Enable              bool     `yaml:"enable"`
	Device              string   `yaml:"device,omitempty"`
	Stack               string   `yaml:"stack,omitempty"`
	DNSHijack           []string `yaml:"dns-hijack,omitempty"`
	AutoRoute           bool     `yaml:"auto-route"`
	AutoDetectInterface bool     `yaml:"auto-detect-interface"`
}

type dnsSection struct {
	Enable            bool     `yaml:"enable"`
	Listen            string   `yaml:"listen,omitempty"`
	EnhancedMode      string   `yaml:"enhanced-mode,omitempty"`
	DefaultNameserver []string `yaml:"default-nameserver,omitempty"`
	Nameservers       []string `yaml:"nameserver,omitempty"`
	FakeIPFilter      []string `yaml:"fake-ip-filter,omitempty"`
	IPv6              bool     `yaml:"ipv6,omitempty"`
}

type proxyGroup struct {
	Name    string   `yaml:"name"`
	Type    string   `yaml:"type"`
	Proxies []string `yaml:"proxies"`
}

type document struct {
	MixedPort          int              `yaml:"mixed-port,omitempty"`
	BindAddress        string           `yaml:"bind-address,omitempty"`
	AllowLAN           bool             `yaml:"allow-lan"`
	Mode               string           `yaml:"mode"`
	LogLevel           string           `yaml:"log-level"`
	IPv6               bool             `yaml:"ipv6"`
	ExternalController string           `yaml:"external-controller,omitempty"`
	ControllerPipe     string           `yaml:"external-controller-pipe,omitempty"`
	Secret             string           `yaml:"secret,omitempty"`
	FindProcessMode    string           `yaml:"find-process-mode,omitempty"`
	TUN                tunSection       `yaml:"tun"`
	DNS                dnsSection       `yaml:"dns"`
	Proxies            []map[string]any `yaml:"proxies,omitempty"`
	ProxyGroups        []proxyGroup     `yaml:"proxy-groups"`
	Rules              []string         `yaml:"rules"`
	Profile            map[string]bool  `yaml:"profile,omitempty"`
	Authentication     []string         `yaml:"authentication,omitempty"`
	InterfaceName      string           `yaml:"interface-name,omitempty"`
}

// Generate returns a Mihomo configuration that enables TUN, applies compiled
// domain rules, exposes a select group and always falls back to DIRECT.
func Generate(config Config) ([]byte, error) {
	if config.SelectorName == "" {
		config.SelectorName = "proxy"
	}
	nameservers := config.DefaultNameservers
	if len(nameservers) == 0 {
		nameservers = []string{"223.5.5.5"}
	}

	outboundNames := make([]string, 0, len(config.Outbounds))
	proxies := make([]map[string]any, 0, len(config.Outbounds))
	for _, outbound := range config.Outbounds {
		fields := clone(outbound.Fields)
		fields["name"] = outbound.Name
		proxies = append(proxies, fields)
		outboundNames = append(outboundNames, outbound.Name)
	}

	groupProxies := append([]string{"DIRECT"}, outboundNames...)

	document := document{
		Mode:               "rule",
		LogLevel:           "warning",
		IPv6:               true,
		ExternalController: config.Controller,
		ControllerPipe:     config.ControllerPipe,
		Secret:             config.Secret,
		InterfaceName:      config.InterfaceName,
		TUN: tunSection{
			Enable:              true,
			Stack:               "mixed",
			DNSHijack:           []string{"any:53"},
			AutoRoute:           true,
			AutoDetectInterface: true,
		},
		DNS: dnsSection{
			Enable:            true,
			EnhancedMode:      "fake-ip",
			DefaultNameserver: nameservers,
		},
		Proxies: proxies,
		ProxyGroups: []proxyGroup{{
			Name:    config.SelectorName,
			Type:    "select",
			Proxies: groupProxies,
		}},
	}
	if config.TunnelDevice != "" {
		document.FindProcessMode = "off"
		document.TUN.Device = config.TunnelDevice
		document.TUN.DNSHijack = []string{"any:53", "tcp://any:53"}
		document.DNS.Nameservers = []string{"system"}
		document.DNS.DefaultNameserver = document.DNS.Nameservers
		document.DNS.FakeIPFilter = []string{"+.lan", "+.local", "+.localhost", "+.msftconnecttest.com", "+.msftncsi.com"}
		document.DNS.IPv6 = true
	}
	if config.Grouped {
		document.Profile = map[string]bool{"store-selected": false}
		if config.GroupMembers != nil {
			document.ProxyGroups[0].Proxies = append([]string{"DIRECT"}, config.GroupMembers[routing.GroupProxy]...)
		}
		for _, group := range []routing.Group{routing.GroupGame, routing.GroupDownload} {
			document.ProxyGroups = append(document.ProxyGroups, proxyGroup{
				Name: SelectorName(group, config.SelectorName), Type: "select", Proxies: append([]string{"DIRECT"}, config.GroupMembers[group]...),
			})
		}
		document.Rules = compileGroupedRules(config.Rules, config.SelectorName)
		if config.TunnelDevice != "" {
			for _, rule := range config.Rules {
				if rule.Process != "" {
					document.FindProcessMode = "strict"
					break
				}
			}
		}
	} else {
		document.Rules = compileRules(config.Rules, config.SelectorName)
	}
	if config.DisableTUN {
		document.TUN.Enable = false
		document.TUN.AutoRoute = false
		document.TUN.AutoDetectInterface = false
	}
	if config.SystemProxyPort > 0 {
		document.MixedPort = config.SystemProxyPort
		document.BindAddress = "127.0.0.1"
		document.FindProcessMode = "off"
		document.TUN = tunSection{}
		document.DNS = dnsSection{}
	}
	if config.ProbeOnly {
		document.Authentication = []string{"probe:" + config.ProbeKey}
		// Mihomo skips an unsupported UDP selector. Never score a successful
		// DIRECT fallback as a reply from the candidate in this isolated engine.
		document.Rules = []string{"MATCH," + config.SelectorName, "MATCH,REJECT"}
		document.Profile = map[string]bool{"store-selected": false}
		if config.InterfaceName != "" && len(config.DefaultNameservers) > 0 {
			document.DNS = dnsSection{Enable: true, DefaultNameserver: nameservers, Nameservers: nameservers}
		}
	}
	return yaml.Marshal(document)
}

func SelectorName(group routing.Group, base string) string {
	switch group {
	case routing.GroupGame:
		return base + "-Game"
	case routing.GroupDownload:
		return base + "-Download"
	default:
		return base
	}
}

func localDirectRules() []string {
	return []string{
		"IP-CIDR,127.0.0.0/8,DIRECT,no-resolve",
		"IP-CIDR,10.0.0.0/8,DIRECT,no-resolve",
		"IP-CIDR,172.16.0.0/12,DIRECT,no-resolve",
		"IP-CIDR,192.168.0.0/16,DIRECT,no-resolve",
		"IP-CIDR,169.254.0.0/16,DIRECT,no-resolve",
		"IP-CIDR6,::1/128,DIRECT,no-resolve",
		"IP-CIDR6,fc00::/7,DIRECT,no-resolve",
		"IP-CIDR6,fe80::/10,DIRECT,no-resolve",
	}
}

func compileGroupedRules(rules []routing.Rule, policy string) []string {
	lines := localDirectRules()
	for _, rule := range rules {
		name := SelectorName(rule.Group, policy)
		if rule.Kind == routing.KindGFWList {
			lines = routing.AppendGFWList(lines, policy)
		} else if rule.Process != "" {
			lines = append(lines, compileProcessRule(rule, name))
		} else if line, ok := compileRule(rule, name); ok {
			lines = append(lines, line)
		}
	}
	return append(lines, "MATCH,DIRECT")
}

func compileProcessRule(rule routing.Rule, policy string) string {
	parts := []string{"PROCESS-NAME," + rule.Process}
	if rule.Domain != "" || rule.Kind == routing.KindCIDR {
		target, ok := destinationCondition(rule)
		if !ok {
			return ""
		}
		if rule.Kind == routing.KindCIDR {
			target += ",no-resolve"
		}
		parts = append(parts, target)
	}
	if rule.Network != "" {
		parts = append(parts, "NETWORK,"+rule.Network)
	}
	if rule.Port != 0 {
		parts = append(parts, "DST-PORT,"+strconv.Itoa(int(rule.Port)))
	}
	if len(parts) == 1 {
		return parts[0] + "," + policy
	}
	return "AND,((" + strings.Join(parts, "),(") + "))," + policy
}

func compileRules(rules []routing.Rule, policy string) []string {
	lines := make([]string, 0, len(rules)+1)
	for _, rule := range rules {
		if rule.Kind == routing.KindCIDR && rule.Process == "" {
			lines = localDirectRules()
			break
		}
	}
	for _, rule := range rules {
		if rule.Process != "" {
			continue
		}
		if rule.Kind == routing.KindGFWList {
			lines = routing.AppendGFWList(lines, policy)
			continue
		}
		line, ok := compileRule(rule, policy)
		if !ok {
			continue
		}
		lines = append(lines, line)
	}
	lines = append(lines, "MATCH,DIRECT")
	return lines
}

func compileRule(rule routing.Rule, policy string) (string, bool) {
	target, ok := destinationCondition(rule)
	if !ok {
		return "", false
	}
	line := target + "," + policy
	if rule.Kind == routing.KindCIDR {
		line += ",no-resolve"
	}
	return line, true
}

func destinationCondition(rule routing.Rule) (string, bool) {
	switch rule.Kind {
	case routing.KindExact:
		return "DOMAIN," + rule.Domain, true
	case routing.KindSubtree:
		return "DOMAIN-SUFFIX," + rule.Domain, true
	case routing.KindSubdomains:
		return "DOMAIN-REGEX," + subdomainRegex(rule.Domain), true
	case routing.KindCIDR:
		if !rule.Prefix.IsValid() {
			return "", false
		}
		if rule.Prefix.Addr().Is6() {
			return "IP-CIDR6," + rule.Prefix.String(), true
		}
		return "IP-CIDR," + rule.Prefix.String(), true
	default:
		return "", false
	}
}

func subdomainRegex(domain string) string {
	return "^.+" + `\.` + regexp.QuoteMeta(domain) + "$"
}

func clone(fields map[string]any) map[string]any {
	cloned := make(map[string]any, len(fields))
	for key, value := range fields {
		cloned[key] = value
	}
	return cloned
}
