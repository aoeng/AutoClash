package subscription

import (
	"encoding/json"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
)

// parseNodeURI parses one node URI. The second return reports whether the
// entry is a supported node that should be included; unsupported or malformed
// entries are skipped by the caller.
func parseNodeURI(raw string) (Node, bool) {
	scheme := strings.ToLower(raw)
	if index := strings.Index(scheme, "://"); index > 0 {
		scheme = scheme[:index]
	}
	if scheme == "hy2" {
		scheme = "hysteria2"
	}
	if !supportedProtocols[scheme] {
		return Node{}, false
	}

	switch scheme {
	case "vmess":
		return parseVMess(raw)
	case "ss":
		if node, ok := parseLegacySS(raw); ok {
			return node, true
		}
	}

	return parseGenericURI(raw, scheme)
}

func parseGenericURI(raw, scheme string) (Node, bool) {
	parsed, err := url.Parse(raw)
	if err != nil {
		return Node{}, false
	}
	if parsed.Host == "" || parsed.Hostname() == "" {
		return Node{}, false
	}
	port := portFrom(parsed.Port(), scheme)
	if port == 0 {
		return Node{}, false
	}
	host := parsed.Hostname()
	name := parsed.Fragment
	signature := strings.Join([]string{
		scheme,
		host,
		strconvPort(port),
		parsed.User.String(),
		parsed.Path,
		parsed.RawQuery,
	}, "\x00")
	return buildNode(scheme, name, host, port, signature)
}

func parseLegacySS(raw string) (Node, bool) {
	payload := strings.TrimPrefix(raw, "ss://")
	name := ""
	if index := strings.Index(payload, "#"); index >= 0 {
		name = payload[index+1:]
		payload = payload[:index]
	}
	decoded, ok := decodeBase64Text([]byte(payload))
	if !ok {
		return Node{}, false
	}
	content := string(decoded)
	if !strings.Contains(content, "@") {
		return Node{}, false
	}
	at := strings.LastIndex(content, "@")
	userinfo := content[:at]
	hostport := content[at+1:]
	host, port, ok := splitHostPort(hostport, "ss")
	if !ok {
		return Node{}, false
	}
	if name == "" {
		name = host
	}
	signature := "ss\x00" + userinfo + "\x00" + host + "\x00" + strconvPort(port)
	return buildNode("ss", name, host, port, signature)
}

func parseVMess(raw string) (Node, bool) {
	payload := strings.TrimPrefix(raw, "vmess://")
	decoded, ok := decodeBase64Text([]byte(payload))
	if !ok {
		return Node{}, false
	}
	var meta map[string]any
	if err := json.Unmarshal(decoded, &meta); err != nil {
		return Node{}, false
	}
	host, _ := meta["add"].(string)
	name, _ := meta["ps"].(string)
	port := intValue(meta["port"])
	if port == 0 {
		port = defaultPorts["vmess"]
	}
	signature := "vmess\x00" + string(decoded)
	return buildNode("vmess", name, host, port, signature)
}

func splitHostPort(hostport, scheme string) (string, int, bool) {
	host, portStr, err := splitHostPortString(hostport)
	if err != nil {
		return "", 0, false
	}
	port := portFrom(portStr, scheme)
	return host, port, port != 0
}

func splitHostPortString(hostport string) (string, string, error) {
	if strings.HasPrefix(hostport, "[") {
		parsed, err := url.Parse("//" + hostport)
		if err != nil {
			return "", "", err
		}
		return parsed.Hostname(), parsed.Port(), nil
	}
	if index := strings.LastIndex(hostport, ":"); index >= 0 {
		return hostport[:index], hostport[index+1:], nil
	}
	return hostport, "", nil
}

func portFrom(portText, scheme string) int {
	if portText != "" {
		return intValue(portText)
	}
	return defaultPorts[scheme]
}

func strconvPort(port int) string {
	return strconv.Itoa(port)
}

// validateServer rejects empty hosts, malformed hostnames and non-global IP
// literals. Hostnames are validated syntactically; resolution happens later.
func validateServer(host string) error {
	if host == "" {
		return errInvalidServerAddress
	}
	if addr, err := netip.ParseAddr(host); err == nil {
		if isForbiddenIP(addr) {
			return errInvalidServerAddress
		}
		return nil
	}
	if !validHostname(host) {
		return errInvalidServerAddress
	}
	return nil
}

func isForbiddenIP(addr netip.Addr) bool {
	if addr.IsLoopback() || addr.IsPrivate() || addr.IsLinkLocalUnicast() ||
		addr.IsLinkLocalMulticast() || addr.IsMulticast() ||
		addr.IsUnspecified() {
		return true
	}
	for _, prefix := range forbiddenPrefixes {
		if prefix.Contains(addr) {
			return true
		}
	}
	return false
}

var forbiddenPrefixes = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"),
	netip.MustParsePrefix("100.64.0.0/10"),
	netip.MustParsePrefix("192.0.0.0/24"),
	netip.MustParsePrefix("192.0.2.0/24"),
	netip.MustParsePrefix("198.18.0.0/15"),
	netip.MustParsePrefix("198.51.100.0/24"),
	netip.MustParsePrefix("203.0.113.0/24"),
	netip.MustParsePrefix("240.0.0.0/4"),
	netip.MustParsePrefix("2001:db8::/32"),
}

func validHostname(host string) bool {
	host = strings.TrimSuffix(host, ".")
	if host == "" || len(host) > 253 {
		return false
	}
	for _, label := range strings.Split(host, ".") {
		if len(label) == 0 || len(label) > 63 ||
			label[0] == '-' || label[len(label)-1] == '-' {
			return false
		}
		for i := 0; i < len(label); i++ {
			c := label[i]
			if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' ||
				c >= '0' && c <= '9' || c == '-') {
				return false
			}
		}
	}
	return true
}
