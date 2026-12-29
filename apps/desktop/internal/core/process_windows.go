package core

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	encodingBinary "encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unsafe"

	"github.com/Microsoft/go-winio"
	"golang.org/x/sys/windows"

	"autoclash/apps/desktop/internal/routing"
)

const WindowsEngineVersion = "v1.19.34-autoclash.2"

// Process owns one Mihomo child and its private control endpoint.
type Process struct {
	Client         *ControlClient
	Proxy          string
	ProbeKey       string
	Done           chan struct{}
	DirectFailures <-chan string
	ProxyFailures  <-chan routing.Group
	tunErrors      <-chan string
	requiresIPv6   bool
	startup        TunnelStartup
	job            windows.Handle
	adapter        *adapterLease
	config         Config
}

func Launch(ctx context.Context, binary, directory string, config Config) (*Process, error) {
	var secret [32]byte
	if _, err := rand.Read(secret[:]); err != nil {
		return nil, err
	}
	var localProxy string
	var listeners []net.Listener
	defer func() {
		for _, listener := range listeners {
			_ = listener.Close()
		}
	}()
	if config.TunnelDevice == "" || config.ProbeOnly {
		for range 2 {
			listener, err := net.Listen("tcp4", "127.0.0.1:0")
			if err != nil {
				return nil, err
			}
			listeners = append(listeners, listener)
		}
		config.Secret = hex.EncodeToString(secret[:])
		config.Controller = listeners[0].Addr().String()
		config.SystemProxyPort = listeners[1].Addr().(*net.TCPAddr).Port
		localProxy = net.JoinHostPort("127.0.0.1", strconv.Itoa(config.SystemProxyPort))
		if config.ProbeOnly {
			config.ProbeKey = hex.EncodeToString(secret[:16])
		}
	} else {
		config.ControllerPipe = `\\.\pipe\AutoClash.Mihomo.` + hex.EncodeToString(secret[:16])
		config.DisableTUN = true
	}
	data, err := Generate(config)
	if err != nil {
		return nil, err
	}
	cmd := exec.Command(binary, "-d", directory, "-f", "-")
	cmd.Dir = filepath.Dir(binary)
	cmd.Stdin = bytes.NewReader(data)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: windows.CREATE_NO_WINDOW}
	logs, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	for _, kv := range os.Environ() {
		key := strings.ToUpper(kv)
		if !strings.HasPrefix(key, "CLASH_") && !strings.HasPrefix(key, "LISTEN_NAMEDPIPE_SDDL=") {
			cmd.Env = append(cmd.Env, kv)
		}
	}
	var standby *tunnelStandby
	var leaseWriter *os.File
	if config.ControllerPipe != "" {
		// Mihomo's default pipe descriptor allows all local users.
		user, err := windows.GetCurrentProcessToken().GetTokenUser()
		if err != nil {
			_ = logs.Close()
			return nil, err
		}
		cmd.Env = append(cmd.Env, "LISTEN_NAMEDPIPE_SDDL=D:P(A;;GA;;;"+user.User.Sid.String()+")")
		if s, ok := ctx.Value(standbyKey{}).(*tunnelStandby); ok && config.TunnelDevice == WindowsTunnelDevice {
			// The child starts with TUN disabled. Give only this child a
			// read-only pipe for the adapter identity, never the owner handle.
			reader, writer, err := os.Pipe()
			if err != nil {
				_ = logs.Close()
				return nil, err
			}
			defer reader.Close()
			defer writer.Close()
			fd := reader.Fd()
			if err := windows.SetHandleInformation(windows.Handle(fd), windows.HANDLE_FLAG_INHERIT, windows.HANDLE_FLAG_INHERIT); err != nil {
				_ = logs.Close()
				return nil, err
			}
			cmd.SysProcAttr.AdditionalInheritedHandles = []syscall.Handle{syscall.Handle(fd)}
			cmd.Env = append(cmd.Env, leaseEnv+"="+strconv.FormatUint(uint64(fd), 10))
			standby, leaseWriter = s, writer
		}
	}
	job, err := killOnCloseJob()
	if err != nil {
		return nil, err
	}
	for _, listener := range listeners {
		_ = listener.Close()
	}
	launchStarted := time.Now()
	if err := cmd.Start(); err != nil {
		_ = logs.Close()
		_ = windows.CloseHandle(job)
		return nil, err
	}
	if err := assignToJob(job, uint32(cmd.Process.Pid)); err != nil {
		_ = windows.CloseHandle(job)
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		return nil, err
	}
	failures := make(chan string, 32)
	proxyFailures := make(chan routing.Group, 16)
	tunErrors := make(chan string, 1)
	go scanEngineLogs(logs, failures, tunErrors, config.SelectorName, proxyFailures)
	process := &Process{
		Client:         NewControlClient("http://"+config.Controller, config.Secret),
		Proxy:          localProxy,
		ProbeKey:       config.ProbeKey,
		Done:           make(chan struct{}),
		DirectFailures: failures,
		ProxyFailures:  proxyFailures,
		tunErrors:      tunErrors,
		job:            job,
		config:         config,
	}
	if config.ControllerPipe != "" {
		pid := uint32(cmd.Process.Pid)
		process.Client = NewControlClient("http://mihomo.local", "")
		process.Client.client.Transport = &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			conn, err := winio.DialPipeContext(ctx, config.ControllerPipe)
			if err != nil {
				return nil, err
			}
			var serverPID uint32
			handle, ok := conn.(interface{ Fd() uintptr })
			if !ok || windows.GetNamedPipeServerProcessId(windows.Handle(handle.Fd()), &serverPID) != nil || serverPID != pid {
				_ = conn.Close()
				return nil, errors.New("unexpected Mihomo control process")
			}
			return conn, nil
		}}
	}
	go func() {
		_ = cmd.Wait()
		close(process.Done)
	}()
	if standby != nil {
		// Adapter creation, user-space engine initialization and the control
		// endpoint can now progress in parallel, even on a cold machine.
		process.adapter, err = standby.acquire(binary)
		if err == nil {
			err = ctx.Err()
		}
		if err == nil {
			err = encodingBinary.Write(leaseWriter, encodingBinary.LittleEndian, process.adapter.luid)
		}
		if err != nil {
			process.Close()
			return nil, err
		}
	}
	if err := process.waitReady(ctx); err != nil {
		process.Close()
		return nil, err
	}
	process.startup.ControlMS = time.Since(launchStarted).Milliseconds()
	return process, nil
}

func scanEngineLogs(reader io.Reader, failures chan<- string, tunErrors chan<- string, selector string, proxyFailures chan<- routing.Group) {
	defer close(failures)
	defer close(proxyFailures)
	scanner := bufio.NewScanner(reader)
	for scanner.Scan() {
		line := scanner.Text()
		if strings.Contains(line, "Start TUN listening error:") {
			reason := "Mihomo 无法启动虚拟网卡"
			for _, known := range []string{"set ipv4 address", "set ipv6 address", "set ipv4 dns", "set ipv6 dns", "access is denied", "unable to create adapter", "no default interface"} {
				if strings.Contains(strings.ToLower(line), known) {
					reason += " (" + known + ")"
					break
				}
			}
			select {
			case tunErrors <- reason:
			default:
			}
		}
		_, failure, direct := strings.Cut(line, "[TCP] dial DIRECT ")
		if !direct {
			// A routing hint only: an unreachable destination does not prove
			// a bad node. Forward the group, never the address or raw log.
			if group, ok := proxyFailureGroup(line, selector); ok {
				select {
				case proxyFailures <- group:
				default:
				}
			}
			continue
		}
		_, failure, hasTarget := strings.Cut(failure, " --> ")
		target, _, hasError := strings.Cut(failure, " error:")
		if !hasTarget || !hasError {
			continue
		}
		host, _, err := net.SplitHostPort(target)
		if err != nil || net.ParseIP(host) != nil {
			continue
		}
		rule, err := routing.Parse(host, routing.KindExact)
		if err == nil && rule.Kind == routing.KindExact {
			select {
			case failures <- rule.Domain:
			default:
			}
		}
	}
	_, _ = io.Copy(io.Discard, reader)
}

func proxyFailureGroup(line, selector string) (routing.Group, bool) {
	_, tail, ok := strings.Cut(line, "[TCP] dial ")
	if !ok || selector == "" || !strings.Contains(tail, " --> ") || !strings.Contains(tail, " error:") {
		return "", false
	}
	name, _, _ := strings.Cut(tail, " ")
	for _, group := range []routing.Group{routing.GroupProxy, routing.GroupGame, routing.GroupDownload} {
		if name == SelectorName(group, selector) {
			return group, true
		}
	}
	return "", false
}

func killOnCloseJob() (windows.Handle, error) {
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return 0, err
	}
	info := windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION{}
	info.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE
	_, err = windows.SetInformationJobObject(job, windows.JobObjectExtendedLimitInformation,
		uintptr(unsafe.Pointer(&info)), uint32(unsafe.Sizeof(info)))
	if err != nil {
		_ = windows.CloseHandle(job)
		return 0, err
	}
	return job, nil
}

func assignToJob(job windows.Handle, pid uint32) error {
	process, err := windows.OpenProcess(windows.PROCESS_SET_QUOTA|windows.PROCESS_TERMINATE, false, pid)
	if err != nil {
		return err
	}
	defer windows.CloseHandle(process)
	return windows.AssignProcessToJobObject(job, process)
}

func (p *Process) waitReady(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	// Fast local engines often become ready inside the first 100 ms. Back off
	// only while the process is starting, retaining the PID and version checks.
	started := time.Now()
	pause := 10 * time.Millisecond
	timer := time.NewTimer(pause)
	defer timer.Stop()
	for {
		select {
		case <-p.Done:
			return errors.New("Mihomo exited before startup")
		case <-ctx.Done():
			return ctx.Err()
		case <-timer.C:
		}
		// The local pipe usually appears in the first 200 ms. Capping the
		// initial backoff avoids missing it for another 80-100 ms.
		if p.config.ControllerPipe != "" && time.Since(started) < 200*time.Millisecond {
			pause = 15 * time.Millisecond
		} else {
			pause = min(100*time.Millisecond, 2*pause)
		}
		timer.Reset(pause)
		version, err := p.Client.Version(ctx)
		if err != nil {
			continue
		}
		if version != WindowsEngineVersion {
			return errors.New("unexpected Mihomo version")
		}
		if p.Proxy == "" {
			return nil
		}
		connection, err := (&net.Dialer{Timeout: 300 * time.Millisecond}).DialContext(ctx, "tcp4", p.Proxy)
		if err == nil {
			_ = connection.Close()
			return nil
		}
	}
}

func (p *Process) Close() {
	p.closeEngine()
	p.adapter.destroy()
}

func (p *Process) closeEngine() {
	p.Client.client.CloseIdleConnections()
	_ = windows.CloseHandle(p.job)
	<-p.Done
}

// ReloadProbe replaces the entire candidate set while preserving the
// launch-time interface, local-only listener and authentication settings.
func (p *Process) ReloadProbe(ctx context.Context, outbounds []Outbound) error {
	if !p.config.ProbeOnly || p.config.TunnelDevice != "" || len(outbounds) == 0 {
		return errors.New("invalid probe reload")
	}
	select {
	case <-p.Done:
		return errors.New("probe exited")
	default:
	}
	config := p.config
	config.Outbounds = outbounds
	return p.apply(ctx, config)
}

func (p *Process) ApplyRules(ctx context.Context, rules []routing.Rule) error {
	config := p.config
	config.Rules = rules
	return p.apply(ctx, config)
}

func (p *Process) ApplyGrouped(ctx context.Context, rules []routing.Rule, outbounds []Outbound, groups map[routing.Group][]string) error {
	config := p.config
	config.Rules = rules
	config.Outbounds, config.GroupMembers = outbounds, groups
	return p.apply(ctx, config)
}

func (p *Process) SetTunnel(ctx context.Context, enabled bool) error {
	config := p.config
	config.DisableTUN = !enabled
	return p.apply(ctx, config)
}

func (p *Process) apply(ctx context.Context, config Config) error {
	data, err := Generate(config)
	if err != nil {
		return err
	}
	payload, err := json.Marshal(struct {
		Payload string `json:"payload"`
	}{Payload: string(data)})
	if err != nil {
		return err
	}
	if err := p.Client.request(ctx, http.MethodPut, "/configs", payload, nil); err != nil {
		return err
	}
	p.config = config
	return nil
}
