package release

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestSignedUpdates(t *testing.T) {
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	now := time.Now().UTC()
	payload := "synthetic installer fixture"
	digest, n, _ := Digest(strings.NewReader(payload))
	m := Manifest{Version: "1.2.3", Build: 12, Platform: "windows-x64", SHA256: digest, Size: n, Expires: now.Add(time.Hour)}
	raw, err := Sign(m, priv, now)
	if err != nil {
		t.Fatal(err)
	}
	var bad bool
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/stable/manifest.json":
			w.Write(raw)
		case "/stable/" + m.Name():
			if bad {
				io.WriteString(w, "corrupt")
				return
			}
			io.WriteString(w, payload)
		case "/move/manifest.json":
			http.Redirect(w, r, "/stable/manifest.json", 302)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	channel := Channel{URL: server.URL + "/stable/manifest.json", Key: pub, Build: 11, Transport: server.Client().Transport}
	checked, ticket, err := channel.Check(t.Context())
	if err != nil || checked != m {
		t.Fatal("manifest not accepted", err)
	}
	dir := t.TempDir()
	staged, err := channel.Stage(t.Context(), dir, ticket)
	if err != nil || staged.Build != 12 {
		t.Fatal("cannot stage update", err)
	}
	file, err := os.ReadFile(filepath.Join(dir, m.Name()))
	if err != nil || string(file) != payload {
		t.Fatal("wrong installer")
	}
	bad = true
	empty := t.TempDir()
	if _, err = channel.Stage(t.Context(), empty, ticket); err == nil {
		t.Fatal("corrupt package accepted")
	}
	if files, _ := os.ReadDir(empty); len(files) != 0 {
		t.Fatal("left partial update")
	}
	channel.Build = 12
	if _, err = channel.Stage(t.Context(), dir, ticket); err == nil {
		t.Fatal("accepted duplicate version")
	}
	channel.Build = 13
	if _, err = channel.Stage(t.Context(), dir, ticket); err == nil {
		t.Fatal("accepted downgrade")
	}
	channel.URL = server.URL + "/empty/manifest.json"
	if _, ticket, err := channel.Check(t.Context()); !errors.Is(err, ErrNoManifest) || ticket != nil {
		t.Fatal("missing manifest should not authorize an update", err)
	}
	channel.URL = server.URL + "/move/manifest.json"
	if _, _, err = channel.Check(t.Context()); err == nil {
		t.Fatal("redirect accepted")
	}
	if _, err = Verify(raw, pub, now.Add(2*time.Hour)); err == nil {
		t.Fatal("expired metadata accepted")
	}
	var e envelope
	json.Unmarshal(raw, &e)
	e.Payload[0] ^= 1
	modified, _ := json.Marshal(e)
	if _, err = Verify(modified, pub, now); err == nil {
		t.Fatal("altered metadata accepted")
	}
	other, _, _ := ed25519.GenerateKey(rand.Reader)
	if _, err = Verify(raw, other, now); err == nil {
		t.Fatal("wrong key accepted")
	}
}
func TestNoUntrustedFeed(t *testing.T) {
	pub, _, _ := ed25519.GenerateKey(rand.Reader)
	for _, url := range []string{"", "http://test.example/manifest.json", "https://user@test.example/manifest.json", "https://test.example/not-manifest.json", "https://test.example/manifest.json?value=1"} {
		if (Channel{URL: url, Key: pub, Build: 1}).Configured() {
			t.Fatal("unexpected source")
		}
	}
}
