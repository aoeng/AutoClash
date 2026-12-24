package subscription

import (
	"encoding/base64"
	"errors"
	"strings"
	"testing"
)

func TestDetectIdentifiesSupportedFormats(t *testing.T) {
	t.Parallel()

	clash := "proxies:\n  - name: node\n    type: ss\n    server: jp.example.com\n    port: 443\n"
	text := "trojan://password@example.com:443#example\n"
	base64Text := base64.StdEncoding.EncodeToString(
		[]byte("vless://uuid@example.com:443#example\n"),
	)

	for name, testCase := range map[string]struct {
		input []byte
		want  Format
	}{
		"empty":           {input: nil, want: FormatUnknown},
		"plain garbage":   {input: []byte("hello world"), want: FormatUnknown},
		"clash yaml":      {input: []byte(clash), want: FormatClashYAML},
		"node uri text":   {input: []byte(text), want: FormatText},
		"base64 node uri": {input: []byte(base64Text), want: FormatBase64},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			if got := Detect(testCase.input); got != testCase.want {
				t.Fatalf("Detect() = %v, want %v", got, testCase.want)
			}
		})
	}
}

func TestParseTextAndBase64NodeURIs(t *testing.T) {
	t.Parallel()

	text := strings.Join([]string{
		"trojan://password@tro.example.com:443?security=tls#东京",
		"vless://uuid@vless.example.com:443?type=ws&security=tls#新加坡",
		"ss://aes-256-gcm:password@ss.example.com:8388#ss-01",
	}, "\n")

	nodes, err := Parse([]byte(text))
	if err != nil {
		t.Fatal(err)
	}
	if len(nodes) != 3 {
		t.Fatalf("node count = %d, want 3", len(nodes))
	}
	assertNode(t, nodes[0], "东京", "trojan", "tro.example.com", 443)
	assertNode(t, nodes[1], "新加坡", "vless", "vless.example.com", 443)
	assertNode(t, nodes[2], "ss-01", "ss", "ss.example.com", 8388)

	encoded := base64.StdEncoding.EncodeToString([]byte(text))
	decoded, err := Parse([]byte(encoded))
	if err != nil {
		t.Fatal(err)
	}
	if len(decoded) != 3 {
		t.Fatalf("base64 node count = %d, want 3", len(decoded))
	}
}

func TestParseVMessAndLegacyShadowsocks(t *testing.T) {
	t.Parallel()

	vmessJSON := `{"add":"vmess.example.com","port":"443","ps":"Vmess 节点","id":"uuid","net":"ws"}`
	vmessURI := "vmess://" + base64.StdEncoding.EncodeToString([]byte(vmessJSON))

	legacyPayload := base64.StdEncoding.EncodeToString(
		[]byte("aes-256-gcm:password@legacy.example.com:8388"),
	)
	legacyURI := "ss://" + legacyPayload + "#legacy-01"

	nodes, err := Parse([]byte(vmessURI + "\n" + legacyURI))
	if err != nil {
		t.Fatal(err)
	}
	if len(nodes) != 2 {
		t.Fatalf("node count = %d, want 2", len(nodes))
	}
	assertNode(t, nodes[0], "Vmess 节点", "vmess", "vmess.example.com", 443)
	assertNode(t, nodes[1], "legacy-01", "ss", "legacy.example.com", 8388)
}

func TestParseClashYAML(t *testing.T) {
	t.Parallel()

	yamlInput := strings.Join([]string{
		"proxies:",
		"  - name: 东京樱花",
		"    type: ss",
		"    server: jp.example.com",
		"    port: 443",
		"    cipher: aes-256-gcm",
		"    password: secret",
		"  - name: 新加坡",
		"    type: vmess",
		"    server: sg.example.com",
		"    port: 8443",
		"    uuid: uuid",
		"proxy-groups:",
		"  - name: auto",
		"    type: url-test",
	}, "\n")

	nodes, err := Parse([]byte(yamlInput))
	if err != nil {
		t.Fatal(err)
	}
	if len(nodes) != 2 {
		t.Fatalf("node count = %d, want 2", len(nodes))
	}
	assertNode(t, nodes[0], "东京樱花", "ss", "jp.example.com", 443)
	assertNode(t, nodes[1], "新加坡", "vmess", "sg.example.com", 8443)
}

func TestParseRejectsForbiddenAddressesAndMalformedEntries(t *testing.T) {
	t.Parallel()

	for name, uri := range map[string]string{
		"loopback":         "trojan://password@127.0.0.1:443#local",
		"private":          "trojan://password@10.0.0.1:443#private",
		"ipv6 loopback":    "trojan://password@[::1]:443#local6",
		"invalid hostname": "trojan://password@bad_host!:443#bad",
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			_, err := Parse([]byte(uri))
			if !errors.Is(err, ErrNoSupportedNodes) {
				t.Fatalf("error = %v, want ErrNoSupportedNodes", err)
			}
		})
	}

	if _, err := Parse([]byte("http://example.com:80#http")); !errors.Is(err, ErrUnsupportedFormat) {
		t.Fatalf("error = %v, want ErrUnsupportedFormat for unknown scheme", err)
	}
}

func TestParseSkipsUnsupportedLinesButKeepsValidOnes(t *testing.T) {
	t.Parallel()

	input := strings.Join([]string{
		"not a node uri",
		"http://example.com:80#ignored",
		"trojan://password@example.com:443#kept",
		"trojan://password@example.com:443#duplicate",
	}, "\n")

	nodes, err := Parse([]byte(input))
	if err != nil {
		t.Fatal(err)
	}
	if len(nodes) != 1 {
		t.Fatalf("node count = %d, want 1 after dedupe", len(nodes))
	}
	assertNode(t, nodes[0], "kept", "trojan", "example.com", 443)
}

func TestParseAndDedupeErrors(t *testing.T) {
	t.Parallel()

	if _, err := Parse(nil); !errors.Is(err, ErrEmptySubscription) {
		t.Fatalf("error = %v, want ErrEmptySubscription", err)
	}
	if _, err := Parse([]byte("just some text")); !errors.Is(err, ErrUnsupportedFormat) {
		t.Fatalf("error = %v, want ErrUnsupportedFormat", err)
	}

	oversized := make([]byte, MaximumSubscriptionBytes+1)
	if _, err := Parse(oversized); !errors.Is(err, ErrOversized) {
		t.Fatalf("error = %v, want ErrOversized", err)
	}
}

func TestDedupeStableFingerprints(t *testing.T) {
	t.Parallel()

	same := "trojan://password@example.com:443#a"
	node, ok := parseNodeURI(same)
	if !ok {
		t.Fatal("expected supported node")
	}
	if node.Fingerprint == "" {
		t.Fatal("expected a non-empty fingerprint")
	}

	deduplicated := Dedupe([]Node{node, node, node})
	if len(deduplicated) != 1 {
		t.Fatalf("dedupe count = %d, want 1", len(deduplicated))
	}
}

func assertNode(t *testing.T, node Node, name, typ, server string, port int) {
	t.Helper()
	if node.Name != name {
		t.Fatalf("name = %q, want %q", node.Name, name)
	}
	if node.Type != typ {
		t.Fatalf("type = %q, want %q", node.Type, typ)
	}
	if node.Server != server {
		t.Fatalf("server = %q, want %q", node.Server, server)
	}
	if node.Port != port {
		t.Fatalf("port = %d, want %d", node.Port, port)
	}
	if node.Fingerprint == "" {
		t.Fatal("fingerprint must not be empty")
	}
}
