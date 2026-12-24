// Package release defines the signed Windows update feed. The key and feed
// origin are pinned at build time. No package URL or command comes from JSON.
package release

import (
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

const MaxSize = 256 << 20
const FeedLimit = 16 << 10

var ErrInvalid = errors.New("invalid release")
var ErrDownload = errors.New("release download failed")
var ErrNoManifest = errors.New("release manifest unavailable")
var versionPattern = regexp.MustCompile(`^[0-9]{1,5}\.[0-9]{1,5}\.[0-9]{1,5}$`)

type Manifest struct {
	Version  string    `json:"version"`
	Build    int       `json:"build"`
	Platform string    `json:"platform"`
	SHA256   string    `json:"sha256"`
	Size     int64     `json:"size"`
	Expires  time.Time `json:"expires"`
}
type envelope struct {
	Payload   []byte `json:"payload"`
	Signature []byte `json:"signature"`
}

func (m Manifest) Name() string {
	return fmt.Sprintf("AutoClash-%s-%d-windows-x64.exe", m.Version, m.Build)
}
func (m Manifest) valid(now time.Time) bool {
	hash, err := hex.DecodeString(m.SHA256)
	return versionPattern.MatchString(m.Version) && m.Build > 0 && m.Platform == "windows-x64" && m.Size > 0 && m.Size <= MaxSize &&
		len(hash) == 32 && err == nil && m.Expires.After(now) && !m.Expires.After(now.Add(92*24*time.Hour))
}
func Sign(m Manifest, key ed25519.PrivateKey, now time.Time) ([]byte, error) {
	if len(key) != ed25519.PrivateKeySize || !m.valid(now) {
		return nil, ErrInvalid
	}
	data, err := json.Marshal(m)
	if err != nil {
		return nil, err
	}
	return json.Marshal(envelope{data, ed25519.Sign(key, data)})
}
func Verify(raw []byte, key ed25519.PublicKey, now time.Time) (Manifest, error) {
	var e envelope
	var m Manifest
	if len(raw) > FeedLimit || len(key) != ed25519.PublicKeySize || json.Unmarshal(raw, &e) != nil ||
		!ed25519.Verify(key, e.Payload, e.Signature) || json.Unmarshal(e.Payload, &m) != nil || !m.valid(now) {
		return Manifest{}, ErrInvalid
	}
	return m, nil
}
func Digest(r io.Reader) (string, int64, error) {
	h := sha256.New()
	n, err := io.Copy(h, io.LimitReader(r, MaxSize+1))
	if n > MaxSize {
		return "", 0, ErrInvalid
	}
	return hex.EncodeToString(h.Sum(nil)), n, err
}
func (m Manifest) Matches(r io.Reader) bool {
	hash, n, err := Digest(io.LimitReader(r, m.Size+1))
	return err == nil && n == m.Size && hash == m.SHA256
}

type Channel struct {
	URL       string
	Key       ed25519.PublicKey
	Build     int
	Transport http.RoundTripper
}

func (c Channel) Configured() bool {
	u, err := url.Parse(c.URL)
	return err == nil && len(c.Key) == 32 && c.Build > 0 && u.Scheme == "https" && u.Hostname() != "" && u.User == nil &&
		u.RawQuery == "" && u.Fragment == "" && strings.HasSuffix(u.Path, "/manifest.json")
}
func (c Channel) get(ctx context.Context, name string) (io.ReadCloser, error) {
	if !c.Configured() {
		return nil, ErrInvalid
	}
	target, err := url.Parse(c.URL)
	if err != nil {
		return nil, ErrInvalid
	}
	req, err := http.NewRequestWithContext(ctx, "GET", target.ResolveReference(&url.URL{Path: name}).String(), nil)
	if err != nil {
		return nil, ErrInvalid
	}
	client := &http.Client{Transport: c.Transport, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := client.Do(req)
	if err != nil {
		return nil, ErrDownload
	}
	if resp.StatusCode != http.StatusOK {
		resp.Body.Close()
		if name == "manifest.json" && resp.StatusCode == http.StatusNotFound {
			return nil, ErrNoManifest
		}
		return nil, ErrDownload
	}
	return resp.Body, nil
}
func (c Channel) Check(ctx context.Context) (Manifest, []byte, error) {
	body, err := c.get(ctx, "manifest.json")
	if err != nil {
		return Manifest{}, nil, err
	}
	defer body.Close()
	raw, err := io.ReadAll(io.LimitReader(body, FeedLimit+1))
	if err != nil {
		return Manifest{}, nil, ErrDownload
	}
	m, err := Verify(raw, c.Key, time.Now())
	return m, raw, err
}
func (c Channel) Stage(ctx context.Context, dir string, raw []byte) (Manifest, error) {
	m, err := Verify(raw, c.Key, time.Now())
	if err != nil || !c.Configured() || m.Build <= c.Build {
		return Manifest{}, ErrInvalid
	}
	dst := filepath.Join(dir, m.Name())
	if f, err := os.Open(dst); err == nil {
		ok := m.Matches(f)
		f.Close()
		if ok {
			return m, nil
		}
	}
	body, err := c.get(ctx, m.Name())
	if err != nil {
		return Manifest{}, err
	}
	defer body.Close()
	if err = os.MkdirAll(dir, 0700); err != nil {
		return Manifest{}, ErrDownload
	}
	f, err := os.CreateTemp(dir, ".download-*")
	if err != nil {
		return Manifest{}, ErrDownload
	}
	defer os.Remove(f.Name())
	ok := m.Matches(io.TeeReader(body, f))
	err = errors.Join(f.Sync(), f.Close())
	if !ok || err != nil || ctx.Err() != nil || os.Rename(f.Name(), dst) != nil {
		return Manifest{}, ErrInvalid
	}
	return m, nil
}
