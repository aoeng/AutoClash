package main

import (
	"bufio"
	"context"
	"encoding/json"
	"flag"
	"io"
	"net"
	"os"
	"os/signal"
	"slices"
	"strconv"
	"syscall"
	"time"

	"golang.org/x/sys/unix"

	"autoclash/apps/desktop/internal/core"
	"autoclash/apps/desktop/internal/portable"
	"autoclash/apps/desktop/internal/probe"
	"autoclash/apps/desktop/internal/routing"
	"autoclash/apps/desktop/internal/selection"
	"autoclash/apps/desktop/internal/session"
	"autoclash/apps/desktop/internal/subscription"
)

const socketPath = "/run/autoclash.sock"
const groupName = "AutoClash"

type command = portable.Command
type state = portable.State

func main() {
	serviceUID := flag.Int("service-uid", -1, "serve one authorized desktop UID via systemd socket activation")
	flag.Bool("tun", true, "connect to the system tunnel service")
	flag.Parse()
	if *serviceUID < 0 {
		bridge()
		return
	}
	if *serviceUID == 0 || os.Getenv("LISTEN_PID") != strconv.Itoa(os.Getpid()) || os.Getenv("LISTEN_FDS") != "1" {
		os.Exit(1)
	}
	inherited := os.NewFile(3, "autoclash.socket")
	listener, err := net.FileListener(inherited)
	_ = inherited.Close()
	if err != nil {
		os.Exit(1)
	}
	defer listener.Close()
	ctx, cancel := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer cancel()
	context.AfterFunc(ctx, func() { _ = listener.Close() })
	// Only one desktop client may control the shared host routing table.
	available := make(chan struct{}, 1)
	for {
		conn, err := listener.Accept()
		if err != nil {
			break
		}
		client, ok := conn.(*net.UnixConn)
		if !ok || !authorized(client, *serviceUID) {
			_ = conn.Close()
			continue
		}
		select {
		case available <- struct{}{}:
			go func() {
				defer func() { <-available }()
				defer client.Close()
				serve(ctx, client)
			}()
		default:
			_ = client.SetWriteDeadline(time.Now().Add(time.Second))
			_ = json.NewEncoder(client).Encode(state{State: "failed", Message: "已有客户端正在使用 Linux 服务"})
			_ = client.Close()
		}
	}
	cancel()
	available <- struct{}{}
}

func authorized(conn *net.UnixConn, uid int) bool {
	descriptor, err := conn.SyscallConn()
	if err != nil {
		return false
	}
	valid := false
	err = descriptor.Control(func(fd uintptr) {
		peer, err := unix.GetsockoptUcred(int(fd), unix.SOL_SOCKET, unix.SO_PEERCRED)
		valid = err == nil && int(peer.Uid) == uid
	})
	return err == nil && valid
}

func bridge() {
	conn, err := net.DialTimeout("unix", socketPath, 3*time.Second)
	if err != nil {
		_ = json.NewEncoder(os.Stdout).Encode(state{State: "failed", Message: "无法连接 Linux TUN 服务，请检查安装和用户授权"})
		return
	}
	defer conn.Close()
	go func() {
		_, _ = io.Copy(conn, os.Stdin)
		_ = conn.(*net.UnixConn).CloseWrite()
	}()
	_, _ = io.Copy(os.Stdout, conn)
}

func readCommands(ctx context.Context, cancel context.CancelFunc, conn net.Conn, commands chan<- command) {
	defer cancel()
	lines := bufio.NewScanner(conn)
	lines.Buffer(make([]byte, 16<<10), 1<<20)
	for lines.Scan() {
		var input command
		if json.Unmarshal(lines.Bytes(), &input) != nil {
			return
		}
		select {
		case commands <- input:
		case <-ctx.Done():
			return
		}
	}
}

type connection struct {
	engine  *core.LinuxProcess
	network string
	best    selection.Candidate
	current state
	groups  []session.SourceNodes
	sources []portable.Source
	feeds   portable.Feeds
	view    portable.View
	monitor *portable.Monitor
	initial <-chan portable.RefreshResult
}

func (c *connection) choice() string {
	if c.current.Node == nil {
		return "DIRECT"
	}
	return c.current.Node.ID
}

func (c *connection) choose(ctx context.Context, request command) bool {
	if request.Group != "" && request.Group != routing.GroupProxy {
		return true
	}
	choice := c.best.ID
	if request.Action == "select" {
		choice = request.NodeID
	}
	index := slices.IndexFunc(c.current.Nodes, func(candidate selection.Candidate) bool { return candidate.ID == choice })
	if index < 0 {
		c.current.Message = "该节点已不可用"
		return true
	}
	change, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	if c.engine.Select(change, choice) != nil {
		return false
	}
	c.current.Node = &c.current.Nodes[index]
	c.current.Manual = request.Action == "select"
	c.current.Message = ""
	return true
}

func serve(parent context.Context, conn net.Conn) {
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	commands := make(chan command)
	go readCommands(ctx, cancel, conn, commands)
	output := json.NewEncoder(conn)
	emit := func(update state) {
		_ = conn.SetWriteDeadline(time.Now().Add(3 * time.Second))
		if output.Encode(update.Display()) != nil {
			cancel()
		}
	}
	tick := time.NewTicker(4 * time.Second)
	defer tick.Stop()
	history := probe.NewHistory(20)
	var active *connection
	var pending chan *connection
	var scan *linuxScan
	var events <-chan scanEvent
	var review *portable.Review
	var reviewed <-chan *portable.Update
	var cancelReview context.CancelFunc
	dropReview := func() {
		if cancelReview != nil {
			cancelReview()
		}
		cancelReview, review, reviewed = nil, nil, nil
	}
	var refresh <-chan portable.RefreshResult
	var cancelRefresh context.CancelFunc
	var previews <-chan portable.View
	newPreview := func() func(portable.View) {
		channel := make(chan portable.View, 1)
		previews = channel
		return func(v portable.View) {
			select {
			case channel <- v:
			default:
				select {
				case <-channel:
				default:
				}
				select {
				case channel <- v:
				default:
				}
			}
		}
	}
	stopProbe := func() {
		previews = nil
		if scan != nil {
			scan.stop()
			scan, events = nil, nil
			active.current.Measuring = false
		}
	}
	stopScan := func() {
		dropReview()
		previews = nil
		if cancelRefresh != nil {
			cancelRefresh()
			refresh, cancelRefresh = nil, nil
			active.initial = nil
			active.current.Measuring = false
		}
		stopProbe()
	}
	rescan := func(manual bool) {
		if scan != nil || active == nil {
			return
		}
		if len(active.view.Nodes) == 0 {
			active.current.Progress = nil
			active.current.Measuring = false
			return
		}
		active.beginScan(time.Now())
		tester := portable.Watch(&engineProbe{client: active.engine.Client}, active.view, newPreview())
		plan := portable.ScanPlan{Manual: manual, Previous: active.current.Sources, Failed: active.view.Failed}
		if active.initial != nil {
			// A preview is not a complete sample of its source.
			plan.Failed = make(map[string]bool)
			for _, group := range active.groups {
				plan.Failed[group.SourceID] = true
			}
		}
		if active.current.Node != nil {
			plan.Priority = active.current.Node.ID
		}
		if manual {
			plan.Guard = &portable.SweepGuard{Probe: &engineProbe{client: active.engine.Client}}
		}
		scan = startScan(ctx, active.network, active.groups, history, tester, plan)
		events = scan.updates
	}
	var stopJob context.CancelFunc
	var exited <-chan struct{}
	closeSession := func() {
		stopScan()
		if pending != nil {
			stopJob()
			active = <-pending
			pending = nil
		}
		if active != nil && active.engine != nil {
			active.engine.Close()
		}
		active, exited = nil, nil
	}
	defer closeSession()
	fail := func(message string) { closeSession(); emit(state{State: "failed", Message: message}) }
	for {
		select {
		case <-ctx.Done():
			return
		case <-exited:
			fail("Linux 网络引擎已退出")
		case <-tick.C:
			if active == nil {
				continue
			}
			check, done := context.WithTimeout(ctx, 2*time.Second)
			healthy := active.network == networkID() && active.engine.Healthy(check)
			done()
			if !healthy {
				fail("网络或 TUN 路由已变化，请重新开启")
				continue
			}
			if reviewed == nil && scan == nil && refresh == nil {
				review = active.monitor.Prepare(active.current, time.Now())
				if review != nil {
					job, stop := context.WithCancel(ctx)
					cancelReview = stop
					ready := make(chan *portable.Update, 1)
					reviewed = ready
					tester := &engineProbe{client: active.engine.Client}
					go func(r *portable.Review, h *probe.History) {
						ready <- r.Run(job, h, tester)
					}(review, history)
				}
			}
		case update := <-reviewed:
			job := review
			dropReview()
			if update == nil || ctx.Err() != nil || !job.Current(active.monitor, active.current, networkID()) {
				continue
			}
			choice := "DIRECT"
			if update.State.Node != nil {
				choice = update.State.Node.ID
			}
			if choice != active.choice() {
				change, stop := context.WithTimeout(ctx, 3*time.Second)
				err := active.engine.Select(change, choice)
				stop()
				if err != nil || active.network != networkID() {
					fail("无法确认节点切换，已停用隧道")
					continue
				}
			}
			active.current, active.best, active.monitor, history = update.State, update.Best, update.Monitor, update.History
			emit(active.current)
		case view := <-previews:
			preview := state{State: "connecting"}
			if active != nil {
				preview = active.current
			}
			preview.Measuring = true
			preview.Show(view)
			emit(preview)
		case batch := <-refresh:
			manual := active.initial == nil
			active.initial = nil
			if scan != nil {
				active.current = active.monitor.Checkpoint(active.current)
			}
			stopProbe()
			cancelRefresh()
			refresh, cancelRefresh, previews = nil, nil, nil
			active.current.Measuring = false
			if active.network != networkID() {
				fail("网络已变化，请重新开启")
				continue
			}
			if batch.Feeds == nil {
				active.current.Message = "刷新未完成，保留现有节点"
				emit(active.current)
				continue
			}
			choice := active.choice()
			if !slices.ContainsFunc(batch.Outbounds, func(o core.Outbound) bool { return o.Name == choice }) {
				choice = "DIRECT"
			}
			change, done := context.WithTimeout(ctx, 12*time.Second)
			ok, safe := active.engine.ReplaceOutbounds(change, batch.Outbounds, choice, active.choice())
			done()
			if !safe {
				fail("无法恢复节点配置，已停用隧道")
				continue
			}
			if !ok {
				active.current.Message = "刷新失败，保留现有节点"
				emit(active.current)
				continue
			}
			if choice == "DIRECT" {
				active.current = state{State: "direct", Tunnel: true, Sources: active.current.Sources}
				active.best = selection.Candidate{}
			} else {
				// Only the still-selected, previously verified outlet can be
				// selected until the new round has checked the other candidates.
				active.current.Nodes = []selection.Candidate{*active.current.Node}
				active.best = *active.current.Node
			}
			active.current.Message = ""
			if batch.Incomplete {
				active.current.Message = "部分来源或节点未能载入"
			}
			active.feeds, active.groups, active.view = batch.Feeds, batch.Groups, batch.View
			if len(active.view.Nodes) == 0 {
				active.monitor = nil
			}
			rescan(manual)
			emit(active.current)
		case event := <-events:
			if !active.applyScan(ctx, event) {
				fail("网络已变化或节点切换失败，已停用隧道")
				continue
			}
			if event.accepted != nil {
				event.accepted <- active.choice()
			}
			if event.first == nil {
				stopProbe()
				if active.initial != nil {
					active.current.Measuring = true
				}
				if event.err == nil {
					history = event.samples
					active.monitor = portable.NewMonitor(active.network, active.groups, active.current, time.Now())
				}
			}
			emit(active.current)
		case ready := <-pending:
			if ready != nil && ready.initial != nil {
				refresh, cancelRefresh = ready.initial, stopJob
			} else {
				stopJob()
			}
			pending = nil
			if ready == nil {
				fail("无法启动 Linux 隧道，请检查内核、网卡和 TUN 权限")
				continue
			}
			active = ready
			previews = nil
			rescan(false)
			exited = active.engine.Done
			emit(active.current)
		case request := <-commands:
			switch request.Action {
			case "stop":
				closeSession()
				emit(state{State: "stopped"})
			case "start":
				closeSession()
				history = probe.NewHistory(20)
				rules, ok := portable.ParseRules(request.Rules)
				if !ok || len(request.Sources) > 128 {
					fail("请检查代理规则和订阅数量")
					continue
				}
				job, stop := context.WithTimeout(ctx, 10*time.Minute)
				stopJob = stop
				pending = make(chan *connection, 1)
				emit(state{State: "connecting", Message: "正在刷新订阅"})
				show := newPreview()
				go func(results chan<- *connection) {
					results <- prepare(job, request.Sources, rules, request.NoCDN, show)
				}(pending)
			case "initialize", "cancel":
				if active == nil {
					continue
				}
				if request.Action == "cancel" {
					if scan != nil {
						active.current = active.monitor.Checkpoint(active.current)
					}
					stopScan()
					active.current.Progress = nil
					active.current.Message = "已取消测速"
				} else if scan == nil && refresh == nil {
					dropReview()
					job, stop := context.WithTimeout(ctx, 10*time.Minute)
					cancelRefresh = stop
					results := make(chan portable.RefreshResult, 1)
					refresh = results
					active.current.Measuring = true
					show, sources, feeds := newPreview(), active.sources, active.feeds
					go func() {
						results <- portable.Refresh(job, sources, subscription.FetchOptions{NoCDN: request.NoCDN}, feeds, show)
					}()
				}
				emit(active.current)
			case "select", "auto":
				if active == nil {
					continue
				}
				dropReview()
				if !active.choose(ctx, request) {
					fail("无法确认节点切换，已停用隧道")
					continue
				}
				emit(active.current)
			case "rules":
				if active == nil {
					continue
				}
				rules, ok := portable.ParseRules(request.Rules)
				if !ok {
					active.current.Message = "规则无效，仍在使用上一次配置"
					emit(active.current)
					continue
				}
				update, done := context.WithTimeout(ctx, 8*time.Second)
				err := active.engine.Activate(update, rules, active.choice())
				done()
				if err != nil {
					fail("无法确认规则更新，已停用隧道")
					continue
				}
				active.current.Message = ""
				emit(active.current)
			}
		}
	}
}
