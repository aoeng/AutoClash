package main

import (
	"autoclash/apps/desktop/internal/routing"
	"autoclash/apps/desktop/internal/selection"
	"strings"
	"time"
)

// Fingerprints alone never confer eligibility. The policy only orders or
// narrows candidates from the current, validated subscription snapshot.
type nodePolicy struct {
	Favorites      map[string]bool `json:"favorites,omitempty"`
	Blocked        map[string]bool `json:"blocked,omitempty"`
	ProxyRegion    string          `json:"proxy_region,omitempty"`
	DownloadRegion string          `json:"download_region,omitempty"`
	RefreshMinutes int             `json:"refresh_minutes,omitempty"`
}

func (p nodePolicy) valid() bool {
	if len(p.Favorites)+len(p.Blocked) > 1024 || len(p.ProxyRegion) > 160 || len(p.DownloadRegion) > 160 {
		return false
	}
	switch p.RefreshMinutes {
	case 0, 10, 25, 40:
	default:
		return false
	}
	for _, set := range []map[string]bool{p.Favorites, p.Blocked} {
		for id, on := range set {
			if !on || len(id) != 64 || strings.Trim(id, "0123456789abcdef") != "" || p.Blocked[id] && p.Favorites[id] {
				return false
			}
		}
	}
	return true
}
func (p nodePolicy) rank(group routing.Group, game string, n selection.Candidate) int {
	region := p.ProxyRegion
	if group == routing.GroupGame {
		region = game
	} else if group == routing.GroupDownload {
		region = p.DownloadRegion
	}
	rank := 0
	if region != "" && n.Country == region {
		rank += 2
	}
	if p.Favorites[n.ID] {
		rank++
	}
	return rank
}

func (a *adaptiveSession) nextRefresh(item sourceInventory) time.Time {
	return a.request.Policy.nextRefresh(item)
}
func (p nodePolicy) nextRefresh(item sourceInventory) time.Time {
	if item.failures != 0 || item.updated.IsZero() || item.next.IsZero() || p.RefreshMinutes == 0 {
		return item.next
	}
	return item.updated.Add(time.Duration(p.RefreshMinutes) * time.Minute)
}
