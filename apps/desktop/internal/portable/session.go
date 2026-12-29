// Package portable implements the ordinary proxy group shared by Linux and
// the embedded packet engines. Only the host controls routing and socket I/O.
package portable

import (
	"context"
	"encoding/json"
	"net/netip"
	"slices"
	"sync"
	"time"

	"autoclash/apps/desktop/internal/core"
	"autoclash/apps/desktop/internal/routing"
	"autoclash/apps/desktop/internal/selection"
	"autoclash/apps/desktop/internal/session"
	"autoclash/apps/desktop/internal/subscription"
)

type Source struct {
	ID  string `json:"id"`
	URL string `json:"url"`
}

type DomainRule struct {
	Domain  string        `json:"domain"`
	Kind    string        `json:"kind"`
	Group   routing.Group `json:"group"`
	Process string        `json:"process"`
	Network string        `json:"network"`
	Port    uint16        `json:"port"`
}

type Command struct {
	NoCDN   bool          `json:"no_cdn,omitempty"`
	Offset  int           `json:"offset,omitempty"`
	Version string        `json:"nodes_version,omitempty"`
	Action  string        `json:"action"`
	Sources []Source      `json:"sources"`
	Rules   []DomainRule  `json:"rules"`
	NodeID  string        `json:"node_id"`
	Group   routing.Group `json:"group"`
}

type State struct {
	Sources     map[string]SourceStatus `json:"source_status,omitempty"`
	Inventory   []selection.Candidate   `json:"-"`
	Progress    *Progress               `json:"progress,omitempty"`
	Version     string                  `json:"nodes_version,omitempty"`
	Count       int                     `json:"node_count,omitempty"`
	Offset      *int                    `json:"offset,omitempty"`
	State       string                  `json:"state"`
	Message     string                  `json:"message,omitempty"`
	Tunnel      bool                    `json:"tunnel"`
	Nodes       []selection.Candidate   `json:"nodes,omitempty"`
	Node        *selection.Candidate    `json:"node,omitempty"`
	Manual      bool                    `json:"manual,omitempty"`
	Measuring   bool                    `json:"measuring,omitempty"`
	SystemProxy bool                    `json:"system_proxy,omitempty"`
}

// Summary keeps status polling independent of the size of the inventory.
func (s State) Summary() State {
	s.Count = len(s.displayNodes())
	s.Nodes, s.Inventory = nil, nil
	s.Offset = nil
	return s
}

// A stale cursor returns the new summary so the client can start over.
func (s State) Page(version string, offset int) State {
	page := s.Summary()
	nodes := s.displayNodes()
	if version == "" || version != s.Version || offset < 0 || offset >= len(nodes) {
		return page
	}
	page.Nodes = nodes[offset:min(offset+128, len(nodes))]
	page.Offset = &offset
	return page
}

func ParseRules(inputs []DomainRule) ([]routing.Rule, bool) {
	if len(inputs) > 4096 {
		return nil, false
	}
	rules := make([]routing.Rule, 0, len(inputs))
	listSeen := false
	for _, item := range inputs {
		if item.Group != "" && item.Group != routing.GroupProxy || item.Process != "" || item.Port != 0 || item.Network != "" || len(item.Domain) > 1024 {
			return nil, false
		}
		kind, err := routing.ParseKind(item.Kind)
		if err != nil {
			return nil, false
		}
		if kind == routing.KindGFWList {
			if listSeen {
				return nil, false
			}
			listSeen = true
		}
		rule, err := routing.Parse(item.Domain, kind)
		if err != nil {
			return nil, false
		}
		rules = append(rules, rule)
	}
	return rules, true
}

// Resolve on the physical network and pin each node to a validated public IP.
func prepareOutbound(ctx context.Context, node subscription.RuntimeNode, options subscription.FetchOptions) core.Outbound {
	encoded, err := json.Marshal(node.Fields)
	if err != nil {
		return core.Outbound{}
	}
	defer clear(encoded)
	var fields map[string]any
	if json.Unmarshal(encoded, &fields) != nil {
		return core.Outbound{}
	}
	checked, valid := subscription.RestoreRuntimeNode(node.Node.Name, fields)
	if !valid || checked.Node.Fingerprint != node.Node.Fingerprint {
		return core.Outbound{}
	}
	lookup, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	addresses, err := subscription.ResolvePublicWith(lookup, node.Node.Server, options.LookupHost)
	if err != nil || len(addresses) == 0 {
		return core.Outbound{}
	}
	address := addresses[0]
	for _, ip := range addresses {
		if ip.Unmap().Is4() {
			address = ip.Unmap()
			break
		}
	}
	fields = checked.Fields
	fields["server"] = address.String()
	key := "servername"
	if node.Node.Type == "trojan" || node.Node.Type == "hysteria2" {
		key = "sni"
	}
	if fields[key] == nil && node.Node.Type != "ss" {
		fields[key] = node.Node.Server
	}
	return core.Outbound{Name: node.Node.Fingerprint, Fields: fields}
}

func LoadSources(ctx context.Context, sources []Source, options subscription.FetchOptions) ([]session.SourceNodes, []core.Outbound, bool) {
	result := Refresh(ctx, sources, options, nil, nil)
	return result.Groups, result.Outbounds, result.Incomplete
}

// Refresh has one owner of the incoming feed map. A round works on a private
// copy so cancellation or a network change can discard it as a unit.
func Refresh(ctx context.Context, sources []Source, options subscription.FetchOptions, previous Feeds, publish func(View)) RefreshResult {
	return RefreshStaged(ctx, sources, options, previous, publish, nil)
}

// RefreshStaged exposes at most one small, pinned preview before slow feeds
// and the full DNS pass finish. It is never a committed subscription snapshot.
func RefreshStaged(ctx context.Context, sources []Source, options subscription.FetchOptions, previous Feeds, publish func(View), early func(RefreshResult)) RefreshResult {
	feeds := make(Feeds, len(sources))
	type response struct {
		src  Source
		feed Feed
		err  error
	}
	work := make(chan Source, len(sources))
	results := make(chan response, len(sources))
	for _, src := range sources {
		if old, ok := previous[src]; ok {
			feeds[src] = old
		}
		work <- src
	}
	close(work)
	for range min(len(sources), subscription.RefreshConcurrency) {
		go func() {
			for src := range work {
				if ctx.Err() != nil {
					return
				}
				item := previous[src]
				nodes, validators, unchanged, err := subscription.RefreshSource(ctx, src.ID, src.URL, options, item.validators)
				if err == nil {
					if !unchanged {
						item.nodes = subscription.MergeInventory(item.nodes, nodes)
					}
					item.validators = validators
				}
				results <- response{src, item, err}
			}
		}()
	}
	incomplete := false
	failed := map[string]bool{}
	for i := range sources {
		select {
		case <-ctx.Done():
			return RefreshResult{Incomplete: true}
		case update := <-results:
			if ctx.Err() != nil {
				return RefreshResult{Incomplete: true}
			}
			if update.err != nil {
				failed[update.src.ID] = true
				incomplete = true
			} else {
				feeds[update.src] = update.feed
			}
			if publish != nil {
				groups, _, _ := collectFeeds(sources, feeds)
				publish(NewView(groups, "subscriptions", i+1, len(sources)))
			}
			if early != nil && update.err == nil && len(update.feed.nodes) > 0 && (i+1 < len(sources) || len(update.feed.nodes) > 12) {
				if batch := firstBatch(ctx, update.src, update.feed.nodes, options); len(batch.Outbounds) > 0 && ctx.Err() == nil {
					early(batch)
				}
				early = nil
			}
		}
	}
	groups, originals, truncated := collectFeeds(sources, feeds)
	incomplete = incomplete || truncated
	aggregated := session.Aggregate(groups)
	view := NewView(groups, "preparing", 0, len(aggregated))
	view.Failed = failed
	if publish != nil {
		publish(view)
	}
	// Share one validated lookup for repeated endpoints, scoped strictly to
	// this DNS pass. Subscription HTTP destinations and redirects never
	// consume this cache and each network refresh starts with a clean map.
	var pins sync.Map
	pinning := options
	pinning.LookupHost = func(call context.Context, host string) ([]netip.Addr, error) {
		resolve, _ := pins.LoadOrStore(host, sync.OnceValues(func() ([]netip.Addr, error) {
			return subscription.ResolvePublicWith(call, host, options.LookupHost)
		}))
		addrs, err := resolve.(func() ([]netip.Addr, error))()
		if call.Err() != nil {
			return nil, call.Err()
		}
		return addrs, err
	}
	prepared := make([]core.Outbound, len(aggregated))
	jobs := make(chan int)
	var workers sync.WaitGroup
	for range min(len(aggregated), 8) {
		workers.Go(func() {
			for index := range jobs {
				if ctx.Err() != nil {
					continue
				}
				prepared[index] = prepareOutbound(ctx, originals[aggregated[index].Node.Fingerprint], pinning)
			}
		})
	}
	for index := range aggregated {
		jobs <- index
	}
	close(jobs)
	workers.Wait()
	if ctx.Err() != nil {
		return RefreshResult{Incomplete: true}
	}
	var outbounds []core.Outbound
	// NewView may be in use by the owner. Do not mutate published slices.
	view.Nodes = slices.Clone(view.Nodes)
	for index, item := range prepared {
		if item.Name == "" {
			incomplete = true
			view.Nodes[index].ProbeStatus = "failed"
			delete(originals, aggregated[index].Node.Fingerprint)
			continue
		}
		outbounds = append(outbounds, item)
	}
	for i := range groups {
		groups[i].Nodes = slices.DeleteFunc(groups[i].Nodes, func(node subscription.Node) bool {
			_, ok := originals[node.Fingerprint]
			return !ok
		})
	}
	view.Progress = Progress{Stage: "https", Total: len(outbounds)}
	return RefreshResult{Feeds: feeds, Groups: groups, Outbounds: outbounds, Incomplete: incomplete, View: view}
}
