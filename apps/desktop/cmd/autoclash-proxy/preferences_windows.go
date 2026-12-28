package main

import (
	"encoding/json"
	"io"
	"net/url"
	"path/filepath"
	"strings"

	"autoclash/apps/desktop/internal/storage"
)

type manualSource struct {
	Name    string `json:"name,omitempty"`
	ID      string `json:"id"`
	URL     string `json:"url"`
	Enabled bool   `json:"enabled"`
}

type preferences struct {
	NoPublicCDN bool              `json:"no_public_cdn,omitempty"`
	Policy      nodePolicy        `json:"node_policy,omitempty"`
	Public      []string          `json:"public_ids"`
	AutoUpdate  bool              `json:"auto_update"`
	SilentStart bool              `json:"silent_start,omitempty"`
	AutoConnect bool              `json:"auto_connect,omitempty"`
	SystemProxy bool              `json:"system_proxy,omitempty"`
	Theme       string            `json:"theme,omitempty"`
	GameRegion  string            `json:"game_region,omitempty"`
	Sources     []manualSource    `json:"sources"`
	Rules       []json.RawMessage `json:"rules"`
}

func runPreferences(input io.Reader, output io.Writer, read bool) {
	var request preferences
	cache := userRecoveryBridge().file
	if cache.Path == "" {
		return
	}
	file := storage.UserSecretFile{Path: filepath.Join(filepath.Dir(cache.Path), "preferences.dpapi"), MaxBytes: 256 << 10}
	encoder := json.NewEncoder(output)
	if read {
		data, err := file.Load()
		defer clear(data)
		if err == nil && json.Valid(data) {
			_ = encoder.Encode(json.RawMessage(data))
		}
	} else {
		if json.NewDecoder(io.LimitReader(input, commandLimit)).Decode(&request) != nil || !request.Policy.valid() {
			return
		}
		seen := make(map[string]bool)
		for _, source := range request.Sources {
			address, err := url.Parse(source.URL)
			if err != nil || address.Scheme != "https" || address.Hostname() == "" || address.User != nil ||
				!strings.HasPrefix(source.ID, "manual-") || seen[source.ID] {
				return
			}
			seen[source.ID] = true
		}
		data, err := json.Marshal(request)
		defer clear(data)
		if err == nil && file.Save(data) == nil {
			_ = encoder.Encode(true)
		}
	}
}
