//go:build darwin && !ios

// The desktop engine runs as its caller, with no service or VPN entitlements.
// A private stdio stream ties its lifetime to the Flutter app.
package main

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"autoclash/apps/desktop/mobile"
	"golang.org/x/sys/unix"
)

const (
	stopped    = `{"state":"stopped"}`
	connecting = `{"state":"connecting"}`
	failed     = `{"state":"failed","message":"网络配置失败，请检查系统代理和路由"}`
)

type agent struct {
	helper
	launch       func(string) *exec.Cmd
	binary, hash string
	home         string
	active       bool
	tun          bool
	port         int
	request      string
	last         string
}

func (a *agent) stop() bool {
	wasActive := a.active
	a.active = false
	a.request = ""
	a.port = 0
	a.last = stopped
	ok := true
	if a.conn != nil {
		_, _, err := a.call('S', 0)
		// An idle helper can expire normally while the app is disconnected.
		ok = err == nil || !wasActive
	}
	mobile.Stop()
	return ok
}

func ready(raw string, tun bool) bool {
	var s struct {
		State string
		Tun   bool `json:"tunnel"`
		Proxy bool `json:"system_proxy"`
	}
	return json.Unmarshal([]byte(raw), &s) == nil && (s.State == "running" || s.State == "direct") &&
		s.Tun == tun && s.Proxy != tun
}

func (a *agent) open(ctx context.Context, input string, tun bool) (err error) {
	defer func() {
		if err != nil {
			a.stop()
		}
	}()
	if err = a.connect(ctx, a.launch, a.binary, a.hash); err != nil {
		return err
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if tun {
		fd, index, e := a.call('T', 0)
		if e != nil {
			return e
		}
		state := mobile.Start(int64(fd), a.home, input, index)
		unix.Close(fd)
		if !ready(state, true) || ctx.Err() != nil {
			return errNetwork
		}
		if _, _, err = a.call('A', 0); err != nil {
			return err
		}
	} else {
		l, e := net.Listen("tcp4", "127.0.0.1:0")
		if e != nil {
			return e
		}
		a.port = l.Addr().(*net.TCPAddr).Port
		l.Close()
		if !ready(mobile.StartProxy(a.port, a.home, input), false) {
			return errNetwork
		}
		if _, _, err = a.call('P', a.port); err != nil {
			return err
		}
	}
	if _, _, err = a.call('H', 0); err != nil {
		return err
	}
	a.active, a.tun, a.request = true, tun, input
	return ctx.Err()
}

func (a *agent) run(ctx context.Context, input <-chan string, emit func(string) bool) {
	var pending chan error
	var cancel context.CancelFunc
	begin := func(raw string, tun bool) {
		job, stop := context.WithCancel(ctx)
		result := make(chan error, 1)
		pending, cancel = result, stop
		go func() { result <- a.open(job, raw, tun) }()
	}
	end := func() bool {
		if pending != nil {
			cancel()
			<-pending
			pending = nil
		}
		return a.stop()
	}
	defer a.close()
	defer end()
	a.last = stopped
	tick := time.NewTicker(3 * time.Second)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case err := <-pending:
			cancel()
			pending = nil
			switch err {
			case nil:
				a.last = mobile.Status()
			case errConflict:
				a.last = `{"state":"failed","message":"请先关闭已有代理或 VPN"}`
			case errAuth:
				a.last = `{"state":"failed","message":"未获得系统管理授权"}`
			default:
				a.last = failed
			}
		case <-tick.C:
			if pending != nil || !a.active {
				continue
			}
			_, _, err := a.call('H', 0)
			if err == errChanged {
				raw, tun := a.request, a.tun
				end()
				begin(raw, tun)
			} else if err != nil || !ready(mobile.Status(), a.tun) {
				end()
				a.last = failed
			}
		case raw, ok := <-input:
			if !ok {
				return
			}
			var request struct {
				Action string
				Mode   string
			}
			if json.Unmarshal([]byte(raw), &request) != nil {
				return
			}
			var response string
			switch request.Action {
			case "start":
				if request.Mode != "tun" && request.Mode != "proxy" {
					response = `{"state":"failed","message":"未知连接模式"}`
				} else if !end() {
					response = failed
				} else {
					begin(raw, request.Mode == "tun")
					response = connecting
				}
			case "stop":
				if !end() {
					a.last = failed
				}
				response = a.last
			default:
				if pending != nil {
					response = connecting
				} else if a.active {
					response = mobile.Command(raw)
					if !ready(response, a.tun) {
						end()
						a.last, response = failed, failed
					} else if request.Action == "rules" {
						var start, change map[string]json.RawMessage
						_ = json.Unmarshal([]byte(a.request), &start)
						_ = json.Unmarshal([]byte(raw), &change)
						start["rules"] = change["rules"]
						if b, err := json.Marshal(start); err == nil {
							a.request = string(b)
						}
					}
				} else {
					response = a.last
				}
			}
			if !emit(response) {
				return
			}
		}
	}
}

func main() {
	path, err := os.Executable()
	if err != nil || os.Geteuid() == 0 {
		return
	}
	home, err := os.MkdirTemp("", "autoclash-mac-")
	if err != nil {
		return
	}
	defer os.RemoveAll(home)
	a := agent{launch: authorize, binary: filepath.Join(filepath.Dir(path), "AutoClashNetwork"), hash: helperSHA, home: home}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	requests := make(chan string)
	go func() {
		defer stop()
		lines := bufio.NewScanner(os.Stdin)
		lines.Buffer(make([]byte, 4096), 1<<20)
		for lines.Scan() {
			select {
			case requests <- lines.Text():
			case <-ctx.Done():
				return
			}
		}
	}()
	a.run(ctx, requests, func(raw string) bool {
		_, err := fmt.Fprintln(os.Stdout, raw)
		return err == nil
	})
}
