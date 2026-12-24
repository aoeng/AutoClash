// Package subscription parses a restricted subset of commonly used
// subscription formats into normalized proxy nodes. It deliberately extracts
// only address, port and identity fields and never stores upstream routing,
// DNS or script content.
package subscription

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"regexp"
	"strconv"
	"strings"

	"autoclash/apps/desktop/internal/region"
)

// MaximumSubscriptionBytes bounds how much subscription content is accepted.
// Oversized input is rejected before any parsing starts.
const MaximumSubscriptionBytes = 4 << 20

var (
	ErrEmptySubscription    = errors.New("subscription content is empty")
	ErrOversized            = errors.New("subscription content exceeds the size limit")
	ErrUnsupportedFormat    = errors.New("unsupported subscription format")
	ErrNoSupportedNodes     = errors.New("subscription contains no supported nodes")
	errInvalidServerAddress = errors.New("node server address is invalid or forbidden")
)

// Format describes the detected top-level subscription encoding.
type Format int

const (
	FormatUnknown Format = iota
	FormatText
	FormatBase64
	FormatClashYAML
)

func (format Format) String() string {
	switch format {
	case FormatText:
		return "text"
	case FormatBase64:
		return "base64"
	case FormatClashYAML:
		return "clash-yaml"
	default:
		return "unknown"
	}
}

// Node is the normalized subset of a proxy node definition. Secrets are never
// retained as fields; Fingerprint is a stable hash of identity and transport
// parameters, not the credentials themselves.
type Node struct {
	Name        string `json:"name"`
	Type        string `json:"type"`
	Server      string `json:"server"`
	Port        int    `json:"port"`
	Fingerprint string `json:"fingerprint"`
	Country     string `json:"country,omitempty"`
	City        string `json:"city,omitempty"`
}

var supportedProtocols = map[string]bool{
	"ss":        true,
	"vmess":     true,
	"vless":     true,
	"trojan":    true,
	"hysteria":  true,
	"hysteria2": true,
	"tuic":      true,
}

var defaultPorts = map[string]int{
	"ss":        8388,
	"vmess":     80,
	"vless":     443,
	"trojan":    443,
	"hysteria":  443,
	"hysteria2": 443,
	"tuic":      443,
}

// Detect returns the best-effort top-level format of the subscription data.
func Detect(data []byte) Format {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 {
		return FormatUnknown
	}
	if looksLikeClashYAML(trimmed) {
		return FormatClashYAML
	}
	if decoded, ok := decodeBase64Text(trimmed); ok && containsNodeURI(decoded) {
		return FormatBase64
	}
	if containsNodeURI(trimmed) {
		return FormatText
	}
	return FormatUnknown
}

// Parse normalizes subscription content into deduplicated nodes. Format and
// field errors are surfaced; individual unsupported or invalid entries are
// skipped instead of failing the remaining list.
func Parse(data []byte) ([]Node, error) {
	if len(data) > MaximumSubscriptionBytes {
		return nil, ErrOversized
	}
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 {
		return nil, ErrEmptySubscription
	}

	switch Detect(data) {
	case FormatClashYAML:
		return parseClashYAML(trimmed)
	case FormatBase64:
		decoded, _ := decodeBase64Text(trimmed)
		return parseNodeLines(decoded)
	case FormatText:
		return parseNodeLines(trimmed)
	default:
		return nil, ErrUnsupportedFormat
	}
}

// Dedupe keeps the first occurrence of each node and preserves input order.
func Dedupe(nodes []Node) []Node {
	seen := make(map[string]struct{}, len(nodes))
	result := make([]Node, 0, len(nodes))
	for _, node := range nodes {
		if _, exists := seen[node.Fingerprint]; exists {
			continue
		}
		seen[node.Fingerprint] = struct{}{}
		result = append(result, node)
	}
	return result
}

// buildNode validates the normalized fields and produces a Node with a stable
// fingerprint. The second return reports whether the entry was accepted.
func buildNode(typ, name, server string, port int, signature string) (Node, bool) {
	typ = strings.ToLower(strings.TrimSpace(typ))
	normalizedServer := normalizeHost(server)
	if !supportedProtocols[typ] || validateServer(normalizedServer) != nil ||
		port < 1 || port > 65535 {
		return Node{}, false
	}
	if strings.TrimSpace(name) == "" {
		name = normalizedServer
	}
	node := Node{
		Name:        strings.TrimSpace(name),
		Type:        typ,
		Server:      normalizedServer,
		Port:        port,
		Fingerprint: fingerprint(signature),
	}
	node.Country, node.City = region.Infer(node.Name)
	return node, true
}

func fingerprint(signature string) string {
	sum := sha256.Sum256([]byte(signature))
	return hex.EncodeToString(sum[:])
}

func normalizeHost(host string) string {
	return strings.ToLower(strings.TrimSuffix(strings.TrimSpace(host), "."))
}

func parseNodeLines(text []byte) ([]Node, error) {
	var nodes []Node
	seen := make(map[string]struct{})
	for _, line := range strings.Split(string(text), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		node, ok := parseNodeURI(line)
		if !ok {
			continue
		}
		if _, exists := seen[node.Fingerprint]; exists {
			continue
		}
		seen[node.Fingerprint] = struct{}{}
		nodes = append(nodes, node)
	}
	if len(nodes) == 0 {
		return nil, ErrNoSupportedNodes
	}
	return nodes, nil
}

func containsNodeURI(data []byte) bool {
	for _, line := range strings.Split(string(data), "\n") {
		if isNodeURILine(strings.TrimSpace(line)) {
			return true
		}
	}
	return false
}

func isNodeURILine(line string) bool {
	index := strings.Index(line, "://")
	if index <= 0 {
		return false
	}
	protocol := strings.ToLower(line[:index])
	return protocol == "hy2" || supportedProtocols[protocol]
}

func decodeBase64Text(data []byte) ([]byte, bool) {
	compact := strings.Map(func(r rune) rune {
		switch r {
		case ' ', '\n', '\r', '\t':
			return -1
		}
		return r
	}, string(data))
	for _, encoding := range []*base64.Encoding{
		base64.StdEncoding,
		base64.RawStdEncoding,
		base64.URLEncoding,
		base64.RawURLEncoding,
	} {
		if decoded, err := encoding.DecodeString(compact); err == nil {
			return decoded, true
		}
	}
	return nil, false
}

var clashProxiesMarker = regexp.MustCompile(`(?m)^proxies:`)

func looksLikeClashYAML(data []byte) bool {
	return clashProxiesMarker.Match(data)
}

func intValue(value any) int {
	switch number := value.(type) {
	case int:
		return number
	case int64:
		return int(number)
	case uint64:
		return int(number)
	case float64:
		return int(number)
	case json.Number:
		parsed, err := number.Int64()
		if err == nil {
			return int(parsed)
		}
	case string:
		parsed, err := strconv.Atoi(strings.TrimSpace(number))
		if err == nil {
			return parsed
		}
	}
	return 0
}
