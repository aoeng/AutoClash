// Package routing normalizes destination and application routing rules.
package routing

import (
	"errors"
	"net/netip"
	"regexp"
	"strings"

	"golang.org/x/net/idna"
	"golang.org/x/net/publicsuffix"
)

var (
	// ErrEmptyDomain reports a blank rule input.
	ErrEmptyDomain = errors.New("domain is empty")
	// ErrInvalidDomain reports input that cannot be normalized to a valid
	// domain name.
	ErrInvalidDomain = errors.New("domain is not a valid domain name")
	// ErrPublicSuffixOnly reports input that names only a public suffix, such
	// as "com" or "co.uk", which would cover every domain sharing that suffix.
	ErrPublicSuffixOnly = errors.New("domain only names a public suffix")
	// ErrUnknownKind reports a rule kind that is not supported.
	ErrUnknownKind = errors.New("unknown rule kind")
)

// Kind describes the destination set a Rule covers.
type Kind uint8

const (
	// KindExact matches only the apex hostname.
	KindExact Kind = iota
	// KindSubtree matches the apex hostname and every deeper subdomain.
	KindSubtree
	// KindSubdomains matches every subdomain but not the apex hostname.
	KindSubdomains
	// KindCIDR covers a single IP address or a network prefix.
	KindCIDR
	KindGFWList
)

// ParseKind maps a textual rule kind to Kind. An empty value selects exact
// matching, which is the default for a bare hostname.
func ParseKind(value string) (Kind, error) {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "", "exact", "domain":
		return KindExact, nil
	case "subtree", "suffix":
		return KindSubtree, nil
	case "subdomains", "subdomain", "wildcard":
		return KindSubdomains, nil
	case "cidr":
		return KindCIDR, nil
	case "gfwlist":
		return KindGFWList, nil
	default:
		return KindExact, ErrUnknownKind
	}
}

func (k Kind) String() string {
	switch k {
	case KindExact:
		return "exact"
	case KindSubtree:
		return "subtree"
	case KindSubdomains:
		return "subdomains"
	case KindCIDR:
		return "cidr"
	case KindGFWList:
		return "gfwlist"
	default:
		return "unknown"
	}
}

// Rule holds either a normalized hostname or a masked IP prefix.
type Rule struct {
	Domain  string
	Prefix  netip.Prefix
	Kind    Kind
	Group   Group
	Process string
	Network string
	Port    uint16
}

var windowsProcessName = regexp.MustCompile(`(?i)^[\p{L}\p{N}_. -]+\.exe$`)

// ParseProcessRule normalizes a Windows executable name and its optional
// destination constraints. It accepts basenames only.
func ParseProcessRule(process, domain string, kind Kind, network string, port uint16) (Rule, error) {
	process = strings.ToLower(strings.TrimSpace(process))
	if len(process) > 255 || !windowsProcessName.MatchString(process) {
		return Rule{}, errors.New("invalid Windows executable name")
	}
	if network != "" && network != "tcp" && network != "udp" {
		return Rule{}, errors.New("unknown transport protocol")
	}
	rule := Rule{Kind: kind}
	if strings.TrimSpace(domain) != "" || kind == KindCIDR {
		var err error
		rule, err = Parse(domain, kind)
		if err != nil {
			return Rule{}, err
		}
	}
	rule.Process, rule.Network, rule.Port = process, network, port
	return rule, nil
}

type Group string

const (
	GroupProxy    Group = "proxy"
	GroupGame     Group = "game"
	GroupDownload Group = "download"
)

// Parse normalizes a destination. A leading "*." or "*" selects subdomains.
func Parse(raw string, kind Kind) (Rule, error) {
	if kind == KindGFWList && raw == "gfwlist.invalid" {
		return Rule{Kind: kind, Domain: raw}, nil
	}
	if kind > KindCIDR {
		return Rule{}, ErrUnknownKind
	}
	text := strings.TrimSpace(raw)
	if text == "" {
		return Rule{}, ErrEmptyDomain
	}
	if kind == KindCIDR {
		prefix, err := netip.ParsePrefix(text)
		if err != nil {
			addr, err := netip.ParseAddr(text)
			if err != nil || addr.Zone() != "" {
				return Rule{}, errors.New("invalid destination address")
			}
			prefix = netip.PrefixFrom(addr, addr.BitLen())
		}
		if prefix.Addr().Is4In6() {
			return Rule{}, errors.New("use native IPv4 prefix")
		}
		return Rule{Prefix: prefix.Masked(), Kind: kind}, nil
	}
	switch {
	case strings.HasPrefix(text, "*."):
		kind = KindSubdomains
		text = text[2:]
	case strings.HasPrefix(text, "*"):
		kind = KindSubdomains
		text = text[1:]
	}
	domain, err := normalizeDomain(text)
	if err != nil {
		return Rule{}, err
	}
	return Rule{Domain: domain, Kind: kind}, nil
}

// Match reports whether host is covered by the rule. The host is normalized
// with the same rules as the rule domain; an un-normalizable host never
// matches.
func (r Rule) Match(host string) bool {
	if r.Kind == KindCIDR {
		addr, err := netip.ParseAddr(strings.TrimSpace(host))
		return err == nil && r.Prefix.Contains(addr)
	}
	normalized, err := normalizeDestination(host)
	if err != nil {
		return false
	}
	return r.matchDomain(normalized)
}

func (r Rule) matchDomain(host string) bool {
	switch r.Kind {
	case KindGFWList:
		match, _ := GFWListMatch(host)
		return match
	case KindExact:
		return host == r.Domain
	case KindSubtree:
		return host == r.Domain || isSubdomain(host, r.Domain)
	case KindSubdomains:
		return isSubdomain(host, r.Domain)
	default:
		return false
	}
}

func isSubdomain(host, domain string) bool {
	return strings.HasSuffix(host, "."+domain)
}

func normalizeDomain(text string) (string, error) {
	ascii, err := normalizeDestination(text)
	if err != nil {
		return "", err
	}
	publicSuffix, _ := publicsuffix.PublicSuffix(ascii)
	if publicSuffix == ascii {
		return "", ErrPublicSuffixOnly
	}
	return ascii, nil
}

// A built-in list may name a hosting service such as github.io. Keep
// rejecting public suffixes in user rules and registry suffixes everywhere.
func normalizeDestination(text string) (string, error) {
	cleaned := strings.TrimRight(strings.ToLower(strings.TrimSpace(text)), ".")
	if cleaned == "" {
		return "", ErrEmptyDomain
	}
	if strings.HasPrefix(cleaned, ".") || strings.Contains(cleaned, "..") {
		return "", ErrInvalidDomain
	}

	ascii, err := idna.Lookup.ToASCII(cleaned)
	if err != nil {
		return "", ErrInvalidDomain
	}
	ascii = strings.TrimRight(strings.ToLower(ascii), ".")
	if ascii == "" {
		return "", ErrEmptyDomain
	}

	publicSuffix, icann := publicsuffix.PublicSuffix(ascii)
	if publicSuffix == ascii && (icann || !strings.Contains(ascii, ".")) {
		return "", ErrPublicSuffixOnly
	}
	return ascii, nil
}
