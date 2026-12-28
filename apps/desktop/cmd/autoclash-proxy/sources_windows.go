package main

import (
	"context"
	"errors"
	"net/url"
	"slices"
	"strings"
	"time"

	"autoclash/apps/desktop/internal/subscription"
)

type sourceQuality struct {
	LowRounds   int       `json:"low_rounds,omitempty"`
	LastSuccess time.Time `json:"last_success,omitzero"`
	ReviewAt    time.Time `json:"review_at,omitzero"`
	Reduced     bool      `json:"reduced,omitempty"`
	Tested      int       `json:"tested"`
	Passed      int       `json:"passed"`
	Average     int       `json:"average_ms"`
	Score       int       `json:"score"`
	Failures    int       `json:"failures"`
	Reason      string    `json:"reason,omitempty"`
}

func qualityFor(item sourceInventory, health map[string]healthSample, now time.Time) sourceQuality {
	q := sourceQuality{Failures: item.failures, Reason: item.reason, LowRounds: item.review.LowRounds, LastSuccess: item.review.LastSuccess, ReviewAt: item.review.Retry(), Reduced: item.review.Reduced()}
	if !freshSample(item.updated, now) {
		return q
	}
	seen := map[string]bool{}
	total, count := 0, 0
	for _, node := range item.nodes {
		id := node.Node.Fingerprint
		if seen[id] {
			continue
		}
		seen[id] = true
		h := health[id]
		if freshSample(h.at, now) || h.check != nil && freshSample(h.check.At, now) {
			q.Tested++
		}
		if h.check != nil && h.check.At.After(q.LastSuccess) && !h.check.At.After(now) {
			q.LastSuccess = h.check.At
		}
		if h.check != nil && h.tries == 0 && freshSample(h.check.At, now) {
			q.Passed++
		}
		if h.check == nil || h.tries > 0 || !freshSample(h.check.At, now) {
			continue
		}
		before := count
		for _, sample := range h.history {
			if sample.Passed && sample.Latency > 0 {
				total += sample.Latency
				count++
			}
		}
		if before == count && h.check != nil && h.check.Latency > 0 {
			total += h.check.Latency
			count++
		}
	}
	if count > 0 {
		q.Average = total / count
	}
	if len(seen) > 0 && q.Passed > 0 {
		q.Score = max(0, 70*q.Passed/len(seen)+max(0, 30-q.Average/20)-min(30, q.Failures*10))
	}
	if q.Reduced {
		q.Score = 0
	}
	return q
}

func failureClass(err error) string {
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		return "timeout"
	case errors.Is(err, subscription.ErrFetchStatus):
		return "http"
	case errors.Is(err, subscription.ErrForbiddenFetchHost):
		return "blocked_dns"
	case errors.Is(err, subscription.ErrInvalidFetchURL), errors.Is(err, subscription.ErrTooManyRedirects):
		return "address"
	case errors.Is(err, subscription.ErrOversized):
		return "size"
	case errors.Is(err, subscription.ErrEmptySubscription), errors.Is(err, subscription.ErrNoSupportedNodes), errors.Is(err, subscription.ErrUnsupportedFormat):
		return "format"
	default:
		return "network"
	}
}

func (item *sourceInventory) finish(now time.Time, err error) {
	if err != nil {
		item.failures = min(item.failures+1, 6)
		item.failed, item.reason = now, failureClass(err)
		item.next = now.Add(min(45*time.Minute, failedRefreshInterval<<(item.failures-1)))
		return
	}
	item.failures, item.reason = 0, ""
	item.updated, item.next = now, now.Add(sourceRefreshInterval)
}

func inventoryOptions(src source, options subscription.FetchOptions) subscription.FetchOptions {
	// Large public URI lists are common. Preserve the normal ceiling for
	// manual subscriptions and structured YAML.
	if u, err := url.Parse(src.URL); err == nil && u.Host == "raw.githubusercontent.com" && !strings.HasPrefix(src.ID, "manual-") && options.MaxBytes == 0 {
		options.MaxBytes = 12 << 20
	}
	return options
}

func fetchInventory(ctx context.Context, src source, item sourceInventory, options subscription.FetchOptions) sourceInventory {
	options = inventoryOptions(src, options)
	options.NoCDN = src.NoCDN
	nodes, validators, unchanged, err := subscription.RefreshSource(ctx, src.ID, src.URL, options, item.validators)
	if err == nil {
		if !unchanged {
			item.nodes = subscription.MergeInventory(item.nodes, nodes)
		}
		item.validators = validators
	}
	item.finish(time.Now(), err)
	return item
}

type sourceJob struct {
	src    source
	cancel context.CancelFunc
}
type sourceResult struct {
	job  *sourceJob
	item sourceInventory
}

type sourcePool struct {
	running map[string]*sourceJob
	ready   chan sourceResult
}

func (p *sourcePool) retain(sources []source) {
	for id, job := range p.running {
		if !slices.Contains(sources, job.src) {
			job.cancel()
			delete(p.running, id)
		}
	}
}
func (p *sourcePool) accept(result sourceResult) bool {
	job := result.job
	if p.running[job.src.ID] != job {
		return false
	}
	job.cancel()
	delete(p.running, job.src.ID)
	return true
}

// Only the session loop owns the inventory. Workers return immutable results
// keyed by the exact job, so even a disable/re-enable cannot revive an old one.
func (a *adaptiveSession) scheduleSources(ctx context.Context, now time.Time) {
	if !a.path.valid() || a.force || a.forcedRunning || !a.heavyAllowed.Load() && !a.firstScan(now) {
		return
	}
	p := &a.pool
	if p.running == nil {
		p.running = map[string]*sourceJob{}
		p.ready = make(chan sourceResult, 4)
	}
	due := a.dueSources(now)
	if len(due) == 0 {
		return
	}
	options := a.path.fetchOptions()
	for _, src := range due {
		jobCtx, cancel := context.WithCancel(ctx)
		job := &sourceJob{src, cancel}
		p.running[src.ID] = job
		item := a.inventory[src.ID]
		go func() {
			result := sourceResult{job, fetchInventory(jobCtx, src, item, options)}
			select {
			case p.ready <- result:
			case <-jobCtx.Done():
			}
		}()
	}
}

func (a *adaptiveSession) dueSources(now time.Time) []source {
	p := &a.pool
	limit := 4
	if a.request.Light && !a.firstScan(now) {
		limit = 1
	}
	if len(p.running) >= limit {
		return nil
	}
	var due []source
	scores := map[string]int{}
	for _, src := range a.request.Sources {
		item := a.inventory[src.ID]
		if p.running[src.ID] == nil && !now.Before(a.nextRefresh(item)) {
			due = append(due, src)
			scores[src.ID] = qualityFor(item, a.health, now).Score
			if item.review.Reduced() {
				scores[src.ID] = -1
			}
		}
	}
	slices.SortStableFunc(due, func(x, y source) int {
		if delta := scores[y.ID] - scores[x.ID]; delta != 0 {
			return delta
		}
		return strings.Compare(x.ID, y.ID)
	})

	return due[:min(len(due), limit-len(p.running))]
}

func (a *adaptiveSession) changeSources(request command, now time.Time) {
	a.cancelReview()
	clear(a.traffic)
	a.pool.retain(request.Sources)
	for _, src := range a.request.Sources {
		// Changing the delivery route cancels the old job but does not
		// invalidate the original source or its last confirmed inventory.
		if !slices.ContainsFunc(request.Sources, func(next source) bool { return next.ID == src.ID && next.URL == src.URL }) {
			delete(a.inventory, src.ID)
		}
	}
	a.request.Sources = request.Sources
	a.request.CacheRequest = request.CacheRequest
	a.round = newRequestID()
	a.next = time.Time{}
	if a.cancel != nil {
		a.cancel()
	}
	a.ready, a.changes, a.cancel = nil, nil, nil
	a.probes.reset()
	a.force, a.forcedRunning = false, false
	a.resumeSweep = time.Time{}
	a.pruneHealth(now)
	a.beginFirstScan(now)
}

func (a *adaptiveSession) pruneHealth(now time.Time) {
	_, valid := inventoryNodes(a.request.Sources, a.inventory, now)
	for id := range a.health {
		if _, ok := valid[id]; !ok {
			delete(a.health, id)
		}
	}
}

// Coalesce all completed downloads in one route-check tick without waiting
// for other requests or resetting their independent deadlines.
func (a *adaptiveSession) collectSources() bool {
	changed := false
	for {
		select {
		case result := <-a.pool.ready:
			if a.pool.accept(result) {
				acceptDownload(a.inventory, result.job.src.ID, result.item)
				changed = true
			}
		default:
			return changed
		}
	}
}
