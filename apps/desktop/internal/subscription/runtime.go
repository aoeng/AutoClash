package subscription

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/url"
	"regexp"
	"strings"

	"gopkg.in/yaml.v3"
)

var uuidPattern = regexp.MustCompile(`(?i)^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

// RuntimeNode carries the engine fields separately from display and history data.
// Fields are sensitive. Keep them out of the preview API and plaintext storage.
type RuntimeNode struct {
	Node   Node
	Fields map[string]any
}

// RestoreRuntimeNode reapplies the runtime import rules at the recovery
// boundary and derives a fresh identity from the original, unpinned fields.
func RestoreRuntimeNode(name string, fields map[string]any) (RuntimeNode, bool) {
	entry := make(map[string]any, len(fields)+1)
	for key, value := range fields {
		entry[key] = value
	}
	entry["name"] = name
	node, ok := runtimeNode(entry)
	if !ok {
		return RuntimeNode{}, false
	}
	supplied, suppliedErr := json.Marshal(fields)
	canonical, canonicalErr := json.Marshal(node.Fields)
	defer clear(supplied)
	defer clear(canonical)
	if suppliedErr != nil || canonicalErr != nil || !bytes.Equal(supplied, canonical) {
		return RuntimeNode{}, false
	}
	for key, value := range node.Fields {
		if !validRecoveryField(key, value) {
			return RuntimeNode{}, false
		}
	}
	return node, true
}

func validRecoveryField(key string, value any) bool {
	switch key {
	case "ws-opts", "grpc-opts", "reality-opts":
		options, ok := value.(map[string]any)
		if !ok {
			return false
		}
		for option, field := range options {
			if !validRecoveryOption(key, option, field) {
				return false
			}
		}
		return true
	case "alpn":
		list, ok := value.([]any)
		if !ok {
			return false
		}
		for _, item := range list {
			if _, ok := item.(string); !ok {
				return false
			}
		}
		return true
	case "tls", "udp":
		_, ok := value.(bool)
		return ok
	case "packet-encoding":
		return value == "xudp" || value == "packetaddr"
	case "port", "alterId":
		switch value.(type) {
		case int, float64:
			return true
		}
		return false
	default:
		_, ok := value.(string)
		return ok
	}
}

func validRecoveryOption(group, key string, value any) bool {
	switch group + "/" + key {
	case "ws-opts/path", "grpc-opts/grpc-service-name", "reality-opts/public-key", "reality-opts/short-id",
		"ws-opts/early-data-header-name":
		_, ok := value.(string)
		return ok
	case "ws-opts/max-early-data":
		n, ok := value.(float64)
		return ok && n >= 0 && n <= 65535 && n == float64(int(n))
	case "ws-opts/headers":
		headers, ok := value.(map[string]any)
		if !ok {
			return false
		}
		for _, field := range headers {
			if _, ok := field.(string); !ok {
				return false
			}
		}
		return true
	}
	return false
}

func FetchRuntime(ctx context.Context, address string) ([]RuntimeNode, error) {
	return FetchRuntimeWith(ctx, address, FetchOptions{})
}

func FetchRuntimeWith(ctx context.Context, address string, options FetchOptions) ([]RuntimeNode, error) {
	nodes, _, _, err := RefreshRuntime(ctx, address, options, Validators{})
	return nodes, err
}

func RefreshRuntime(ctx context.Context, address string, options FetchOptions, previous Validators) ([]RuntimeNode, Validators, bool, error) {
	ctx, cancel := context.WithTimeout(ctx, RefreshTimeout)
	defer cancel()
	parsed := mustParseFetchURL(address)
	if parsed.Scheme != "https" {
		return nil, Validators{}, false, ErrInvalidFetchURL
	}
	options.UserAgent, options.httpsOnly = "AutoClash/Mihomo", true
	data, validators, unchanged, err := fetchContentWithValidators(ctx, address, options, previous)
	if err != nil || unchanged {
		return nil, validators, unchanged, err
	}
	defer clear(data)
	digest := sha256.Sum256(data)
	validators.Digest = hex.EncodeToString(digest[:])
	if previous.URL == validators.URL && previous.Digest == validators.Digest {
		return nil, validators, true, nil
	}
	nodes, err := parseRuntime(data)
	if ctx.Err() != nil {
		return nil, Validators{}, false, ctx.Err()
	}
	return nodes, validators, false, err
}

var runtimeFields = map[string]string{
	"ss":        "cipher password udp",
	"trojan":    "password sni alpn network ws-opts grpc-opts udp",
	"vless":     "uuid flow tls servername alpn network ws-opts grpc-opts reality-opts client-fingerprint udp",
	"vmess":     "uuid alterId cipher tls servername alpn network ws-opts grpc-opts client-fingerprint udp",
	"hysteria2": "password sni alpn obfs obfs-password",
}

func parseRuntime(data []byte) ([]RuntimeNode, error) {
	var nodes []RuntimeNode
	seen := make(map[string]bool)
	add := func(fields map[string]any) {
		node, ok := runtimeNode(fields)
		if ok && !seen[node.Node.Fingerprint] {
			seen[node.Node.Fingerprint] = true
			nodes = append(nodes, node)
		}
	}
	switch format := Detect(data); format {
	case FormatClashYAML:
		if len(data) > MaximumSubscriptionBytes {
			return nil, ErrOversized
		}
		var document struct {
			Proxies []map[string]any `yaml:"proxies"`
		}
		if yaml.Unmarshal(data, &document) != nil {
			return nil, ErrUnsupportedFormat
		}
		// Some publishers serialize an empty list as a single null placeholder.
		if document.Proxies != nil && (len(document.Proxies) == 0 || (len(document.Proxies) == 1 && document.Proxies[0] == nil)) {
			return nil, nil
		}
		for _, entry := range document.Proxies {
			add(entry)
		}
	case FormatBase64, FormatText:
		if format == FormatBase64 {
			data, _ = decodeBase64Text(data)
		}
		for line := range bytes.SplitSeq(data, []byte("\n")) {
			if fields := runtimeURI(string(bytes.TrimSpace(line))); fields != nil {
				add(fields)
			}
		}
	}
	if len(nodes) == 0 {
		return nil, ErrNoSupportedNodes
	}
	return nodes, nil
}

func fieldText(fields map[string]any, key string) string {
	value, _ := fields[key].(string)
	return value
}

// Only canonical engine values participate in the runtime fingerprint. An
// unknown optional UDP setting must not invalidate a usable TCP transport.
func packetEncoding(entry map[string]any) string {
	raw, exists := entry["packet-encoding"]
	if !exists {
		raw = entry["packetEncoding"]
	}
	value, _ := raw.(string)
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "packetaddr", "packet":
		return "packetaddr"
	case "xudp":
		return "xudp"
	default:
		return ""
	}
}

func runtimeUDP(value any) (bool, bool) {
	if flag, ok := value.(bool); ok {
		return flag, true
	}
	text, _ := value.(string)
	switch strings.ToLower(strings.TrimSpace(text)) {
	case "true", "1":
		return true, true
	case "false", "0":
		return false, true
	default:
		return false, false
	}
}

func runtimeNode(entry map[string]any) (RuntimeNode, bool) {
	protocol := strings.ToLower(fieldText(entry, "type"))
	allowed, ok := runtimeFields[protocol]
	if !ok || entry["plugin"] != nil || entry["ech-opts"] != nil {
		return RuntimeNode{}, false
	}
	host := normalizeHost(fieldText(entry, "server"))
	port := intValue(entry["port"])
	if port == 0 {
		port = defaultPorts[protocol]
	}
	fields := map[string]any{"type": protocol, "server": host, "port": port}
	for _, key := range strings.Fields(allowed) {
		if value, exists := entry[key]; exists {
			if key == "udp" {
				if udp, ok := runtimeUDP(value); ok {
					fields[key] = udp
				}
				continue
			}
			fields[key] = value
		}
	}
	switch fieldText(fields, "network") {
	case "", "tcp", "ws", "grpc":
	default:
		return RuntimeNode{}, false
	}
	switch protocol {
	case "vless", "vmess":
		uuid := fieldText(fields, "uuid")
		if !uuidPattern.MatchString(uuid) {
			return RuntimeNode{}, false
		}
		fields["uuid"] = strings.ToLower(uuid)
		if encoding := packetEncoding(entry); encoding != "" {
			fields["packet-encoding"] = encoding
		}
		if protocol == "vmess" && fields["cipher"] == nil {
			fields["cipher"] = "auto"
		}
	default:
		if fieldText(fields, "password") == "" || protocol == "ss" && fieldText(fields, "cipher") == "" {
			return RuntimeNode{}, false
		}
	}
	for key, value := range fields {
		text, isText := value.(string)
		if value == nil || isText && (text == "" || key == "network" && text == "tcp") {
			delete(fields, key)
		}
	}
	identity, err := json.Marshal(fields)
	if err != nil {
		return RuntimeNode{}, false
	}
	node, ok := buildNode(protocol, fieldText(entry, "name"), host, port, string(identity))
	return RuntimeNode{Node: node, Fields: fields}, ok
}

func applyUDPQuery(fields map[string]any, query url.Values) {
	if udp, ok := runtimeUDP(query.Get("udp")); ok {
		fields["udp"] = udp
	}
	if query.Has("packet-encoding") {
		fields["packet-encoding"] = query.Get("packet-encoding")
	} else if query.Has("packetEncoding") {
		fields["packet-encoding"] = query.Get("packetEncoding")
	}
}

func runtimeURI(raw string) map[string]any {
	if strings.HasPrefix(raw, "vmess://") {
		body, _, _ := strings.Cut(strings.TrimPrefix(raw, "vmess://"), "#")
		encoded, query, _ := strings.Cut(body, "?")
		payload, ok := decodeBase64Text([]byte(encoded))
		var config map[string]any
		if !ok || json.Unmarshal(payload, &config) != nil {
			return nil
		}
		fields := map[string]any{
			"type": "vmess", "name": config["ps"], "server": config["add"], "port": config["port"],
			"uuid": config["id"], "alterId": intValue(config["aid"]), "network": config["net"],
			"tls": config["tls"] == "tls", "servername": config["sni"],
			"udp": config["udp"], "packet-encoding": packetEncoding(config),
			"ws-opts": map[string]any{"path": fieldText(config, "path"), "headers": map[string]any{"Host": fieldText(config, "host")}},
		}
		if query != "" {
			options, _ := url.ParseQuery(query)
			applyUDPQuery(fields, options)
		}
		return fields
	}
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" || u.User == nil {
		return nil
	}
	protocol := strings.ToLower(u.Scheme)
	if protocol == "hy2" {
		protocol = "hysteria2"
	}
	q := u.Query()
	fields := map[string]any{"type": protocol, "name": u.Fragment, "server": u.Hostname(), "port": portFrom(u.Port(), protocol)}
	applyUDPQuery(fields, q)
	switch protocol {
	case "ss":
		if q.Has("plugin") {
			return nil
		}
		method, password, hasPassword := u.User.Username(), "", false
		if password, hasPassword = u.User.Password(); !hasPassword {
			decoded, _ := decodeBase64Text([]byte(method))
			method, password, _ = strings.Cut(string(decoded), ":")
		}
		fields["cipher"], fields["password"] = method, password
	case "vless", "trojan":
		fields["network"] = q.Get("type")
		switch q.Get("type") {
		case "ws":
			headers := map[string]string{}
			if host := q.Get("host"); host != "" {
				headers["Host"] = host
			}
			fields["ws-opts"] = map[string]any{"path": q.Get("path"), "headers": headers}
		case "grpc":
			fields["grpc-opts"] = map[string]string{"grpc-service-name": q.Get("serviceName")}
		case "", "tcp":
			if q.Get("headerType") != "" && q.Get("headerType") != "none" {
				return nil
			}
		default:
			return nil
		}
		if protocol == "trojan" {
			fields["password"], fields["sni"] = u.User.Username(), q.Get("sni")
			break
		}
		if encryption := q.Get("encryption"); encryption != "" && encryption != "none" {
			return nil
		}
		security := q.Get("security")
		fields["uuid"], fields["flow"] = u.User.Username(), q.Get("flow")
		fields["tls"], fields["servername"] = security == "tls" || security == "reality", q.Get("sni")
		if security == "reality" {
			fields["reality-opts"] = map[string]string{"public-key": q.Get("pbk"), "short-id": q.Get("sid")}
		}
		if fingerprint := q.Get("fp"); fingerprint != "" {
			fields["client-fingerprint"] = fingerprint
		}
	case "hysteria2":
		fields["password"], fields["sni"] = u.User.Username(), q.Get("sni")
		if obfs := q.Get("obfs"); obfs != "" {
			fields["obfs"], fields["obfs-password"] = obfs, q.Get("obfs-password")
		}
	default:
		return nil
	}
	return fields
}
