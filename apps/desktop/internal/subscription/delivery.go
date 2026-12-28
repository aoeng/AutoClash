package subscription

import (
	"context"
	"net/http"
	"strings"
	"time"
)

// Only public paths from the shipped catalog may leave the original host.
// Check both ID and byte-for-byte URL, including branch and lack of query.
// The test compares the entire allowlist against data/sources/catalog.json.
var publicPaths = map[string]string{
	"pawdroid-free-servers-sub":                     "Pawdroid/Free-servers/main/sub",
	"free-nodes-v2rayfree-sub":                      "free-nodes/v2rayfree/main/sub",
	"leon406-subcrawler-vless":                      "Leon406/SubCrawler/master/sub/share/vless",
	"leon406-subcrawler-hysteria2":                  "Leon406/SubCrawler/master/sub/share/hysteria2",
	"leon406-subcrawler-a11":                        "Leon406/SubCrawler/main/sub/share/a11",
	"peasoft-nomorewalls-mihomo":                    "peasoft/NoMoreWalls/master/list.meta.yml",
	"mahdibland-shadowsocksaggregator-eternity":     "mahdibland/ShadowsocksAggregator/master/Eternity.yml",
	"mahdibland-shadowsocksaggregator-eternity-air": "mahdibland/ShadowsocksAggregator/master/EternityAir.yml",
	"yaney01-chromego-merge-mihomo":                 "yaney01/chromego_merge/main/sub/merged_proxies_new.yaml",
}

const rawOrigin = "https://raw.githubusercontent.com/"
const publicCDN = "https://gcore.jsdelivr.net/gh/"
const contentsAPI = "https://api.github.com/repos/"

func publicRoutes(id, address string, noCDN bool) []string {
	entry, known := publicPaths[id]
	if !known || address != rawOrigin+entry {
		return nil
	}
	parts := strings.SplitN(entry, "/", 4)
	repo, ref, path := parts[0]+"/"+parts[1], parts[2], parts[3]
	raw := []string{address, contentsAPI + repo + "/contents/" + path + "?ref=" + ref}
	if noCDN {
		return raw
	}
	return append([]string{publicCDN + repo + "@" + ref + "/" + path}, raw...)
}

// RefreshSource shares a single deadline across candidate routes. A route
// must parse as a subscription (or confirm the same resource via 304).
// Only the final result contributes to the source's failure counter.
func RefreshSource(ctx context.Context, id, address string, options FetchOptions, previous Validators) ([]RuntimeNode, Validators, bool, error) {
	routes := publicRoutes(id, address, options.NoCDN)
	if len(routes) == 0 {
		return RefreshRuntime(ctx, address, options, previous)
	}
	ctx, cancel := context.WithTimeout(ctx, RefreshTimeout)
	defer cancel()
	var last error
	for i, route := range routes {
		if ctx.Err() != nil {
			return nil, Validators{}, false, ctx.Err()
		}
		attempt := ctx
		var done context.CancelFunc
		if i < len(routes)-1 {
			attempt, done = context.WithTimeout(ctx, 18*time.Second)
		}
		options.githubContents = strings.HasPrefix(route, contentsAPI)
		nodes, validators, unchanged, err := RefreshRuntime(attempt, route, options, previous)
		expired := attempt.Err()
		if done != nil {
			done()
		}
		if err == nil && expired == nil {
			return nodes, validators, unchanged, nil
		}
		if expired != nil {
			err = expired
		}
		last = err
	}
	return nil, Validators{}, false, last
}

func selectRawContent(r *http.Request) {
	r.Header.Del("Accept")
	if r.URL.Scheme == "https" && r.URL.Host == "api.github.com" {
		r.Header.Set("Accept", "application/vnd.github.raw+json")
	}
}
