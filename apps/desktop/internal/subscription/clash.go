package subscription

import (
	"encoding/json"
	"strings"

	"gopkg.in/yaml.v3"
)

// parseClashYAML extracts the supported subset of Clash / Mihomo node
// definitions from the top-level `proxies` list. Group, rule and DNS content
// is deliberately ignored.
func parseClashYAML(data []byte) ([]Node, error) {
	var root map[string]any
	if err := yaml.Unmarshal(data, &root); err != nil {
		return nil, ErrUnsupportedFormat
	}
	raw, ok := root["proxies"]
	if !ok {
		return nil, ErrNoSupportedNodes
	}
	entries, ok := raw.([]any)
	if !ok {
		return nil, ErrNoSupportedNodes
	}

	var nodes []Node
	seen := make(map[string]struct{})
	for _, entry := range entries {
		fields, ok := entry.(map[string]any)
		if !ok {
			continue
		}
		name, _ := fields["name"].(string)
		typ, _ := fields["type"].(string)
		server, _ := fields["server"].(string)
		port := intValue(fields["port"])
		if port == 0 {
			port = defaultPorts[strings.ToLower(typ)]
		}
		if strings.TrimSpace(name) == "" || strings.TrimSpace(server) == "" {
			continue
		}
		serialized, err := json.Marshal(fields)
		if err != nil {
			continue
		}
		signature := "clash\x00" + string(serialized)
		node, ok := buildNode(typ, name, server, port, signature)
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
