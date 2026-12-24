package main

import (
	"autoclash/apps/desktop/internal/routing"
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"io"
	"net/url"
	"slices"
	"strings"
	"unicode/utf8"
)

const backupMagic = "AutoClash-backup-v1\x00"
const maxConfig = 256 << 10

var errBackup = errors.New("invalid backup")

func strictJSON(data []byte, dst any) error {
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if decoder.Decode(dst) != nil || decoder.Decode(new(any)) != io.EOF {
		return errBackup
	}
	return nil
}

// Only application settings may cross the machine boundary. The receiving
// device's update policy, runtime credentials and probe cache stay local.
func portablePreferences(raw []byte) ([]byte, error) {
	var p preferences
	if len(raw) > maxConfig || strictJSON(raw, &p) != nil || p.Rules == nil || p.Sources == nil || p.Public == nil ||
		len(p.Rules) > 4096 || len(p.Sources) > 128 || len(p.Public) > 256 || len(p.GameRegion) > 160 ||
		!slices.Contains([]string{"light", "dark", "system"}, p.Theme) {
		return nil, errBackup
	}
	seen := map[string]bool{}
	for _, id := range p.Public {
		if id == "" || len(id) > 128 || strings.HasPrefix(id, "manual-") || seen[id] {
			return nil, errBackup
		}
		seen[id] = true
	}
	urls := map[string]bool{}
	for _, src := range p.Sources {
		u, err := url.Parse(src.URL)
		if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || len(src.ID) > 128 || len(src.Name) > 256 || !strings.HasPrefix(src.ID, "manual-") || seen[src.ID] || urls[src.URL] {
			return nil, errBackup
		}
		seen[src.ID], urls[src.URL] = true, true
	}
	for _, row := range p.Rules {
		var r struct {
			Domain    string `json:"domain"`
			Scope     string `json:"scope"`
			Kind      string `json:"kind"`
			Group     string `json:"group"`
			Enabled   *bool  `json:"enabled"`
			Transport string `json:"transport"`
			Process   string `json:"process"`
			Port      uint16 `json:"port"`
		}
		if strictJSON(row, &r) != nil || r.Enabled == nil || (r.Kind != "user" && r.Kind != "builtin") ||
			!slices.Contains([]string{"exact", "subtree", "subdomains", "cidr"}, r.Scope) ||
			!slices.Contains([]string{"proxy", "game", "download"}, r.Group) ||
			!slices.Contains([]string{"any", "tcp", "udp"}, r.Transport) {
			return nil, errBackup
		}
		network := r.Transport
		if network == "any" {
			network = ""
		}
		if _, err := parseRules([]domainRule{{Domain: r.Domain, Kind: r.Scope, Group: routing.Group(r.Group), Process: r.Process, Network: network, Port: r.Port}}); err != nil {
			return nil, errBackup
		}
	}
	p.AutoUpdate = false
	p.Policy = nodePolicy{}
	p.SilentStart, p.AutoConnect, p.SystemProxy = false, false, false
	return json.Marshal(p)
}

func backupCipher(pass string, salt []byte) (cipher.AEAD, error) {
	if utf8.RuneCountInString(pass) < 10 || len(pass) > 1024 {
		return nil, errBackup
	}
	key, err := pbkdf2.Key(sha256.New, pass, salt, 600000, 32)
	if err != nil {
		return nil, errBackup
	}
	defer clear(key)
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, errBackup
	}
	return cipher.NewGCMWithRandomNonce(block)
}

func exportBackup(pass string, raw []byte) ([]byte, error) {
	data, err := portablePreferences(raw)
	if err != nil {
		return nil, errBackup
	}
	defer clear(data)
	salt := make([]byte, 16)
	rand.Read(salt)
	aead, err := backupCipher(pass, salt)
	if err != nil {
		return nil, errBackup
	}
	header := append([]byte(backupMagic), salt...)
	return append(header, aead.Seal(nil, nil, data, header)...), nil
}

func importBackup(pass string, data []byte) ([]byte, error) {
	n := len(backupMagic) + 16
	if len(data) < n+28 || len(data) > maxConfig+n+28 || !bytes.HasPrefix(data, []byte(backupMagic)) {
		return nil, errBackup
	}
	aead, err := backupCipher(pass, data[len(backupMagic):n])
	if err != nil {
		return nil, errBackup
	}
	raw, err := aead.Open(nil, nil, data[n:], data[:n])
	if err != nil {
		return nil, errBackup
	}
	defer clear(raw)
	return portablePreferences(raw)
}
