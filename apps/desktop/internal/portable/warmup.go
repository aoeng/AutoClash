package portable

import (
	"context"
	"time"

	"autoclash/apps/desktop/internal/core"
	"autoclash/apps/desktop/internal/session"
	"autoclash/apps/desktop/internal/subscription"
)

func firstBatch(ctx context.Context, src Source, nodes []subscription.RuntimeNode, opts subscription.FetchOptions) RefreshResult {
	call, cancel := context.WithTimeout(ctx, 750*time.Millisecond)
	defer cancel()
	type pin struct {
		node subscription.Node
		out  core.Outbound
	}
	count := min(12, len(nodes))
	ready := make(chan pin, count)
	for i := range count {
		n := nodes[i*len(nodes)/count]
		go func() { ready <- pin{n.Node, prepareOutbound(call, n, opts)} }()
	}
	group := session.SourceNodes{SourceID: src.ID}
	batch := RefreshResult{Early: true}
	seen := map[string]bool{}
	var grace <-chan time.Time
collect:
	for range count {
		select {
		case <-call.Done():
			break collect
		case <-grace:
			break collect
		case p := <-ready:
			if p.out.Name == "" || seen[p.out.Name] {
				continue
			}
			seen[p.out.Name] = true
			batch.Outbounds = append(batch.Outbounds, p.out)
			group.Nodes = append(group.Nodes, p.node)
			if grace == nil {
				grace = time.After(100 * time.Millisecond)
			}
		}
	}
	batch.Groups = []session.SourceNodes{group}
	batch.View = NewView(batch.Groups, "https", 0, len(batch.Outbounds))
	return batch
}
