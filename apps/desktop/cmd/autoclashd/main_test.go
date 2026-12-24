package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestNormalizeRulesHandler(t *testing.T) {
	body := `{"rules":[` +
		`{"domain":"*.Example.COM.","kind":""},` +
		`{"domain":"例子.测试","kind":"subtree"},` +
		`{"domain":"co.uk","kind":"subtree"},` +
		`{"domain":"nonsense-kind","kind":"???"}` +
		`]}`

	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(
		http.MethodPost,
		"/v1/preview/rules/normalize",
		strings.NewReader(body),
	)
	normalizeRulesHandler(recorder, request)

	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body = %s", recorder.Code, recorder.Body.String())
	}

	var response ruleNormalizeResponse
	if err := json.Unmarshal(recorder.Body.Bytes(), &response); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if len(response.Rules) != 4 {
		t.Fatalf("rules length = %d, want 4", len(response.Rules))
	}

	first := response.Rules[0]
	if first.Domain != "example.com" || first.Kind != "subdomains" || first.Error != "" {
		t.Fatalf("wildcard rule normalized to %q/%q error=%q", first.Domain, first.Kind, first.Error)
	}

	second := response.Rules[1]
	if second.Domain != "xn--fsqu00a.xn--0zwm56d" || second.Kind != "subtree" || second.Error != "" {
		t.Fatalf("IDN rule normalized to %q/%q error=%q", second.Domain, second.Kind, second.Error)
	}

	if response.Rules[2].Error == "" {
		t.Fatal("expected public-suffix rule to carry an error")
	}

	if response.Rules[3].Error == "" {
		t.Fatal("expected unknown-kind rule to carry an error")
	}
}

func TestMihomoConfigHandler(t *testing.T) {
	body := `{"rules":[{"domain":"*.Example.COM.","kind":""}]}`

	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(
		http.MethodPost,
		"/v1/preview/mihomo-config",
		strings.NewReader(body),
	)
	mihomoConfigHandler(recorder, request)

	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body.String())
	}

	var response mihomoConfigResponse
	if err := json.Unmarshal(recorder.Body.Bytes(), &response); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if response.Tunnel != "not-connected" {
		t.Fatalf("tunnel = %q", response.Tunnel)
	}
	if !strings.Contains(response.Config, "MATCH,DIRECT") ||
		!strings.Contains(response.Config, "DOMAIN-REGEX,^.+") {
		t.Fatalf("generated config missing expected rules:\n%s", response.Config)
	}
}
