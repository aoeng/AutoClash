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

const udpFixtureID = "00000000-0000-4000-8000-000000000001"

func TestRuntimePacketEncodingIdentity(t *testing.T) {
	for _, protocol := range []string{"vmess", "vless"} {
		t.Run(protocol, func(t *testing.T) {
			prefix := "  - {type: " + protocol + ", server: relay.example.com, port: 443, uuid: " + udpFixtureID
			data := "proxies:\n"
			for _, options := range []string{
				", packetEncoding: packet", ", packet-encoding: packetaddr",
				", packet-encoding: xudp", ", packetEncoding: XUDP",
				", packetEncoding: xudp, udp: false",
				"", ", packet-encoding: unknown", ", packetEncoding: {dialer-proxy: hidden}, udp: [true]",
			} {
				data += prefix + options + "}\n"
			}
			nodes, err := parseRuntime([]byte(data))
			if err != nil || len(nodes) != 4 {
				t.Fatal("aliases should merge, distinct packet modes and explicit UDP opt-out should not")
			}
			for i, want := range []any{"packetaddr", "xudp", "xudp", nil} {
				fields := nodes[i].Fields
				if fields["packet-encoding"] != want || fields["packetEncoding"] != nil {
					t.Fatal("unexpected packet encoding")
				}
				if i == 2 && fields["udp"] != false || i != 2 && fields["udp"] != nil {
					t.Fatal("unexpected UDP setting")
				}
			}
			for _, invalid := range []any{"packet", "unknown", false, map[string]any{"script": "ignored"}} {
				nodes[0].Fields["packet-encoding"] = invalid
				if _, ok := RestoreRuntimeNode("fixture", nodes[0].Fields); ok {
					t.Fatal("recovery accepted a noncanonical packet encoding")
				}
			}
		})
	}
}

func TestRuntimeUDPURIAndRecovery(t *testing.T) {
	const vless = "vless://" + udpFixtureID + "@relay.example.com:443?"
	vmess := func(options string) string {
		config := `{"add":"relay.example.com","port":"443","id":"` + udpFixtureID + `"` + options + `}`
		return "vmess://" + base64.StdEncoding.EncodeToString([]byte(config))
	}
	for _, tc := range []struct {
		name, uri     string
		encoding, udp any
	}{
		{"vless camel", vless + "packetEncoding=xudp&udp=false", "xudp", false},
		{"vless dash", vless + "packet-encoding=packet&udp=true", "packetaddr", true},
		{"vless unknown", vless + "packetEncoding=unsupported&udp=invalid", nil, nil},
		{"vmess json camel", vmess(`,"packetEncoding":"packet","udp":false`), "packetaddr", false},
		{"vmess json dash", vmess(`,"packet-encoding":"xudp","udp":"false"`), "xudp", false},
		{"vmess query", vmess("") + "?packet-encoding=packetaddr&udp=false#label", "packetaddr", false},
		{"ss", "ss://aes-128-gcm:synthetic@relay.example.com:443?packetEncoding=xudp&udp=false", nil, false},
		{"trojan", "trojan://synthetic@relay.example.com:443?packet-encoding=xudp&udp=false", nil, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			nodes, err := parseRuntime([]byte(tc.uri))
			if err != nil || len(nodes) != 1 {
				t.Fatal("URI import failed")
			}
			node := nodes[0]
			if node.Fields["packet-encoding"] != tc.encoding || node.Fields["udp"] != tc.udp {
				t.Fatal("unexpected UDP options")
			}
			data, err := json.Marshal(node.Fields)
			var cached map[string]any
			if err != nil || json.Unmarshal(data, &cached) != nil {
				t.Fatal("cannot normalize runtime fields")
			}
			restored, ok := RestoreRuntimeNode(node.Node.Name, cached)
			if !ok || restored.Node.Fingerprint != node.Node.Fingerprint {
				t.Fatal("cached transport did not retain its identity")
			}
		})
	}
}
