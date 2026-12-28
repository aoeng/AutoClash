package subscription

// MergeInventory reconciles ONE successful feed. A failed/unchanged fetch
// must skip this function. Source association is resolved after this merge,
// so a removed membership never erases the same node in another feed.
func MergeInventory(previous, incoming []RuntimeNode) []RuntimeNode {
	if len(previous) == 0 {
		return incoming // parseRuntime already deduplicates the new feed.
	}
	byID := make(map[string]RuntimeNode, len(incoming))
	for _, node := range incoming {
		byID[node.Node.Fingerprint] = node
	}
	next := make([]RuntimeNode, 0, len(byID))
	for _, old := range previous {
		id := old.Node.Fingerprint
		if current, ok := byID[id]; ok {
			// Keep the new display metadata and the old position. Credentials
			// are part of the fingerprint, never inherit them by name.
			next = append(next, current)
			delete(byID, id)
		}
	}
	for _, node := range incoming {
		id := node.Node.Fingerprint
		if _, ok := byID[id]; ok {
			next = append(next, node)
			delete(byID, id)
		}
	}
	return next
}
