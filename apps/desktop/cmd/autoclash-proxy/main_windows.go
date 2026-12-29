// The Windows desktop client owns this helper through its stdin/stdout pipes.
package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"maps"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"golang.org/x/sys/windows"

	"autoclash/apps/desktop/internal/core"
	"autoclash/apps/desktop/internal/probe"
	"autoclash/apps/desktop/internal/routing"
	"autoclash/apps/desktop/internal/selection"
	"autoclash/apps/desktop/internal/session"
	"autoclash/apps/desktop/internal/storage"
	"autoclash/apps/desktop/internal/subscription"
	"autoclash/apps/desktop/internal/systemproxy"
)

const groupName = "AutoClash"
const windowsProbeConcurrency = 48

type source struct {
	NoCDN bool   `json:"no_cdn,omitempty"`
	ID    string `json:"id"`
	URL   string `json:"url"`
}

type domainRule struct {
	Domain  string        `json:"domain"`
	Kind    string        `json:"kind"`
	Group   routing.Group `json:"group,omitempty"`
	Process string        `json:"process,omitempty"`
	Network string        `json:"network,omitempty"`
	Port    uint16        `json:"port,omitempty"`
}

type command struct {
	Host          string     `json:"host,omitempty"`
	Policy        nodePolicy `json:"node_policy,omitempty"`
	Details       bool       `json:"details,omitempty"`
	Light         bool       `json:"light,omitempty"`
	Delta         bool       `json:"delta,omitempty"`
	ProgressDelta bool       `json:"progress_delta,omitempty"`
	Revision      uint64     `json:"revision,omitempty"`
	Recovering    bool       `json:"recovering,omitempty"`
	round         string
	proxyOnly     bool
	GameRegion    string            `json:"game_region,omitempty"`
	Action        string            `json:"action"`
	Sources       []source          `json:"sources"`
	Rules         []domainRule      `json:"rules"`
	GroupRules    []domainRule      `json:"group_rules,omitempty"`
	NodeID        string            `json:"node_id"`
	Group         routing.Group     `json:"group,omitempty"`
	CacheRequest  string            `json:"cache_request,omitempty"`
	Recovery      *recoverySnapshot `json:"recovery,omitempty"`
	QuickStart    bool              `json:"quick_start,omitempty"`
}

type state struct {
	TunnelStartup  *core.TunnelStartup   `json:"tunnel_startup,omitempty"`
	State          string                `json:"state"`
	Rates          *rateFrame            `json:"rates,omitempty"`
	Temporary      []temporaryRule       `json:"temporary,omitempty"`
	Resumed        bool                  `json:"resumed,omitempty"`
	ProgressOnly   bool                  `json:"progress_only,omitempty"`
	ReuseNodes     bool                  `json:"reuse_nodes,omitempty"`
	SourceRevision uint64                `json:"source_revision,omitempty"`
	Service        *serviceInfo          `json:"service,omitempty"`
	RuleAck        *ruleAck              `json:"rule_ack,omitempty"`
	Retry          string                `json:"retry,omitempty"`
	Message        string                `json:"message,omitempty"`
	Proxy          string                `json:"proxy,omitempty"`
	Nodes          []selection.Candidate `json:"nodes,omitempty"`
	Node           *selection.Candidate  `json:"node,omitempty"`
	Manual         bool                  `json:"manual,omitempty"`
	Failures       []failure             `json:"failures,omitempty"`
	Tunnel         bool                  `json:"tunnel,omitempty"`
	Grouped        bool                  `json:"grouped,omitempty"`
	Groups         []groupState          `json:"groups,omitempty"`
	Background     *measurement          `json:"background,omitempty"`
}

type failure struct {
	Host  string `json:"host"`
	Count int    `json:"count"`
}

type prepared struct {
	cleanupFailed bool
	process       *core.Process
	result        state
	cacheRequest  string
	recovery      *recoverySnapshot
	adaptive      *adaptiveSession
}

func main() {
	direct := flag.Bool("direct", false, "run a direct-only Windows system proxy until Enter or Ctrl+C")
	tun := flag.Bool("tun", false, "connect to the installed Windows TUN service")
	measure := flag.Bool("measure", false, "measure enabled subscriptions without changing Windows routes")
	preferences := flag.Bool("preferences", false, "load or save current-user settings through stdin/stdout")
	readPreferences := flag.Bool("read-preferences", false, "read current-user settings through stdout")
	serviceSID := flag.String("service-sid", "", "run under the service manager for this Windows user")
	status := flag.Bool("service-status", false, "check local TUN service compatibility")
	validate := flag.Bool("validate-rules", false, "validate a draft without opening a tunnel")
	maintenance := flag.Bool("maintenance", false, "Windows backup and trusted release maintenance")
	flag.Parse()
	if *maintenance {
		runMaintenance(os.Stdin, os.Stdout)
		return
	}
	if *status {
		reportService()
		return
	}
	if *validate {
		var req command
		if json.NewDecoder(io.LimitReader(os.Stdin, commandLimit)).Decode(&req) == nil {
			_, err := parseCommandRules(req, true)
			_ = json.NewEncoder(os.Stdout).Encode(err == nil)
		}
		return
	}
	if *serviceSID != "" {
		os.Exit(runService(*serviceSID))
	}
	if *tun {
		os.Exit(bridgeService())
	}
	if *measure {
		runMeasurement()
		return
	}
	if *preferences || *readPreferences {
		runPreferences(os.Stdin, os.Stdout, *readPreferences)
		return
	}
	exe, err := os.Executable()
	if err != nil {
		os.Exit(1)
	}
	local := os.Getenv("LOCALAPPDATA")
	if local == "" {
		os.Exit(1)
	}
	directory := filepath.Join(local, "AutoClash")
	output := json.NewEncoder(os.Stdout)
	if err := os.MkdirAll(directory, 0o700); err != nil {
		_ = output.Encode(state{State: "failed", Message: "无法打开 AutoClash 数据目录"})
		return
	}
	lock, err := systemproxy.Lock(directory)
	if err != nil {
		_ = output.Encode(state{State: "failed", Message: "已有 AutoClash 在运行，或无法锁定代理设置"})
		return
	}
	defer windows.CloseHandle(lock)
	if err := systemproxy.Recover(directory); err != nil {
		_ = output.Encode(state{State: "failed", Message: "无法恢复原 Windows 代理设置"})
		return
	}

	history := probe.NewHistory(20)
	historyStore, _ := storage.OpenHistoryStore(filepath.Join(directory, "https-history.json"))
	if historyStore != nil {
		history.Restore(historyStore.Snapshot())
	}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt)
	defer cancel()
	commands := make(chan command)
	go readCommands(ctx, os.Stdin, commands, *direct)
	binary := filepath.Join(filepath.Dir(exe), "mihomo.exe")
	serve(ctx, commands, output, directory, binary, history, historyStore)
}

func readCommands(ctx context.Context, reader io.Reader, commands chan<- command, direct bool) {
	defer close(commands)
	send := func(request command) bool {
		select {
		case commands <- request:
			return true
		case <-ctx.Done():
			return false
		}
	}
	scanner := newRecoveryScanner(reader)
	if direct {
		if send(command{Action: "start"}) {
			scanner.Scan()
		}
		return
	}
	for scanner.Scan() {
		var request command
		if json.Unmarshal(scanner.Bytes(), &request) != nil {
			continue
		}
		if !send(request) {
			return
		}
	}
}

func serve(ctx context.Context, commands <-chan command, output *json.Encoder, directory, binary string,
	history *probe.History, store *storage.HistoryStore, modes ...bool) {
	tun := len(modes) != 0 && modes[0]
	var active *core.Process
	var processDone <-chan struct{}
	var failures <-chan string
	var pending <-chan prepared
	var preparationUpdates <-chan string
	var stopPreparation context.CancelFunc
	var stopping bool
	var generation uint64
	var activeRules []routing.Rule
	var adaptive *adaptiveSession
	var backgroundUpdates <-chan measurement
	var backgroundReady <-chan backgroundResult
	current := state{State: "stopped"}
	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()
	routeCheck := ticker.C
	wake, _ := ctx.Value(wakeKey{}).(<-chan struct{})
	recoveryFailure := "无法恢复原 Windows 代理设置"
	engineStopped := "代理内核退出，已恢复原代理设置"
	if tun {
		recoveryFailure = "Windows TUN 路由尚未释放"
		engineStopped = "代理内核退出，已释放 TUN"
	}
	closeProcess := func(process *core.Process) error {
		if tun {
			return process.CloseTunnel()
		}
		process.Close()
		return nil
	}
	stop := func(standby bool) error {
		if adaptive != nil {
			adaptive.cancelReview()
			adaptive.pool.retain(nil)
		}
		if adaptive != nil && adaptive.cancel != nil {
			adaptive.cancel()
		}
		if adaptive != nil {
			adaptive.probes.reset()
		}
		adaptive, backgroundUpdates, backgroundReady = nil, nil, nil
		if active == nil {
			return nil
		}
		var err error
		if !tun {
			err = systemproxy.Recover(directory)
		}
		if tun && standby {
			err = active.StopTunnel()
		} else {
			err = errors.Join(err, closeProcess(active))
		}
		active, processDone, failures = nil, nil, nil
		return err
	}
	defer func() {
		if stopPreparation != nil {
			stopPreparation()
			result := <-pending
			if result.process != nil {
				_ = closeProcess(result.process)
			}
		}
		_ = stop(false)
	}()
	var stream statusStream
	emit := func(next state) {
		next.Tunnel = tun && active != nil
		current = next
		_ = output.Encode(stream.frame(current))
	}
	greeting := current
	if tun {
		greeting.Service = localServiceInfo()
	}
	_ = output.Encode(greeting)
	recoverAfter := func(reason string) {
		if stop(false) != nil {
			emit(state{State: "failed", Message: recoveryFailure})
			return
		}
		emit(state{State: "failed", Message: "连接已中断，等待恢复", Retry: reason})
	}
	saveReport := func(snapshot *recoverySnapshot, report *measurement) {
		if tun {
			writeRecovery(output, adaptive.request.CacheRequest, snapshot, report)
		} else if snapshot != nil && ctx.Err() == nil {
			*report = saveUserMeasurement(userRecoveryBridge().file, snapshot, *report)
		}
	}
	publishSources := func(now time.Time, game bool) bool {
		adaptive.pruneHealth(now)
		snapshot, applied, safe := adaptive.commit(ctx, active, &current, adaptive.rules, game, nil, now)
		if !safe || !applied && !adaptive.deferred {
			return false
		}
		report := adaptive.measurement(adaptive.plan, now, "done", "")
		saveReport(snapshot, &report)
		if adaptive.ready != nil && current.Background != nil && current.Background.Stage != "done" {
			update := *current.Background
			update.Nodes, update.Sources = report.Nodes, report.Sources
			current.Background = &update
		} else {
			current.Background = &report
		}
		emit(current)
		return true
	}
	startBackground := func(now time.Time, idle bool) {
		adaptive.start(ctx, binary, idle, history, current, now)
		backgroundUpdates, backgroundReady = adaptive.changes, adaptive.ready
	}
	resumeActive := func() {
		next := resumeGeneration(ctx)
		if !tun || active == nil || generation == next {
			return
		}
		if !adaptive.resumeTunnel(ctx, active, current, next) || next != resumeGeneration(ctx) {
			recoverAfter("resume")
			return
		}
		generation = next
		backgroundUpdates, backgroundReady = nil, nil
		now := time.Now()
		if current.Background != nil && current.Background.Stage != "done" {
			report := adaptive.measurement(adaptive.plan, now, "done", "")
			current.Background = &report
		}
		emit(current)
		adaptive.scheduleSources(ctx, now)
		startBackground(now, false)
	}
	stopUnconfirmed := func() {
		message := "节点配置无法确认，请重新连接"
		if stop(false) != nil {
			message = recoveryFailure
		}
		emit(state{State: "failed", Message: message})
	}
	changeTemporary := func(next []temporaryRule, now time.Time, expired bool) bool {
		rules, kept := effectiveRules(activeRules, next, now)
		adaptive.cancelReview()
		applied, safe := adaptive.apply(ctx, active, current.Groups, rules, adaptive.plan)
		if !safe || expired && !applied {
			return false
		}
		current.Message = ""
		if applied {
			current.Temporary = kept
			matcher := routing.NewMatcher(rules)
			current.Failures = slices.DeleteFunc(current.Failures, func(f failure) bool { _, ok := matcher.Match(f.Host); return ok })
		} else {
			current.Message = "临时规则未生效"
		}
		emit(current)
		return true
	}
	for {
		var firstSource <-chan sourceResult
		var dialFailures <-chan routing.Group
		var checked <-chan checkResult
		committable := backgroundReady
		if adaptive != nil {
			dialFailures = active.ProxyFailures
			if adaptive.review != nil {
				checked = adaptive.review.ready
				// Keep draining progress while giving the short review priority
				// over a completed batch that might invalidate its round.
				committable = nil
			}
		}
		if adaptive != nil && adaptive.ready == nil && adaptive.firstScan(time.Now()) {
			firstSource = adaptive.pool.ready
		}
		select {
		case <-ctx.Done():
			return
		case <-wake:
			resumeActive()
		case group, ok := <-dialFailures:
			if !ok {
				active.ProxyFailures = nil
				continue
			}
			adaptive.reviewFailure(ctx, active.Client, group, time.Now())
		case check := <-checked:
			adaptive.cancelReview()
			if check.healthy || ctx.Err() != nil {
				continue
			}
			// Re-sample transfers after the review. A previously idle primary
			// may have resumed carrying data while the backup probes ran.
			_, game := adaptive.activity(ctx, active, time.Now())
			if ctx.Err() != nil || generation != resumeGeneration(ctx) || networkID() != adaptive.network || !adaptive.path.valid() {
				continue
			}
			now := time.Now()
			if !adaptive.acceptReview(check, now) {
				continue
			}
			adaptive.preemptProbes()
			backgroundUpdates, backgroundReady = adaptive.changes, adaptive.ready
			adaptive.round = newRequestID()
			if adaptive.ready == nil {
				current.Background = nil
			} else if adaptive.manualBatch.interrupted {
				current.Background = &measurement{Stage: "preparing", Initialization: true}
			}
			if !publishSources(now, game) {
				stopUnconfirmed()
			}
		case result := <-firstSource:
			if !adaptive.pool.accept(result) {
				continue
			}
			if tun && generation != resumeGeneration(ctx) {
				resumeActive()
				continue
			}
			if networkID() != adaptive.network || !adaptive.path.valid() {
				recoverAfter("network")
				continue
			}
			acceptDownload(adaptive.inventory, result.job.src.ID, result.item)
			adaptive.collectSources()
			now := time.Now()
			adaptive.scheduleSources(ctx, now)
			startBackground(now, false)
			if adaptive.ready == nil && !publishSources(now, false) {
				stopUnconfirmed()
			}
		case <-routeCheck:
			if active != nil && tun && generation != resumeGeneration(ctx) {
				resumeActive()
			} else if active != nil && (tun && !active.TunnelHealthy() || adaptive != nil && networkID() != adaptive.network) {
				recoverAfter("network")
			} else if adaptive != nil {
				now := time.Now()
				idle, game := adaptive.activity(ctx, active, now)
				if adaptive.request.ProgressDelta && !adaptive.request.Light {
					_ = output.Encode(state{State: current.State, Grouped: current.Grouped, Tunnel: current.Tunnel, SourceRevision: current.SourceRevision, Rates: adaptive.meter.frame(now)})
				}
				if adaptive.path != nil && !adaptive.path.valid() {
					recoverAfter("network")
					continue
				}
				if slices.ContainsFunc(current.Temporary, func(r temporaryRule) bool { return !r.Until.After(now) }) {
					if !changeTemporary(current.Temporary, now, true) {
						stopUnconfirmed()
						continue
					}
				}
				if adaptive.review == nil && adaptive.collectSources() {
					if !publishSources(now, game) {
						stopUnconfirmed()
						continue
					}
				}
				if idle || adaptive.firstScan(now) {
					adaptive.scheduleSources(ctx, now)
				}
				if adaptive.deferred && !game || adaptive.expired(current.Groups, now) {
					if _, _, ok := adaptive.commit(ctx, active, &current, adaptive.rules, game, nil, now); !ok {
						stopUnconfirmed()
						continue
					}
					emit(current)
				}
				startBackground(now, idle)
			}
		case update := <-backgroundUpdates:
			if adaptive.job.Err() != nil || adaptive.manualBatch.interrupted {
				continue
			}
			if current.Background != nil && current.Background.Stage == update.Stage && current.Background.Initialization == update.Initialization &&
				current.Background.Total == update.Total && current.Background.Completed > update.Completed {
				continue
			}
			if !stream.allowProgress(update, adaptive.request.Light, time.Now()) {
				continue
			}
			current.Background = &update
			if adaptive.request.ProgressDelta && stream.enabled {
				_ = output.Encode(stream.progress(current))
			} else {
				emit(current)
			}
		case result := <-committable:
			jobErr := adaptive.job.Err()
			interrupted := adaptive.manualBatch.interrupted
			adaptive.manualBatch = manualBatch{}
			adaptive.cancel()
			adaptive.ready, adaptive.changes, adaptive.cancel = nil, nil, nil
			adaptive.forcedRunning = false
			backgroundReady, backgroundUpdates = nil, nil
			now := time.Now()
			adaptive.next = now.Add(15 * time.Second)
			if adaptive.request.Light {
				adaptive.next = now.Add(90 * time.Second)
			} else if !adaptive.heavyAllowed.Load() && !result.forced {
				adaptive.next = now.Add(45 * time.Second)
			}
			if generation != resumeGeneration(ctx) {
				resumeActive()
				continue
			}
			if networkID() != adaptive.network || !adaptive.path.valid() {
				recoverAfter("network")
				continue
			}
			if adaptive.force {
				adaptive.next = time.Time{}
				idle, _ := adaptive.activity(ctx, active, now)
				startBackground(now, idle)
				continue
			}
			if interrupted && jobErr == nil {
				// Never merge the canceled round, even if a result was already
				// buffered. Its fresh download checkpoint is safe to reuse.
				adaptive.resumeInterrupted(result)
				startBackground(now, false)
				continue
			}
			if jobErr != nil || result.failed {
				if result.failed || errors.Is(jobErr, context.DeadlineExceeded) {
					// A failed probe engine must not be restarted by every 2s
					// heartbeat, even while primary reviews are overdue.
					adaptive.probeRetryAfter = now.Add(15 * time.Second)
					if result.rescue.attempts > 0 {
						adaptive.rescue = result.rescue
					}
				}
				progress := measurement{Stage: "canceled", Initialization: result.forced}
				if result.failed {
					progress.Stage, progress.Message = "failed", result.message
				}
				if errors.Is(jobErr, context.DeadlineExceeded) {
					progress.Stage, progress.Message = "failed", "本轮测速超时"
				}
				current.Background = &progress
				emit(current)
				continue
			}
			adaptive.probeRetryAfter = time.Time{}
			if result.forced {
				adaptive.inventory = result.inventory
			} else {
				adaptive.acceptReviews(result.inventory)
			}
			if result.rescue.attempts > 0 {
				adaptive.rescue = result.rescue
			} else if result.latencyOnly {
				adaptive.fastRemaining--
				if result.outcome.Found || adaptive.firstScan(now) {
					adaptive.next = time.Time{}
				}
			}
			adaptive.health = result.health
			adaptive.pruneHealth(now)
			adaptive.round = result.round
			adaptive.cancelReview()
			history.Restore(result.history)
			if store != nil && len(result.outcome.Results) > 0 {
				_ = store.Save(result.history)
			}
			game := false
			if !result.latencyOnly || current.State == "running" {
				_, game = adaptive.activity(ctx, active, now)
			}
			current.Message = ""
			snapshot, _, ok := adaptive.commit(ctx, active, &current, adaptive.rules, game, result.observed, now)
			if !ok {
				stopUnconfirmed()
				continue
			}
			report := adaptive.measurement(adaptive.plan, now, "done", result.message)
			report.Initialization = result.forced
			live := report
			if result.continuing() {
				adaptive.next = time.Time{}
				if result.forced {
					adaptive.resumeSweep = result.since
					live = result.checkpoint(report)
				}
			}
			if result.upkeep {
				adaptive.next = result.resumeAt
			} else if !result.forced && !result.latencyOnly {
				adaptive.pace(now)
			}
			current.Background = &live
			stream.lastProgress = time.Time{}
			emit(current)
			saveReport(snapshot, &report)
			if !adaptive.resumeSweep.IsZero() || result.latencyOnly && adaptive.firstScan(now) {
				startBackground(now, false)
			}
		case <-processDone:
			if err := stop(false); err != nil {
				emit(state{State: "failed", Message: recoveryFailure})
			} else {
				emit(state{State: "failed", Message: engineStopped, Retry: "engine"})
			}
		case host, ok := <-failures:
			if !ok {
				failures = nil
				continue
			}
			if adaptive != nil {
				if _, matched := routing.NewMatcher(adaptive.rules).Match(host); matched {
					continue
				}
			}
			current.Failures = recordFailure(current.Failures, host)
			emit(current)
		case message := <-preparationUpdates:
			if !stopping {
				emit(state{State: "connecting", Message: message})
			}
		case result := <-pending:
			stopPreparation()
			pending, stopPreparation, preparationUpdates = nil, nil, nil
			if result.cleanupFailed {
				stopping = false
				emit(state{State: "failed", Message: recoveryFailure})
				continue
			}
			if stopping || (tun && generation != resumeGeneration(ctx)) {
				canceled := stopping
				stopping = false
				if result.process != nil && closeProcess(result.process) != nil {
					emit(state{State: "failed", Message: recoveryFailure})
				} else if canceled {
					emit(state{State: "stopped"})
				} else {
					recoverAfter("resume")
				}
				continue
			}
			if result.process != nil {
				active, processDone = result.process, result.process.Done
				adaptive = result.adaptive
				if adaptive != nil {
					adaptive.meter.started = time.Now()
				}
				failures = active.DirectFailures
				if !tun && systemproxy.Activate(directory, active.Proxy) != nil {
					message := "无法应用 Windows 系统代理"
					if stop(false) != nil {
						message += "，原代理设置恢复失败"
					}
					emit(state{State: "failed", Message: message})
					continue
				}
			}
			if tun {
				writeRecovery(output, result.cacheRequest, result.recovery)
			}
			if tun && result.process != nil {
				timing := result.process.StartupTiming()
				result.result.TunnelStartup = &timing
			}
			emit(result.result)
			current.TunnelStartup = nil
			if adaptive != nil && adaptive.firstScan(time.Now()) {
				now := time.Now()
				adaptive.scheduleSources(ctx, now)
				startBackground(now, false)
			}
			if adaptive != nil && !adaptive.path.valid() && len(adaptive.request.Sources) > 0 {
				current.Background = &measurement{Stage: "failed", Message: "未找到可用于后台测速的 IPv4 网卡与 DNS"}
				emit(current)
			}
		case request, ok := <-commands:
			if !ok {
				return
			}
			switch request.Action {
			case "snapshot":
				// A fresh UI has no delta baseline or old candidate lists.
				stream.previous = state{}
				stream.details = false
				reply := current
				reply.Resumed = true
				if tun {
					reply.Service = localServiceInfo()
				}
				if adaptive != nil {
					adaptive.request.Light = request.Light
					reply.Rates = adaptive.meter.frame(time.Now())
				}
				_ = output.Encode(stream.frame(reply))
			case "start":
				if pending != nil || active != nil {
					continue
				}
				if !tun && systemproxy.Recover(directory) != nil {
					emit(state{State: "failed", Message: recoveryFailure})
					continue
				}
				generation = resumeGeneration(ctx)
				stream = statusStream{enabled: request.Delta}
				activeRules, _ = parseCommandRules(request, tun && request.QuickStart)
				runCtx, cancel := context.WithCancel(ctx)
				stopPreparation = cancel
				ready := make(chan prepared, 1)
				updates := make(chan string, 1)
				pending = ready
				preparationUpdates = updates
				emit(state{State: "connecting"})
				go func() { ready <- prepare(runCtx, request, binary, directory, history, store, tun, updates) }()
			case "stop":
				if pending != nil {
					stopping = true
					stopPreparation()
					continue
				}
				if err := stop(true); err != nil {
					emit(state{State: "failed", Message: recoveryFailure})
				} else {
					emit(state{State: "stopped"})
				}
			case "sources":
				if adaptive == nil || request.Revision <= current.SourceRevision {
					continue
				}
				if recoverySourceKey(request.Sources) == "" {
					stopUnconfirmed()
					continue
				}
				if generation != resumeGeneration(ctx) {
					recoverAfter("resume")
					continue
				}
				if networkID() != adaptive.network {
					recoverAfter("network")
					continue
				}
				now := time.Now()
				adaptive.changeSources(request, now)
				backgroundUpdates, backgroundReady = nil, nil
				current.SourceRevision = request.Revision
				if !publishSources(now, false) {
					stopUnconfirmed()
				} else if adaptive.firstScan(now) {
					adaptive.scheduleSources(ctx, now)
					startBackground(now, false)
				}
			case "measurements":
				if adaptive != nil {
					stream.details = request.Details
					if stream.details && current.Background != nil {
						stream.previous.Background = nil
						current.Background = stream.detailsFor(current.Background)
						emit(current)
					}
				}
			case "light":
				if adaptive != nil {
					adaptive.request.Light = request.Light
					if request.Light {
						adaptive.probes.reset()
					}
					if !request.Light {
						adaptive.next = time.Time{}
					}
				}
			case "clear_failures":
				current.Failures = nil
				emit(current)
			case "temporary", "forget_temporary":
				if adaptive == nil || networkID() != adaptive.network || generation != resumeGeneration(ctx) {
					continue
				}
				now := time.Now()
				var next []temporaryRule
				if request.Action == "temporary" {
					next = suggestTemporary(current, request.Host, now)
					if next == nil {
						current.Message = "请检查节点和分流建议"
						emit(current)
						continue
					}
				} else {
					next = slices.DeleteFunc(slices.Clone(current.Temporary), func(r temporaryRule) bool { return r.Host == request.Host })
					if len(current.Temporary) == len(next) {
						continue
					}
				}
				if !changeTemporary(next, now, false) {
					stopUnconfirmed()
				}
			case "rules":
				if active == nil {
					continue
				}
				rules, err := parseCommandRules(request, tun && current.Grouped)
				if !tun {
					rules = ordinaryRules(rules)
				}
				applied, safe := false, true
				current.Message = ""
				if err == nil {
					if adaptive != nil {
						adaptive.cancelReview()
						oldPolicy := adaptive.request.Policy
						adaptive.request.Policy = request.Policy
						oldRegion := adaptive.request.GameRegion
						adaptive.request.GameRegion = request.GameRegion
						effective, kept := effectiveRules(rules, current.Temporary, time.Now())
						_, applied, safe = adaptive.commit(ctx, active, &current, effective, false, nil, time.Now())
						if applied {
							current.Temporary = kept
						}
						if !applied {
							adaptive.request.GameRegion = oldRegion
							adaptive.request.Policy = oldPolicy
						}
					} else {
						rules = ordinaryRules(rules)
						applied, safe = applyWithRollback(activeRules, rules, func(next []routing.Rule) bool {
							return applyOrdinary(ctx, active, current.Node, next)
						})
					}
				}
				if !safe {
					stopUnconfirmed()
					continue
				}
				if applied {
					activeRules = rules
					matcher := routing.NewMatcher(rules)
					current.Failures = slices.DeleteFunc(current.Failures, func(item failure) bool { _, matched := matcher.Match(item.Host); return matched })
				} else {
					current.Message = "规则未生效，已保留上一次配置"
				}
				response := current
				response.RuleAck = &ruleAck{Revision: request.Revision, Applied: applied}
				_ = output.Encode(stream.frame(response))
			case "initialize":
				if adaptive == nil {
					continue
				}
				if len(adaptive.request.Sources) == 0 || !adaptive.path.valid() {
					current.Background = &measurement{Stage: "failed", Message: "需要已启用的订阅与可用物理网卡", Initialization: true}
					emit(current)
					continue
				}
				adaptive.requestSweep()
				initial := adaptive.measurement(adaptive.plan, time.Now(), "subscriptions", "")
				initial.Initialization, initial.Completed, initial.Total = true, 0, len(adaptive.request.Sources)
				current.Background = &initial
				emit(current)
				idle, _ := adaptive.activity(ctx, active, time.Now())
				startBackground(time.Now(), idle)
			case "cancel":
				if adaptive != nil {
					queued := adaptive.force
					adaptive.force = false
					adaptive.resumeSweep = time.Time{}
					if adaptive.cancel != nil && adaptive.forcedRunning {
						adaptive.cancel()
					}
					if queued {
						current.Background = &measurement{Stage: "canceled", Initialization: true}
						emit(current)
					}
				}
			case "select", "auto":
				if adaptive != nil {
					adaptive.cancelReview()
					if !adaptive.selectGroup(ctx, active, &current, request) {
						stopUnconfirmed()
					} else {
						emit(current)
					}
					continue
				}
				if request.Action == "auto" {
					continue
				}
				for _, candidate := range current.Nodes {
					if active == nil || candidate.ID != request.NodeID {
						continue
					}
					selectCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
					err := active.Client.SelectProxy(selectCtx, groupName, candidate.ID)
					cancel()
					if err == nil {
						current.Node, current.Manual = &candidate, true
						current.State = "running"
						current.Message = ""
					} else {
						current.Message = "切换失败，请重试"
					}
					emit(current)
					break
				}
			}
		}
	}
}

func recordFailure(previous []failure, host string) []failure {
	item := failure{Host: host, Count: 1}
	items := make([]failure, 1, 12)
	for _, existing := range previous {
		if existing.Host == host {
			item.Count += existing.Count
		} else if len(items) < cap(items) {
			items = append(items, existing)
		}
	}
	items[0] = item
	return items
}

func prepare(ctx context.Context, request command, binary, directory string,
	history *probe.History, store *storage.HistoryStore, tun bool, updates chan<- string) prepared {
	fail := func(message string) prepared {
		return prepared{result: state{State: "failed", Message: message}}
	}
	if _, err := os.Stat(binary); err != nil {
		return fail("找不到同目录的 mihomo.exe")
	}
	rules, err := parseCommandRules(request, tun && request.QuickStart)
	if err != nil {
		return fail("存在无效的代理域名，请在设置中修正")
	}
	if tun && request.QuickStart {
		finish := core.PrepareTunnel(ctx, binary)
		defer finish()
	}
	var stableNetwork string
	if request.Recovering && tun {
		stableNetwork = waitForStableUplink(ctx, primaryUplink, 100*time.Millisecond, 750*time.Millisecond, 6*time.Second)
		if stableNetwork == "" {
			return prepared{result: state{State: "failed", Retry: "network", Message: "等待网络稳定"}}
		}
	}
	if request.QuickStart && (tun || networkID() == "" || capturePhysical() != nil) {
		return prepareQuickSession(ctx, request, rules, binary, directory, tun, stableNetwork)
	}
	if physicalFrom(ctx) == nil {
		if path := capturePhysical(); path != nil {
			ctx = context.WithValue(ctx, physicalKey{}, path)
		}
	}
	network := networkID()
	if stableNetwork != "" && stableNetwork != network {
		return prepared{result: state{State: "failed", Retry: "network", Message: "网络已变化"}}
	}
	fetchedAt := time.Now()
	var nodes []session.SourceNodes
	var outbounds []core.Outbound
	var originals map[string]map[string]any
	var recovered bool
	cacheRequest := tun && validRecoveryRequest(request.CacheRequest)
	if cacheRequest {
		recoveryCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		nodes, outbounds, originals = recoverNodes(recoveryCtx, request.Recovery, request.Sources, network, fetchedAt)
		cancel()
		recovered = len(outbounds) > 0
	}
	failed := 0
	if !recovered {
		nodes, outbounds, originals, failed = loadSources(ctx, request.Sources, cacheRequest)
	}
	// The fallback system proxy also obeys the exclusion list when no
	// independent physical path is available for the adaptive scheduler.
	if len(request.Policy.Blocked) > 0 {
		for i := range nodes {
			nodes[i].Nodes = slices.DeleteFunc(nodes[i].Nodes, func(n subscription.Node) bool { return request.Policy.Blocked[n.Fingerprint] })
		}
		outbounds = slices.DeleteFunc(outbounds, func(o core.Outbound) bool { return request.Policy.Blocked[o.Name] })
	}
	if ctx.Err() != nil {
		return fail("订阅刷新或测速超时")
	}
	if len(outbounds) > 0 {
		select {
		case updates <- fmt.Sprintf("去重后共 %d 个节点，正在逐个测速", len(outbounds)):
		default:
		}
	}
	config := core.Config{SelectorName: groupName, Rules: ordinaryRules(rules), Outbounds: outbounds}
	if tun {
		config.TunnelDevice = core.WindowsTunnelDevice
	}
	engine, err := core.Launch(ctx, binary, directory, config)
	if err != nil {
		return fail("Mihomo 启动失败，请检查引擎版本和订阅格式")
	}
	completed := false
	defer func() {
		if !completed {
			if tun {
				_ = engine.CloseTunnel()
			} else {
				engine.Close()
			}
		}
	}()
	var round [12]byte
	_, err = rand.Read(round[:])
	if err != nil {
		return fail("无法建立测速轮次")
	}
	probed := &atomic.Int64{}
	probeCtx, stopProgress := context.WithCancel(ctx)
	if len(outbounds) > 0 {
		go reportProbeProgress(probeCtx, updates, probed, len(outbounds))
	}
	outcome, err := session.Run(ctx, nodes, session.Params{
		NetworkID: network, RoundID: hex.EncodeToString(round[:]), Concurrency: windowsProbeConcurrency,
	}, history, engineProbe{client: engine.Client, completed: probed})
	stopProgress()
	if err != nil || networkID() != network || ctx.Err() != nil {
		return fail("测速被中断，请重新启用")
	}
	result := state{State: "direct", Proxy: engine.Proxy}
	if recovered {
		result.Message = fmt.Sprintf("已恢复缓存，重新测速 %d 个节点", len(outcome.Results))
	} else if len(request.Sources) > 0 {
		result.Message = fmt.Sprintf("订阅 %d/%d 已导入，去重后测速 %d 个节点", len(request.Sources)-failed, len(request.Sources), len(outcome.Results))
	}
	if failed > 0 {
		result.Message += fmt.Sprintf("，%d 个来源无可导入节点", failed)
	}
	for _, candidate := range outcome.Candidates {
		if candidate.ProbeSucceeded && !request.Policy.Blocked[candidate.ID] {
			result.Nodes = append(result.Nodes, candidate)
		}
	}
	if tun {
		if err := engine.StartTunnel(ctx); err != nil {
			return fail(err.Error())
		}
		if ctx.Err() != nil || networkID() != network {
			return fail("网络已变化，请重新启用")
		}
	}
	if len(result.Nodes) > 0 {
		best := result.Nodes[0]
		for _, n := range result.Nodes {
			rank := request.Policy.rank(routing.GroupProxy, "", n)
			previous := request.Policy.rank(routing.GroupProxy, "", best)
			if rank > previous || rank == previous && n.ID == outcome.Selected.ID {
				best = n
			}
		}
		if err := selectPreparedProxy(ctx, engine.Client, best.ID); err != nil {
			return fail("无法应用测速选中的节点")
		}
		result.State, result.Node = "running", &best
	}
	if store != nil && len(outcome.Results) > 0 {
		_ = store.Save(history.Snapshot())
	}
	completed = true
	next := prepared{process: engine, result: result}
	if cacheRequest {
		next.cacheRequest = request.CacheRequest
		if recovered {
			fetchedAt = request.Recovery.FetchedAt
		}
		if key := recoverySourceKey(request.Sources); key != "" {
			next.recovery = makeRecoverySnapshot(network, key, fetchedAt, outcome, originals)
		}
	}
	return next
}

func reportProbeProgress(ctx context.Context, updates chan<- string, completed *atomic.Int64, total int) {
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			select {
			case updates <- fmt.Sprintf("正在测速 %d / %d 个去重节点", completed.Load(), total):
			default:
			}
		}
	}
}

func selectPreparedProxy(ctx context.Context, client *core.ControlClient, id string) error {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	return client.SelectProxy(ctx, groupName, id)
}

func parseRules(inputs []domainRule) ([]routing.Rule, error) {
	rules := make([]routing.Rule, 0, len(inputs))
	listSeen := false
	for _, input := range inputs {
		kind, err := routing.ParseKind(input.Kind)
		if err != nil {
			return nil, err
		}
		if kind == routing.KindGFWList {
			if listSeen || input.Process != "" || (input.Group != "" && input.Group != routing.GroupProxy) {
				return nil, routing.ErrUnknownKind
			}
			listSeen = true
		}
		var rule routing.Rule
		if input.Process != "" {
			rule, err = routing.ParseProcessRule(input.Process, input.Domain, kind, input.Network, input.Port)
		} else if input.Network != "" || input.Port != 0 {
			return nil, errors.New("transport constraints require a process")
		} else {
			rule, err = routing.Parse(input.Domain, kind)
		}
		if err != nil {
			return nil, err
		}
		switch input.Group {
		case "", routing.GroupProxy, routing.GroupGame, routing.GroupDownload:
			rule.Group = input.Group
		default:
			return nil, errors.New("unknown routing group")
		}
		rules = append(rules, rule)
	}
	return rules, nil
}

func parseCommandRules(request command, grouped bool) ([]routing.Rule, error) {
	if !request.Policy.valid() || len(request.GameRegion) > 160 {
		return nil, errors.New("invalid node preferences")
	}
	if grouped && request.GroupRules != nil {
		return parseRules(request.GroupRules)
	}
	return parseRules(request.Rules)
}

func ordinaryRules(rules []routing.Rule) []routing.Rule {
	result := rules[:0]
	for _, rule := range rules {
		if rule.Process == "" && (rule.Group == "" || rule.Group == routing.GroupProxy) {
			result = append(result, rule)
		}
	}
	return result
}

func loadSources(ctx context.Context, sources []source, cache bool) (
	[]session.SourceNodes, []core.Outbound, map[string]map[string]any, int) {
	imported := make([][]subscription.RuntimeNode, len(sources))
	var options subscription.FetchOptions
	if path := physicalFrom(ctx); path != nil {
		options = path.fetchOptions()
	}
	var workers sync.WaitGroup
	semaphore := make(chan struct{}, subscription.RefreshConcurrency)
	for index, source := range sources {
		workers.Go(func() {
			select {
			case semaphore <- struct{}{}:
			case <-ctx.Done():
				return
			}
			defer func() { <-semaphore }()
			imported[index] = fetchInventory(ctx, source, sourceInventory{}, options).nodes
		})
	}
	workers.Wait()
	var nodes []session.SourceNodes
	var outbounds []core.Outbound
	var originals map[string]map[string]any
	if cache {
		originals = make(map[string]map[string]any)
	}
	failed := 0
	seen := make(map[string]bool)
	// The non-grouped proxy probes synchronously at startup. Share its
	// budget across feeds so one large feed cannot starve the others.
	budget := initializationBatch
	for index, candidates := range imported {
		if len(candidates) == 0 {
			failed++
			continue
		}
		group := session.SourceNodes{SourceID: sources[index].ID}
		quota := (budget + len(imported) - index - 1) / (len(imported) - index)
		if len(candidates) > quota {
			remaining := 0
			for _, feed := range imported[index+1:] {
				remaining += len(feed)
			}
			quota = max(quota, budget-remaining)
		}
		for _, candidate := range candidates {
			if quota <= 0 || ctx.Err() != nil {
				break
			}
			id := candidate.Node.Fingerprint
			if !seen[id] {
				budget--
				quota--
				original := candidate.Fields
				if cache {
					candidate.Fields = maps.Clone(original)
				}
				if !pinServer(ctx, candidate) {
					continue
				}
				if cache {
					originals[id] = original
				}
				seen[id] = true
				outbounds = append(outbounds, core.Outbound{Name: id, Fields: candidate.Fields})
			}
			group.Nodes = append(group.Nodes, candidate.Node)
		}
		nodes = append(nodes, group)
	}
	return nodes, outbounds, originals, failed
}

func pinServer(ctx context.Context, candidate subscription.RuntimeNode) bool {
	addresses, err := physicalFrom(ctx).pinAddresses(ctx, candidate.Node.Server)
	if err != nil || ctx.Err() != nil {
		return false
	}
	host := candidate.Node.Server
	field := "servername"
	if candidate.Node.Type == "trojan" || candidate.Node.Type == "hysteria2" {
		field = "sni"
	}
	if value, _ := candidate.Fields[field].(string); value == "" {
		candidate.Fields[field] = host
	}
	// URI subscriptions often omit UDP. Preserve an explicit value and let
	// the game selector require verified forwarding before using this node.
	if candidate.Fields["udp"] == nil {
		switch candidate.Node.Type {
		case "ss", "trojan", "vless", "vmess":
			candidate.Fields["udp"] = true
		}
	}
	candidate.Fields["server"] = addresses[0].Unmap().String()
	for _, address := range addresses {
		if address.Unmap().Is4() {
			candidate.Fields["server"] = address.Unmap().String()
			break
		}
	}
	return true
}

type engineProbe struct {
	client    *core.ControlClient
	completed *atomic.Int64
	health    map[string]healthSample
	fast      bool
}

func (p engineProbe) Probe(ctx context.Context, node subscription.Node) probe.Outcome {
	defer p.completed.Add(1)
	previousMS := 0
	if check := p.health[node.Fingerprint].check; check != nil {
		previousMS = check.Latency
	}
	delay, ok, err := verifyHTTPS(ctx, p.client, node.Fingerprint, previousMS, p.fast)
	if errors.Is(err, context.DeadlineExceeded) {
		return probe.Outcome{Err: "timeout"}
	}
	if !ok {
		return probe.Outcome{Err: "https probe failed"}
	}
	return probe.Outcome{Succeeded: true, LatencyMillis: delay}
}
