package main

import (
	"context"
	"maps"
	"net"
	"slices"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"autoclash/apps/desktop/internal/core"
	"autoclash/apps/desktop/internal/feedquality"
	"autoclash/apps/desktop/internal/probe"
	"autoclash/apps/desktop/internal/routing"
	"autoclash/apps/desktop/internal/session"
	"autoclash/apps/desktop/internal/subscription"
)

const (
	healthyProbeInterval  = 8 * time.Minute
	sourceRefreshInterval = 25 * time.Minute
	failedRefreshInterval = 3 * time.Minute
	backgroundBatch       = 32
	firstProbeTimeout     = 2500 * time.Millisecond
	firstProbeBatches     = 3
	// Bound each batch, not the entire scan.
	initializationBatch   = 1024
	backgroundConcurrency = 4
	idleBytesPerSecond    = 64 << 10
	minimumHold           = 2 * time.Minute
)

type sourceInventory struct {
	review     feedquality.Review
	failures   int
	reason     string
	nodes      []subscription.RuntimeNode
	next       time.Time
	updated    time.Time
	failed     time.Time
	validators subscription.Validators
}

type healthSample struct {
	lastCapabilityAttempt time.Time
	check                 *recoveryHTTPS
	tries                 int
	next                  time.Time
	at                    time.Time
	failure               string
	history               []measurementSample
	outbound              core.Outbound
}

type groupHold struct {
	since        time.Time
	challenger   string
	observations int
}

type adaptiveSession struct {
	probeRetryAfter      time.Time
	probes               probePool
	traffic              map[string]trafficSignal
	review               *checkJob
	confirmedReplacement checkResult
	pool                 sourcePool
	request              command
	network              string
	round                string
	path                 *physicalPath
	rules                []routing.Rule
	plan                 groupPlan
	lastSelected         map[routing.Group]string
	inventory            map[string]sourceInventory
	health               map[string]healthSample
	holds                map[routing.Group]groupHold
	changes              chan measurement
	ready                chan backgroundResult
	cancel               context.CancelFunc
	job                  context.Context
	next                 time.Time
	force                bool
	lastActivity         time.Time
	meter                sessionMeter
	bytes                int64
	deferred             bool
	forcedRunning        bool
	manualBatch          manualBatch
	resumeSweep          time.Time
	heavyAllowed         atomic.Bool
	fastUntil            time.Time
	fastRemaining        int
	rescue               rescueSchedule
}

type backgroundResult struct {
	downloads   map[string]sourceInventory
	more        bool
	sweep       sweepProgress
	since       time.Time
	latencyOnly bool
	rescue      rescueSchedule
	upkeep      bool
	resumeAt    time.Time
	round       string
	observed    map[string]capabilities
	inventory   map[string]sourceInventory
	health      map[string]healthSample
	outcome     session.Outcome
	message     string
	forced      bool
	failed      bool
	history     map[string][]probe.Sample
}

func newAdaptive(request command, rules []routing.Rule, path *physicalPath, network string, outbounds []core.Outbound, plan groupPlan, now time.Time) *adaptiveSession {
	a := &adaptiveSession{
		traffic: make(map[string]trafficSignal),
		request: request, network: network, path: path, rules: rules, plan: plan, round: request.round,
		inventory: make(map[string]sourceInventory), health: make(map[string]healthSample), holds: make(map[routing.Group]groupHold),
	}
	a.request.Recovery = nil
	if snapshot := request.Recovery; snapshot.matches(network, recoverySourceKey(request.Sources), now) {
		if len(plan.states) == 0 {
			a.lastSelected = snapshot.LastSelected
		}
		for _, src := range request.Sources {
			meta, exists := snapshot.Sources[src.ID]
			if !exists {
				continue
			}
			item := sourceInventory{failed: meta.Failed, failures: min(6, max(0, meta.Failures)), review: meta.Review.Restore(now)}
			switch meta.Reason {
			case "format", "http", "timeout", "network", "address", "blocked_dns", "size":
				item.reason = meta.Reason
			}
			if freshSample(meta.Updated, now) {
				item.updated, item.validators = meta.Updated, meta.Validators
			}
			if !meta.Next.After(now.Add(45*time.Minute)) && (!item.updated.IsZero() || freshSample(meta.Failed, now)) {
				item.next = meta.Next
			}
			a.inventory[src.ID] = item
		}
		usable := make(map[string]core.Outbound)
		for _, item := range outbounds {
			usable[item.Name] = item
		}
		for _, cached := range snapshot.Nodes {
			node, ok := subscription.RestoreRuntimeNode(cached.Name, cached.Fields)
			if !ok {
				continue
			}
			enabled := false
			for _, id := range cached.SourceIDs {
				item, exists := a.inventory[id]
				if snapshot.Sources == nil {
					if !slices.ContainsFunc(request.Sources, func(s source) bool { return s.ID == id }) {
						continue
					}
					item.updated = snapshot.FetchedAt
				} else if !exists || item.updated.IsZero() {
					continue
				}
				enabled = true
				item.nodes = append(item.nodes, node)
				a.inventory[id] = item
			}
			if !enabled {
				continue
			}
			id := node.Node.Fingerprint
			sample := healthSample{outbound: usable[id]}
			if schedule := cached.Schedule; schedule != nil && !schedule.At.After(now) {
				sample.at, sample.failure = schedule.At, safeFailure(schedule.Failure)
				sample.tries = min(64, max(0, schedule.Tries))
				if !schedule.Next.After(now.Add(35 * time.Minute)) {
					sample.next = schedule.Next
				}
				for _, entry := range schedule.History[:min(len(schedule.History), sampleHistoryLimit)] {
					entry.Failure = safeFailure(entry.Failure)
					sample.history = append(sample.history, entry)
				}
			}
			if cached.HTTPS != nil && freshSample(cached.HTTPS.At, now) && sample.tries < 2 {
				sample.check = cached.HTTPS
				if sample.at.IsZero() {
					sample.at = cached.HTTPS.At
				}
				if request.QuickStart && sample.tries == 0 {
					sample.next = time.Time{}
				}
			}
			a.health[id] = sample
		}
	}
	for _, group := range routeGroups {
		a.holds[group] = groupHold{since: now}
	}
	a.beginFirstScan(now)
	return a
}

// A short, bounded burst can obtain the first verified proxy even when a
// user starts transferring data immediately or starts in the tray.
func (a *adaptiveSession) beginFirstScan(now time.Time) {
	a.fastRemaining = 0
	a.rescue = rescueSchedule{}
	a.probeRetryAfter = time.Time{}
	if a.request.QuickStart && len(a.request.Sources) > 0 {
		a.fastRemaining = firstProbeBatches
		a.fastUntil = now.Add(45 * time.Second)
	}
}

func (a *adaptiveSession) firstScan(now time.Time) bool {
	return a.fastRemaining > 0 && now.Before(a.fastUntil) && !a.force && !a.forcedRunning &&
		(len(a.plan.states) == 0 || a.plan.states[0].Node == nil)
}

func (a *adaptiveSession) activity(ctx context.Context, engine *core.Process, now time.Time) (bool, bool) {
	call, cancel := context.WithTimeout(ctx, 800*time.Millisecond)
	defer cancel()
	var watched []string
	for _, slot := range a.plan.states {
		if slot.Node != nil {
			watched = append(watched, slot.Node.ID)
		}
	}
	activity, err := engine.Client.Activity(call, core.SelectorName(routing.GroupGame, groupName), watched...)
	a.meter.observe(activity, now, err == nil)
	if err != nil {
		a.heavyAllowed.Store(false)
		return false, true
	}
	a.observeTraffic(activity.Received, now)
	seconds := now.Sub(a.lastActivity).Seconds()
	idle := !activity.Game && (a.lastActivity.IsZero() && activity.Bytes == 0 || seconds > 0 && activity.Bytes >= a.bytes && float64(activity.Bytes-a.bytes)/seconds < idleBytesPerSecond)
	a.bytes, a.lastActivity = activity.Bytes, now
	a.heavyAllowed.Store(idle)
	return idle, activity.Game
}

func (a *adaptiveSession) hasDueNodes(now time.Time) bool {
	for _, src := range a.request.Sources {
		item := a.inventory[src.ID]
		if !freshSample(item.updated, now) {
			continue
		}
		dueReview := item.needsReview(now, time.Time{})
		for _, node := range item.nodes {
			id := node.Node.Fingerprint
			h := a.health[id]
			if !a.request.Policy.Blocked[id] && (dueReview || !now.Before(h.next) && (!item.review.Deferred() || h.check != nil || a.request.Policy.Favorites[id])) {
				return true
			}
		}
	}
	return false
}

func (a *adaptiveSession) start(ctx context.Context, binary string, idle bool, history *probe.History, current state, now time.Time) {
	if a.ready != nil || len(a.request.Sources) == 0 || !a.path.valid() {
		return
	}
	resume := !a.resumeSweep.IsZero()
	forced := a.force || resume
	if !forced && now.Before(a.probeRetryAfter) {
		return
	}
	fast := !forced && a.firstScan(now)
	if !idle && len(a.inventory) == 0 && !forced && !fast {
		return
	}
	ranks := poolRanks(current.Groups)
	upkeep := !forced && !fast && a.upkeepDue(ranks, now)
	var rescue rescueSchedule
	if !forced && !upkeep {
		// A shared outage recheck and zero-route rescue both bypass the
		// usual idle/tray pause. Fresh samples take precedence over rescue.
		wait := now.Before(a.next) && !fast
		for _, item := range a.inventory {
			if !item.review.Recheck.IsZero() && item.needsReview(now, time.Time{}) {
				wait = false
				break
			}
		}
		if wait || !a.hasDueNodes(now) {
			var due bool
			if rescue, due = a.nextRescue(now); !due {
				return
			}
			fast = true
		}
	}
	timeout := 5 * time.Minute
	if forced {
		timeout = 10 * time.Minute
	}
	job, cancel := context.WithTimeout(context.WithValue(ctx, physicalKey{}, a.path), timeout)
	changes, ready := make(chan measurement, 1), make(chan backgroundResult, 1)
	a.cancel, a.changes, a.ready = cancel, changes, ready
	a.job = job
	inventory, health := maps.Clone(a.inventory), maps.Clone(a.health)
	sources, network, force := a.request.Sources, a.network, forced
	options := probeOptions{idle: idle, force: force, refresh: a.force, first: fast, proxyOnly: a.request.proxyOnly, since: a.resumeSweep}
	a.resumeSweep = time.Time{}
	a.manualBatch = manualBatch{}
	if forced {
		options.probeCtx, a.manualBatch.cancel = context.WithCancel(job)
	}
	options.ranks, options.upkeep, options.rescue = ranks, upkeep, rescue
	resumeAt := a.next
	options.policy = a.request.Policy
	if !a.request.Light {
		options.pool = &a.probes
	}
	options.reduced = !force && !fast && (a.request.Light || !idle)
	a.force = false
	a.forcedRunning = force
	priority := make(map[string]bool)
	for _, group := range current.Groups {
		if group.Node != nil {
			priority[group.Node.ID] = true
		}
	}
	previous := history.Snapshot()
	go func() {
		localHistory := probe.NewHistory(20)
		localHistory.Restore(previous)
		result := runBackground(job, binary, sources, network, inventory, health, priority, options, &a.heavyAllowed, localHistory, func(update measurement) {
			update.Initialization = force
			// Inventory snapshots must survive counter coalescing.
			if update.Sources != nil || update.Tests != nil {
				select {
				case changes <- update:
				case <-job.Done():
				}
				return
			}
			select {
			case changes <- update:
			default:
			}
		})
		result.forced = force
		result.upkeep, result.resumeAt, result.rescue = upkeep, resumeAt, rescue
		result.history = localHistory.Snapshot()
		ready <- result
	}()
}

type probeOptions struct {
	upkeep               bool
	rescue               rescueSchedule
	probeCtx             context.Context
	since                time.Time
	discover             bool
	stocked              bool
	policy               nodePolicy
	pool                 *probePool
	ranks                map[string]int
	reduced              bool
	stopped              bool
	idle, force, refresh bool
	first, proxyOnly     bool
}

func (o probeOptions) batchLimit() int {
	if o.force {
		if len(o.ranks) > 0 {
			return 192
		}
		return initializationBatch
	}
	if o.rescue.attempts > 0 {
		return 24
	}
	if o.discover && !o.stocked {
		if len(o.ranks) > 0 {
			return 96
		}
		return 384
	}
	if o.reduced || o.first && (o.refresh || o.stopped) {
		// App launch without a connection request only warms a small sample.
		return 8
	}
	return backgroundBatch
}

func (o probeOptions) params(network, round string) session.Params {
	p := session.Params{NetworkID: network, RoundID: round, Concurrency: backgroundConcurrency}
	if o.first {
		p.Concurrency, p.Timeout = o.batchLimit(), firstProbeTimeout
		p.FirstSuccessWindow = 200 * time.Millisecond
	} else if o.force {
		p.Concurrency = windowsProbeConcurrency
	} else if o.upkeep {
		p.Concurrency = 8
	} else if o.discover && !o.stocked {
		p.Concurrency = 20
	} else if o.reduced {
		p.Concurrency = 2
	}
	return p
}

func runBackground(ctx context.Context, binary string, sources []source, network string,
	inventory map[string]sourceInventory, health map[string]healthSample, priority map[string]bool,
	options probeOptions, heavyAllowed *atomic.Bool, history *probe.History, emit func(measurement)) (result backgroundResult) {
	idle, force, refresh := options.idle, options.force, options.refresh
	result = backgroundResult{inventory: inventory, health: health, round: newRequestID(), latencyOnly: options.first}
	path := physicalFrom(ctx)
	now := time.Now()
	failed := 0
	if refresh {
		report := sourceReporter(sources, inventory, health, options, emit)
		failed = refreshSources(ctx, sources, inventory, now, options, heavyAllowed, report)
		if options.probeCtx != nil {
			// Preserve only completed downloads, before the round updates
			// source quality, node state or probe history.
			result.downloads = maps.Clone(inventory)
		}
	}
	if force && options.since.IsZero() {
		options.since = now
	}
	result.since = options.since
	if options.probeCtx != nil {
		ctx = options.probeCtx
	}
	if ctx.Err() != nil {
		return result
	}
	if failed > 0 {
		result.message = "部分订阅刷新失败，保留有效历史节点"
	}
	groups, originals := inventoryNodes(sources, inventory, time.Now())
	for id := range health {
		if _, ok := originals[id]; !ok {
			delete(health, id)
		}
	}
	nodes := session.Aggregate(groups)
	started := time.Now()
	options.stocked = enoughHealthy(health, options.policy, started)
	var plan qualityPlan
	var due, overdue []session.AggregatedNode
	var progress sweepProgress
	if options.upkeep || force {
		overdue = scheduledReviews(nodes, health, options, started)
	}
	switch {
	case options.upkeep:
		due = overdue
	case options.rescue.attempts > 0:
		due = rescueBatch(nodes, inventory, health, options, started)
	default:
		plan = planQuality(nodes, inventory, health, options.policy, options.since, started)
		due, progress = plan.candidates(nodes, inventory, health, &options, started)
	}
	orderProbes(due, options, network, history, health, now)
	if force || options.discover || options.first {
		due = spreadSources(due, options.batchLimit())
	} else {
		due = due[:min(options.batchLimit(), len(due))]
	}
	repeats := 0
	if force {
		due, repeats = prependReviews(overdue, due, health, options)
	}
	if progress.Total > 0 {
		send := emit
		result.sweep = progress
		result.sweep.Checked += len(due) - repeats
		emit = func(m measurement) {
			m.sweepProgress = progress
			if m.Stage == "https" {
				m.Checked += max(0, int(m.Completed)+len(due)-m.Total-repeats)
			}
			if m.Stage == "udp" || m.Stage == "download" {
				m.Checked += len(due) - repeats
			}
			send(m)
		}
	}
	defer func() {
		if result.failed || ctx.Err() != nil {
			return
		}
		at := time.Now()
		rememberSuccess(inventory, health, due)
		partial := plan.commit(inventory, health, result.round, at)
		if force && result.sweep.Checked == result.sweep.Total {
			restoreRecovered(inventory, health, options.policy, options.since)
		}
		if !force && len(plan.pending) > 0 {
			view := adaptiveSession{request: command{Sources: sources, Policy: options.policy}, inventory: inventory, health: health}
			result.more = partial || view.hasUnmeasured(at)
		}
	}()
	outbounds := prepareBackgroundOutbounds(ctx, due, originals, health, options, emit)
	if len(outbounds) == 0 || ctx.Err() != nil {
		return result
	}
	lease, token, err := options.pool.acquire(ctx, binary, path, outbounds)
	if err != nil {
		result.message, result.failed = "无法启动后台测速内核", true
		return result
	}
	engine := lease.process
	defer func() {
		options.pool.release(lease, token, ctx.Err() == nil && !result.failed && !force)
	}()
	var completed atomic.Int64
	available := make(map[string]core.Outbound)
	for _, item := range outbounds {
		available[item.Name] = item
	}
	for index := range groups {
		groups[index].Nodes = slices.DeleteFunc(slices.Clone(groups[index].Nodes), func(node subscription.Node) bool { return available[node.Fingerprint].Name == "" })
	}
	emit(measurement{Stage: "https", Total: len(outbounds)})
	live := &backgroundProbe{engineProbe: engineProbe{client: engine.Client, completed: &completed, health: health, fast: options.first},
		emit: emit, total: len(outbounds), tests: make(map[string]probeUpdate)}
	outcome, err := session.Run(ctx, groups, options.params(network, result.round), history, live)
	if err != nil {
		result.message, result.failed = "后台 HTTPS 测速中断", true
		return result
	}
	capabilityResults := make(map[string]capabilities)
	if !options.first && (!options.proxyOnly || force) && (idle || force) {
		candidates := outcome
		if options.upkeep {
			candidates = upkeepCapabilities(outcome, health, priority, time.Now())
		}
		capabilityResults = measureCapabilities(ctx, engine, candidates, idle, emit, capabilitySchedule{active: priority, health: health, heavy: heavyAllowed, outbounds: available})
	}
	result.observed = capabilityResults
	for i, candidate := range outcome.Candidates {
		id := candidate.ID
		tested, previous := outcome.Results[i], health[id]
		if !candidate.ProbeSucceeded {
			health[id] = recordProbeFailure(id, previous, tested.Outcome.Err, tested.ProbedAt)
			continue
		}
		check := recoveryHTTPS{At: tested.ProbedAt, Latency: tested.Outcome.LatencyMillis, SuccessRate: candidate.RecentSuccessRate}
		now := time.Now()
		if previous.check != nil {
			if freshSample(previous.check.UDPAt, now) {
				check.UDP, check.UDPAt = previous.check.UDP, previous.check.UDPAt
			}
			if freshSample(previous.check.DownloadAt, now) {
				check.DownloadBPS, check.DownloadAt = previous.check.DownloadBPS, previous.check.DownloadAt
			}
		}
		measured, attempted := capabilityResults[id]
		if attempted {
			previous.lastCapabilityAttempt = now
		}
		// Presence records a successful HTTPS observation even when the more
		// expensive capability probes were skipped for this node.
		result.observed[id] = measured
		if measured.UDP != nil {
			check.UDP, check.UDPAt = measured.UDP, now
		}
		if measured.Download != nil {
			check.DownloadBPS, check.DownloadAt = *measured.Download, now
		}
		next := now.Add(checkInterval(options.ranks[id]))
		if options.first {
			// Include these winners in the next full background round.
			next = time.Time{}
		}
		health[id] = healthSample{check: &check, outbound: available[id], next: next, at: tested.ProbedAt, lastCapabilityAttempt: previous.lastCapabilityAttempt,
			history: appendSample(previous.history, measurementSample{At: tested.ProbedAt, Passed: true, Latency: check.Latency})}
	}
	result.outcome = outcome
	return result
}

func prepareBackgroundOutbounds(ctx context.Context, due []session.AggregatedNode,
	originals map[string]subscription.RuntimeNode, health map[string]healthSample, options probeOptions, emit func(measurement)) []core.Outbound {
	if len(due) == 0 {
		return nil
	}
	emit(measurement{Stage: "preparing", Total: len(due)})
	type endpoint struct {
		outbound core.Outbound
		failure  string
	}
	results := make([]endpoint, len(due))
	// Start the first HTTPS wave as soon as a small group is pinned.
	// The DNS tail remains unmeasured and can join a later round.
	pins, stopPins := context.WithCancel(ctx)
	defer stopPins()
	var grace *time.Timer
	var firstReady sync.Once
	var completed atomic.Int64
	var workers sync.WaitGroup
	queue := make(chan int)
	workersLimit := 8
	if options.first {
		workersLimit = backgroundBatch
	}
	for range min(workersLimit, len(due)) {
		workers.Go(func() {
			for index := range queue {
				if pins.Err() != nil {
					continue
				}
				item := due[index].Node
				node := originals[item.Fingerprint]
				node.Fields = maps.Clone(node.Fields)
				if !cacheableNode(item.Name, node.Fields) {
					results[index].failure = "unsupported"
				} else {
					pinCtx, cancel := context.WithTimeout(pins, 2*time.Second)
					ok := pinServer(pinCtx, node)
					cancel()
					if pins.Err() != nil {
						continue
					}
					if !ok {
						results[index].failure = "resolve"
					} else if !options.force && !options.first && health[item.Fingerprint].tries > 0 && item.Type != "hysteria2" && !fastTCP(ctx, node) {
						results[index].failure = "unreachable"
					} else {
						results[index].outbound = core.Outbound{Name: item.Fingerprint, Fields: node.Fields}
						if options.first {
							firstReady.Do(func() {
								grace = time.AfterFunc(100*time.Millisecond, stopPins)
							})
						}
					}
				}
				emit(measurement{Stage: "preparing", Completed: completed.Add(1), Total: len(due)})
			}
		})
	}
	for i := range due {
		queue <- i
	}
	close(queue)
	workers.Wait()
	if grace != nil {
		grace.Stop()
	}
	var outbounds []core.Outbound
	for i, result := range results {
		id := due[i].Node.Fingerprint
		if result.failure != "" {
			health[id] = recordProbeFailure(id, health[id], result.failure, time.Now())
		} else if result.outbound.Name != "" {
			outbounds = append(outbounds, result.outbound)
		}
	}
	return outbounds
}

func fastTCP(ctx context.Context, node subscription.RuntimeNode) bool {
	quick, cancel := context.WithTimeout(ctx, 800*time.Millisecond)
	defer cancel()
	conn, err := physicalFrom(ctx).dial(quick, "tcp", net.JoinHostPort(node.Fields["server"].(string), strconv.Itoa(node.Node.Port)))
	if err != nil {
		return false
	}
	_ = conn.Close()
	return true
}

type refreshedSource struct {
	id   string
	item sourceInventory
}
type sourceStream struct {
	results                  <-chan refreshedSource
	total, remaining, failed int
}

func streamSources(ctx context.Context, sources []source, inventory map[string]sourceInventory, now time.Time, schedule probeOptions, heavy *atomic.Bool) *sourceStream {
	type task struct {
		src  source
		item sourceInventory
	}
	tasks := make([]task, 0, len(sources))
	for _, src := range sources {
		if item := inventory[src.ID]; schedule.force || schedule.idle && !now.Before(schedule.policy.nextRefresh(item)) {
			tasks = append(tasks, task{src, item})
		}
	}
	// Workers only receive copies. The owner can start a probe on early
	// arrivals without racing later downloads or waiting for an empty feed.
	results := make(chan refreshedSource, len(tasks))
	stream := &sourceStream{results: results, total: len(tasks), remaining: len(tasks)}
	if len(tasks) == 0 {
		return stream
	}
	opts := physicalFrom(ctx).fetchOptions()
	workers := subscription.RefreshConcurrency
	if !schedule.force && schedule.reduced {
		workers = 2
	}
	var cursor atomic.Int64
	for range min(workers, len(tasks)) {
		go func() {
			for ctx.Err() == nil {
				index := int(cursor.Add(1) - 1)
				if index >= len(tasks) {
					return
				}
				t := tasks[index]
				if schedule.force || heavy.Load() {
					t.item = fetchInventory(ctx, t.src, t.item, opts)
				}
				results <- refreshedSource{t.src.ID, t.item}
			}
		}()
	}
	return stream
}

func (s *sourceStream) receive(ctx context.Context, inventory map[string]sourceInventory, emit func(measurement)) bool {
	if s.remaining == 0 {
		return false
	}
	select {
	case <-ctx.Done():
		return false
	case result := <-s.results:
		if ctx.Err() != nil {
			return false
		}
		s.remaining--
		acceptDownload(inventory, result.id, result.item)
		if result.item.failures > 0 {
			s.failed++
		}
		if emit != nil {
			emit(measurement{Stage: "subscriptions", Completed: int64(s.total - s.remaining), Total: s.total})
		}
		return true
	}
}

func refreshSources(ctx context.Context, sources []source, inventory map[string]sourceInventory, now time.Time,
	schedule probeOptions, heavy *atomic.Bool, emit func(measurement)) int {
	stream := streamSources(ctx, sources, inventory, now, schedule, heavy)
	for stream.receive(ctx, inventory, emit) {
	}
	return stream.failed
}

// The stream owner takes an immutable display snapshot, never giving the
// transport or UI the runtime fields or conditional request validators.
func sourceReporter(sources []source, inventory map[string]sourceInventory, health map[string]healthSample,
	options probeOptions, emit func(measurement)) func(measurement) {
	view := adaptiveSession{request: command{Sources: sources, Policy: options.policy}, inventory: inventory, health: health}
	return func(progress measurement) {
		report := view.measurement(groupPlan{}, time.Now(), "subscriptions", "")
		report.Completed, report.Total = progress.Completed, progress.Total
		emit(report)
	}
}

type backgroundProbe struct {
	engineProbe
	emit  func(measurement)
	total int
	mu    sync.Mutex
	last  time.Time
	tests map[string]probeUpdate
}

// At most four compact status frames/second and an unconditional final one.
// A subscriber joining in the middle receives all current tests, not just
// the last event. Keep unverified observations out of the actual selector.
func (p *backgroundProbe) update(id string, test probeUpdate) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.tests[id] = test
	completed := p.completed.Load()
	if completed != int64(p.total) && time.Since(p.last) < 250*time.Millisecond {
		return
	}
	p.last = time.Now()
	p.emit(measurement{Stage: "https", Total: p.total, Completed: completed, Tests: maps.Clone(p.tests)})
}

func (p *backgroundProbe) Probe(ctx context.Context, node subscription.Node) probe.Outcome {
	p.update(node.Fingerprint, probeUpdate{Status: "testing"})
	result := p.engineProbe.Probe(ctx, node)
	if ctx.Err() == nil {
		test := probeUpdate{Status: "failed"}
		if result.Succeeded && result.LatencyMillis >= 0 {
			test.Status, test.Latency = "passed", result.LatencyMillis
		}
		p.update(node.Fingerprint, test)
	}
	return result
}

func recordProbeFailure(id string, old healthSample, failure string, now time.Time) healthSample {
	old.tries++
	if old.tries >= 2 {
		old.check = nil
	}
	jitter := time.Duration(0)
	if len(id) > 1 {
		jitter = time.Duration(id[0]%15) * time.Second
	}
	old.next = now.Add((30 * time.Second << min(old.tries-1, 6)) + jitter)
	old.at, old.failure = now, safeFailure(failure)
	old.history = appendSample(old.history, measurementSample{At: now, Failure: old.failure})
	return old
}

func inventoryNodes(sources []source, inventory map[string]sourceInventory, now time.Time) ([]session.SourceNodes, map[string]subscription.RuntimeNode) {
	var groups []session.SourceNodes
	originals := make(map[string]subscription.RuntimeNode)
	for _, source := range sources {
		item := inventory[source.ID]
		if !freshSample(item.updated, now) {
			continue
		}
		group := session.SourceNodes{SourceID: source.ID}
		for _, node := range item.nodes {
			id := node.Node.Fingerprint
			if _, seen := originals[id]; !seen {
				originals[id] = node
			}
			group.Nodes = append(group.Nodes, node.Node)
		}
		groups = append(groups, group)
	}
	return groups, originals
}

func (a *adaptiveSession) snapshot(now time.Time) (*recoverySnapshot, []session.SourceNodes, []core.Outbound) {
	groups, originals := inventoryNodes(a.request.Sources, a.inventory, now)
	snapshot := &recoverySnapshot{Version: recoveryVersion, Network: a.network, SourceKey: recoverySourceKey(a.request.Sources), FetchedAt: now}
	snapshot.Sources = make(map[string]sourceSchedule)
	for _, src := range a.request.Sources {
		item := a.inventory[src.ID]
		meta := sourceSchedule{Review: item.review, SourceKey: recoverySourceKey([]source{src}), Failures: item.failures, Reason: item.reason, Updated: item.updated, Next: item.next, Failed: item.failed}
		if freshSample(item.updated, now) {
			meta.Validators = item.validators
		}
		snapshot.Sources[src.ID] = meta
	}
	var outbounds []core.Outbound
	for _, item := range session.Aggregate(groups) {
		id := item.Node.Fingerprint
		sample, node := a.health[id], originals[id]
		if !cacheableNode(node.Node.Name, node.Fields) {
			// A conditional request is safe only for a complete source inventory.
			for _, sourceID := range item.SourceIDs {
				meta := snapshot.Sources[sourceID]
				meta.Validators = subscription.Validators{}
				snapshot.Sources[sourceID] = meta
			}
			continue
		}
		cached := recoveryNode{Name: node.Node.Name, SourceIDs: item.SourceIDs, Fields: node.Fields}
		if !sample.at.IsZero() {
			cached.Schedule = &probeSchedule{Tries: sample.tries, Next: sample.next, At: sample.at, Failure: sample.failure, History: boundedHistory(sample.history, len(originals))}
		}
		if sample.check != nil && freshSample(sample.check.At, now) {
			cached.HTTPS = sample.check
			if sample.outbound.Name != "" {
				outbounds = append(outbounds, sample.outbound)
			}
		}
		snapshot.Nodes = append(snapshot.Nodes, cached)
	}
	snapshot.LastSelected = lastAutomaticSelections(a.plan.states, a.health, now)
	// An offline refresh has no applied group plan. Preserve the previous
	// live choices only while the outlet is still present and healthy.
	if len(a.plan.states) == 0 {
		for _, group := range routeGroups {
			id := a.lastSelected[group]
			sample := a.health[id]
			if _, exists := originals[id]; exists && !a.request.Policy.Blocked[id] && sample.tries == 0 && sample.check.usable(now) {
				snapshot.LastSelected[group] = id
			}
		}
	}
	return snapshot, groups, outbounds
}

func (a *adaptiveSession) expired(groups []groupState, now time.Time) bool {
	var allowed map[string]subscription.RuntimeNode
	for _, item := range a.inventory {
		if len(item.nodes) != 0 && !freshSample(item.updated, now) {
			_, allowed = inventoryNodes(a.request.Sources, a.inventory, now)
			break
		}
	}
	for _, group := range groups {
		for _, candidate := range group.Nodes {
			if allowed != nil {
				if _, found := allowed[candidate.ID]; !found {
					return true
				}
			}
			check := a.health[candidate.ID].check
			if check == nil || !freshSample(check.At, now) {
				return true
			}
			if group.Group == routing.GroupDownload && !freshSample(check.DownloadAt, now) {
				return true
			}
			if group.Group == routing.GroupGame && needsGameUDP(a.rules) && !freshSample(check.UDPAt, now) {
				return true
			}
		}
	}
	return false
}

func (a *adaptiveSession) measurement(plan groupPlan, now time.Time, stage, message string) measurement {
	groups, _ := inventoryNodes(a.request.Sources, a.inventory, now)
	members := make(map[string][]string)
	for _, group := range plan.states {
		for _, candidate := range group.Nodes {
			members[candidate.ID] = append(members[candidate.ID], string(group.Group))
		}
	}
	result := measurement{Stage: stage, Message: message, Sources: make(map[string]sourceStatus)}
	for _, src := range a.request.Sources {
		item := a.inventory[src.ID]
		result.Sources[src.ID] = sourceStatus{sourceQuality: qualityFor(item, a.health, now), Updated: item.updated, Failed: item.failed, Next: a.nextRefresh(item)}
	}
	for _, item := range session.Aggregate(groups) {
		for _, sourceID := range item.SourceIDs {
			status := result.Sources[sourceID]
			status.Count++
			result.Sources[sourceID] = status
		}
		id := item.Node.Fingerprint
		sample := a.health[id]
		row := measurementNode{ID: id, History: boundedHistory(sample.history, len(a.health)), Name: item.Node.Name, Country: item.Node.Country, City: item.Node.City,
			Protocol: item.Node.Type, Sources: item.SourceIDs, At: sample.at, Failure: sample.failure, Groups: members[id]}
		if sample.check != nil {
			row.Passed = freshSample(sample.check.At, now)
			row.Latency = sample.check.Latency
			if row.At.IsZero() {
				row.At = sample.check.At
			}
			if freshSample(sample.check.UDPAt, now) {
				row.UDP = sample.check.UDP
			}
			if freshSample(sample.check.DownloadAt, now) {
				row.DownloadBPS = &sample.check.DownloadBPS
			}
		}
		if row.At.IsZero() {
			row.Status = "queued"
			if a.request.Policy.Blocked[id] {
				row.Status = "blocked"
			} else if !a.request.Policy.Favorites[id] && deferredBySources(item.SourceIDs, a.inventory) {
				row.Status = "deferred"
				result.Deferred++
			} else {
				result.Pending++
			}
		} else if sample.tries > 0 {
			row.Status = "backoff"
			if sample.tries >= 3 && !row.Passed {
				row.Status = "unavailable"
			}
			row.RetryAt = &sample.next
		}
		if !row.At.IsZero() {
			result.Completed++
		}
		result.Nodes = append(result.Nodes, row)
	}
	result.Total = len(result.Nodes)
	return result
}

func (a *adaptiveSession) commit(ctx context.Context, engine *core.Process, current *state, rules []routing.Rule,
	game bool, observed map[string]capabilities, now time.Time) (*recoverySnapshot, bool, bool) {
	snapshot, nodes, outbounds := a.snapshot(now)
	plan := planGroupsWithHealth(a.health, snapshot, nodes, outbounds, rules, a.round, a.request.GameRegion, now, a.request.proxyOnly, a.request.Policy)
	plan, invalid := a.choose(plan, current.Groups, game, observed, now)
	deferred := false
	if a.confirmedReplacement.replacement != "" && slices.Equal(a.rules, rules) {
		plan, deferred = a.selectorFailover(plan, a.confirmedReplacement)
	}
	a.confirmedReplacement = checkResult{}
	if game && !invalid && slices.Equal(a.rules, rules) && a.needsReload(rules, plan) {
		a.deferred = true
		return snapshot, false, true
	}
	ok, restored := a.apply(ctx, engine, current.Groups, rules, plan)
	if !restored {
		return snapshot, false, false
	}
	if !ok {
		current.Message = "未能应用新的节点配置"
		a.deferred = false
		return snapshot, false, !invalid
	}
	for i, group := range plan.states {
		if nodeChoice(group) != nodeChoice(current.Groups[i]) {
			a.holds[group.Group] = groupHold{since: now}
		}
		if current.Groups[i].Manual && !group.Manual {
			current.Message = "手动节点已不可用，已恢复该组自动选择"
		}
	}
	a.deferred = deferred
	wasConnected := current.Node != nil
	updateGroupState(current, plan.states)
	if current.Node != nil {
		a.fastRemaining = 0
	} else if wasConnected {
		// The last verified exit disappeared. Re-enable the bounded burst
		// without waiting for the normal busy or tray schedule.
		a.beginFirstScan(now)
		a.next = time.Time{}
	}
	snapshot.LastSelected = lastAutomaticSelections(plan.states, a.health, now)
	return snapshot, true, true
}
