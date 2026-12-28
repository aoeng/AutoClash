package main

import (
	"context"
	"errors"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"

	"golang.org/x/sys/windows"

	"autoclash/apps/desktop/internal/core"
	"autoclash/apps/desktop/internal/probe"
	"autoclash/apps/desktop/internal/storage"
)

func waitForIdle(ctx context.Context, path *physicalPath) (uint64, bool) {
	begin, ok := path.transferred()
	if !ok {
		return 0, false
	}
	started := time.Now()
	timer := time.NewTimer(2 * time.Second)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return 0, false
	case <-timer.C:
	}
	end, ok := path.transferred()
	return end, ok && end >= begin && float64(end-begin)/time.Since(started).Seconds() < idleBytesPerSecond && !core.TunnelReady()
}

func measureWhileStopped(ctx context.Context, request command, binary string, cache *recoveryBridge, emit func(measurement)) measurement {
	force := request.Action == "initialize"
	warmup := request.Action == "warmup"
	sources := request.Sources
	if len(sources) == 0 {
		return measurement{Stage: "done", Message: "没有已启用的订阅"}
	}
	rules, err := parseCommandRules(request, true)
	if err != nil || recoverySourceKey(sources) == "" {
		return measurement{Stage: "failed", Message: "订阅或分组规则无效"}
	}
	path := capturePhysical()
	if path == nil || core.TunnelReady() {
		if warmup {
			return loadMeasurementHistory(cache.file, sources)
		}
		if force {
			return measurement{Stage: "failed", Message: "无法取得独立的物理网卡与 DNS，请检查网络后重试"}
		}
		return measurement{Stage: "idle"}
	}
	// A completed batch is checkpointed before continuing. Leave enough
	// time for large lists, but stay inside the recovery validity window.
	timeout := 50 * time.Minute
	var end uint64
	if force || warmup {
		end, _ = path.transferred()
	} else {
		var idle bool
		end, idle = waitForIdle(ctx, path)
		if !idle {
			return measurement{Stage: "idle"}
		}
	}
	network, now := networkID(), time.Now()
	job, cancel := context.WithTimeout(context.WithValue(ctx, physicalKey{}, path), timeout)
	defer cancel()
	_, request.Recovery = cache.begin(sources, network)
	request.QuickStart = false
	a := newAdaptive(request, rules, path, network, nil, groupPlan{}, now)
	if warmup && a.hasFreshProxy(now) {
		if report := loadMeasurementHistory(cache.file, sources); report.Stage == "done" && report.Total > 0 && report.Completed == int64(report.Total) {
			return report
		}
	}
	if warmup || force {
		// The nodes page can open after the old UI details were released.
		initial := a.measurement(groupPlan{}, now, "subscriptions", "")
		initial.Completed, initial.Total = 0, len(sources)
		emit(initial)
	}
	history := probe.NewHistory(20)
	store, _ := storage.OpenHistoryStore(filepath.Join(filepath.Dir(cache.file.Path), "initialization-history.json"))
	if store != nil {
		history.Restore(store.Snapshot())
	}
	var heavy atomic.Bool
	heavy.Store(true)
	var monitor sync.WaitGroup
	monitor.Go(func() {
		tick := time.NewTicker(2 * time.Second)
		defer tick.Stop()
		previous, measured := end, now
		for {
			select {
			case <-job.Done():
				return
			case <-tick.C:
				current, ok := path.transferred()
				at := time.Now()
				if core.TunnelReady() || !path.valid() || networkID() != network {
					cancel()
					return
				}
				if !force {
					heavy.Store(ok && current >= previous && float64(current-previous)/at.Sub(measured).Seconds() < idleBytesPerSecond)
				}
				previous, measured = current, at
			}
		}
	})
	options := probeOptions{idle: true, force: force, refresh: force, first: warmup, stopped: true, policy: request.Policy}
	var pending *sourceStream
	reportSource := sourceReporter(sources, a.inventory, a.health, options, emit)
	if !force {
		pending = streamSources(job, sources, a.inventory, now, options, &heavy)
		for !a.hasDueNodes(time.Now()) && pending.receive(job, a.inventory, reportSource) {
		}
	}
	result := runBackground(job, binary, sources, network, a.inventory, a.health, nil, options, &heavy, history, emit)
	if pending != nil && !result.failed && job.Err() == nil {
		if pending.remaining > 0 && len(result.outcome.Results) > 0 {
			// Make the first results available before slower feeds finish.
			report := a.saveStopped(job, cache.file, result.round, result.message)
			if report.Stage == "done" {
				report.Stage, report.HistorySaved = "subscriptions", false
				report.Completed, report.Total = int64(pending.total-pending.remaining), pending.total
				emit(report)
			}
		}
		for pending.receive(job, a.inventory, reportSource) {
		}
		if pending.failed > 0 {
			result.message = "部分订阅刷新失败，保留有效历史节点"
		}
	}
	// Resume the same inventory, never fetch subscriptions again mid-scan.
	// The monitor cancels the whole job on network or tunnel changes. Each
	// batch gets its own probe round and never reuses a canceled result.
	for job.Err() == nil && !result.failed && (force || heavy.Load()) {
		more := result.continuing()
		if !force && pending != nil && !more {
			more = a.hasUnmeasured(time.Now())
		}
		if !more || !force && a.restAfterBatch(time.Now()) {
			break
		}
		pending = nil
		checkpoint := a.saveStopped(job, cache.file, result.round, result.message)
		if checkpoint.Stage != "done" {
			cancel()
			monitor.Wait()
			return checkpoint
		}
		if store != nil && len(result.outcome.Results) > 0 {
			_ = store.Save(history.Snapshot())
		}
		emit(result.checkpoint(checkpoint))
		if !force {
			select {
			case <-job.Done():
				continue
			case <-time.After(time.Second):
			}
			if !heavy.Load() {
				break
			}
		}
		previousMessage := result.message
		options = probeOptions{idle: true, force: force, since: result.since, stopped: true, policy: request.Policy}
		result = runBackground(job, binary, sources, network, a.inventory, a.health, nil, options, &heavy, history, emit)
		if result.message == "" {
			result.message = previousMessage
		}
	}
	err = job.Err()
	cancel()
	monitor.Wait()
	if errors.Is(err, context.DeadlineExceeded) {
		return measurement{Stage: "failed", Message: "本轮测速超时"}
	}
	if err != nil || ctx.Err() != nil || core.TunnelReady() || !path.valid() || networkID() != network {
		return measurement{Stage: "canceled"}
	}
	if result.failed {
		return measurement{Stage: "failed", Message: result.message}
	}
	if store != nil && len(result.outcome.Results) > 0 {
		_ = store.Save(history.Snapshot())
	}
	a.inventory, a.health = result.inventory, result.health
	return a.saveStopped(ctx, cache.file, result.round, result.message)
}

func (a *adaptiveSession) saveStopped(ctx context.Context, file storage.UserSecretFile, round, message string) measurement {
	now := time.Now()
	a.pruneHealth(now)
	snapshot, groups, _ := a.snapshot(now)
	// Stopped mode only labels eligible groups. DNS is pinned again on start.
	var eligible []core.Outbound
	for id, sample := range a.health {
		if sample.check != nil {
			eligible = append(eligible, core.Outbound{Name: id})
		}
	}
	plan := planGroups(snapshot, groups, eligible, a.rules, round, a.request.GameRegion, now, false, a.request.Policy)
	report := a.measurement(plan, now, "done", message)
	if report.Total == 0 && report.Message == "" {
		report.Message = "已启用的订阅没有可导入的节点"
	}
	if ctx.Err() != nil || core.TunnelReady() || !a.path.valid() || networkID() != a.network {
		return measurement{Stage: "canceled"}
	}
	return saveUserMeasurement(file, snapshot, report)
}

// newAdaptive has already checked the user snapshot, network and enabled
// sources. A fresh HTTPS result is sufficient to skip opening a probe engine.
func (a *adaptiveSession) hasFreshProxy(now time.Time) bool {
	for id, sample := range a.health {
		if a.request.Policy.Blocked[id] {
			continue
		}
		check := sample.check
		if check != nil && freshSample(check.At, now) && check.Latency >= 0 && check.SuccessRate > 0 && check.SuccessRate <= 1 {
			return true
		}
	}
	return false
}

func (p *physicalPath) transferred() (uint64, bool) {
	row := windows.MibIfRow2{InterfaceIndex: p.index}
	if windows.GetIfEntry2Ex(windows.MibIfEntryNormal, &row) != nil {
		return 0, false
	}
	return row.InOctets + row.OutOctets, true
}
