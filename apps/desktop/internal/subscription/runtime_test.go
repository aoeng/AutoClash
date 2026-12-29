package subscription

import (
	"encoding/base64"
	"encoding/json"
	"strings"
	"testing"
)

func TestRuntimeLargeListAndEmptyPlaceholder(t *testing.T) {
	empty, err := parseRuntime([]byte("proxies:\n- null\n"))
	if err != nil || len(empty) != 0 {
		t.Fatal("empty public inventory should be valid")
	}
	if _, err := parseRuntime([]byte("proxies:\n- {type: unsupported}\n")); err != ErrNoSupportedNodes {
		t.Fatal("unsupported is not empty")
	}
	if _, err := parseRuntime([]byte("proxies: []\n#" + strings.Repeat("a", MaximumSubscriptionBytes))); err != ErrOversized {
		t.Fatal("oversize YAML accepted")
	}
	const uri = "trojan://synthetic@relay.example.com:443"
	data := base64.StdEncoding.EncodeToString([]byte(uri + "\n" + strings.Repeat(" ", MaximumSubscriptionBytes) + "\n" + uri + "\n"))
	nodes, err := parseRuntime([]byte(data))
	if err != nil || len(nodes) != 1 {
		t.Fatal("large URI list did not deduplicate")
	}
}

func TestRuntimeDeduplicatesDisplayAliasesAndRetainsOnlyEngineFields(t *testing.T) {
	const token = "synthetic-node-key"
	data := []byte(`proxies:
  - {name: US 01, type: trojan, server: relay.example.com, port: 443, password: synthetic-node-key, network: tcp, dialer-proxy: upstream}
  - {name: US 02, type: trojan, server: RELAY.example.com, port: 443, password: synthetic-node-key}
  - {name: private, type: trojan, server: 127.0.0.1, port: 443, password: synthetic-node-key}
rules: ["MATCH,proxy"]
`)
	nodes, err := parseRuntime(data)
	if err != nil {
		t.Fatal(err)
	}
	if len(nodes) != 1 {
		t.Fatalf("got %d nodes, want one canonical runtime node", len(nodes))
	}
	node := nodes[0]
	if node.Fields["password"] != token || node.Fields["dialer-proxy"] != nil {
		t.Fatal("runtime field allowlist did not retain the correct fields")
	}
	display, err := json.Marshal(node.Node)
	if err != nil || strings.Contains(string(display), token) {
		t.Fatal("display node must exclude runtime credentials")
	}
}

func TestRuntimeParsesHysteriaAlias(t *testing.T) {
	nodes, err := parseRuntime([]byte("hy2://synthetic-key@relay.example.com:443#Tokyo"))
	if err != nil || len(nodes) != 1 || nodes[0].Node.Type != "hysteria2" {
		t.Fatal("hy2 URI did not parse as Hysteria2")
	}
}
