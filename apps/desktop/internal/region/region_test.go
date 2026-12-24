package region

import "testing"

func TestInferCity(t *testing.T) {
	cases := []struct {
		name    string
		country string
		city    string
	}{
		{"东京 · 樱花-03", "日本", "东京"},
		{"Tokyo 01", "日本", "东京"},
		{"新加坡 · 狮城-12", "新加坡", ""},
		{"洛杉矶 LA-08", "美国", "洛杉矶"},
		{"Los Angeles 01", "美国", "洛杉矶"},
		{"香港 01", "香港", ""},
		{"Hong Kong 02", "香港", ""},
		{"HongKong 03", "香港", ""},
	}
	for _, test := range cases {
		country, city := Infer(test.name)
		if country != test.country || city != test.city {
			t.Fatalf(
				"Infer(%q) = (%q, %q), want (%q, %q)",
				test.name,
				country,
				city,
				test.country,
				test.city,
			)
		}
	}
}

func TestInferShortCodeToken(t *testing.T) {
	if country, _ := Infer("US-01"); country != "美国" {
		t.Fatalf("Infer(US-01) country = %q, want 美国", country)
	}
	if country, _ := Infer("HK 02"); country != "香港" {
		t.Fatalf("Infer(HK 02) country = %q, want 香港", country)
	}
}

func TestInferShortCodeDoesNotFalselyMatchInsideWords(t *testing.T) {
	// "us" must not match inside "custody" even as a substring.
	if country, city := Infer("custody-01"); country != "" || city != "" {
		t.Fatalf("Infer(custody-01) = (%q, %q), want empty", country, city)
	}
}

func TestInferUnknown(t *testing.T) {
	country, city := Infer("边缘-07")
	if country != "" || city != "" {
		t.Fatalf("Infer(边缘-07) = (%q, %q), want empty", country, city)
	}
}
