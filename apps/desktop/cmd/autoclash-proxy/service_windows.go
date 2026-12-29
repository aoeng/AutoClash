package main

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"os"
	"path/filepath"
	"sync/atomic"
	"time"
	"unsafe"

	"github.com/Microsoft/go-winio"
	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/svc"

	"autoclash/apps/desktop/internal/core"
	"autoclash/apps/desktop/internal/probe"
	"autoclash/apps/desktop/internal/storage"
)

const serviceName = "AutoClashTun"
const servicePipe = `\\.\pipe\AutoClash.Tun.v1`
const standbyPipe = `\\.\pipe\AutoClash.Tun.Standby.v1`

// Use read and data-write access without granting FILE_CREATE_PIPE_INSTANCE.
const pipeClientAccess = windows.GENERIC_READ | windows.FILE_WRITE_DATA

type powerKey struct{}
type wakeKey struct{}

func resumeGeneration(ctx context.Context) uint64 {
	if power, ok := ctx.Value(powerKey{}).(*atomic.Uint64); ok {
		return power.Load()
	}
	return 0
}

func isResumeEvent(event uint32) bool {
	// PBT_APMRESUMECRITICAL, PBT_APMRESUMESUSPEND and PBT_APMRESUMEAUTOMATIC.
	return event == 6 || event == 7 || event == 18
}

type tunService struct {
	owner *windows.SID
}

func runService(userSID string) int {
	sid, err := windows.StringToSid(userSID)
	if err != nil || sid.IsWellKnown(windows.WinLocalSystemSid) {
		return 1
	}
	if err := svc.Run(serviceName, tunService{owner: sid}); err != nil {
		return 1
	}
	return 0
}

func (s tunService) Execute(_ []string, requests <-chan svc.ChangeRequest, statuses chan<- svc.Status) (bool, uint32) {
	statuses <- svc.Status{State: svc.StartPending, WaitHint: 5000}
	executable, err := os.Executable()
	if err != nil {
		return true, 1
	}
	installDir := filepath.Dir(executable)
	directory := filepath.Join(installDir, "state")
	if err := os.MkdirAll(directory, 0o700); err != nil {
		return true, 2
	}
	// Owner can exchange messages with this instance. Only LocalSystem and
	// administrators can create additional instances of the named pipe.
	pipeConfig := &winio.PipeConfig{
		SecurityDescriptor: "D:P(A;;GA;;;SY)(A;;GA;;;BA)(A;;0x0012008b;;;" + s.owner.String() + ")",
	}
	listener, err := winio.ListenPipe(servicePipe, pipeConfig)
	if err != nil {
		return true, 3
	}
	defer listener.Close()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var power atomic.Uint64
	ctx = context.WithValue(ctx, powerKey{}, &power)
	wake := make(chan struct{}, 1)
	ctx = context.WithValue(ctx, wakeKey{}, (<-chan struct{})(wake))
	done := make(chan struct{})
	go func() {
		defer close(done)
		serveClients(ctx, listener, directory, filepath.Join(installDir, "mihomo.exe"), pipeConfig)
	}()
	running := svc.Status{State: svc.Running, Accepts: svc.AcceptStop | svc.AcceptShutdown | svc.AcceptPowerEvent}
	statuses <- running
	for {
		select {
		case <-done:
			return true, 4
		case request, ok := <-requests:
			if ok && request.Cmd == svc.PowerEvent {
				if isResumeEvent(request.EventType) {
					power.Add(1)
					select {
					case wake <- struct{}{}:
					default:
					}
				}
				continue
			}
			if ok && request.Cmd == svc.Interrogate {
				statuses <- running
				continue
			}
			if ok && request.Cmd != svc.Stop && request.Cmd != svc.Shutdown {
				continue
			}
			statuses <- svc.Status{State: svc.StopPending, WaitHint: 25000}
			cancel()
			_ = listener.Close()
			<-done
			return false, 0
		}
	}
}

// A client can release its control pipe on every disconnect. A separate,
// data-free lifetime pipe is held by the native tray process until exit.
// Neither pipe can supply a driver path or an adapter identifier.
func serveStandby(ctx context.Context, listener net.Listener, binary string) {
	for ctx.Err() == nil {
		conn, err := listener.Accept()
		if err != nil {
			return
		}
		owner, cancel := context.WithCancel(ctx)
		stop := context.AfterFunc(owner, func() { _ = conn.Close() })
		done := make(chan struct{})
		go func() { defer close(done); core.MaintainTunnelStandby(owner, binary) }()
		var unused [1]byte
		_, _ = conn.Read(unused[:]) // disconnect or unexpected data ends the lease
		cancel()
		stop()
		_ = conn.Close()
		<-done
	}
}

func serveClients(ctx context.Context, listener net.Listener, directory, binary string, pipeConfig *winio.PipeConfig) {
	serviceCtx := ctx
	ctx, release := core.WithTunnelStandby(ctx, func() (string, uint64) { return networkID(), resumeGeneration(serviceCtx) })
	defer release()
	// Prewarming is optional. A missing lifetime endpoint must not take
	// the authenticated control channel or normal startup down with it.
	if standby, err := winio.ListenPipe(standbyPipe, pipeConfig); err == nil {
		life, cancel := context.WithCancel(ctx)
		done := make(chan struct{})
		go func() { defer close(done); serveStandby(life, standby, binary) }()
		defer func() { cancel(); _ = standby.Close(); <-done }()
	}
	history := probe.NewHistory(20)
	store, _ := storage.OpenHistoryStore(filepath.Join(directory, "https-history.json"))
	if store != nil {
		history.Restore(store.Snapshot())
	}
	for ctx.Err() == nil {
		connection, err := listener.Accept()
		if err != nil {
			return
		}
		clientCtx, cancel := context.WithCancel(ctx)
		stopClose := context.AfterFunc(clientCtx, func() { _ = connection.Close() })
		commands := make(chan command)
		go readCommands(clientCtx, connection, commands, false)
		serve(clientCtx, commands, json.NewEncoder(pipeWriter{connection}), directory, binary, history, store, true)
		cancel()
		stopClose()
		_ = connection.Close()
	}
}

type pipeWriter struct{ net.Conn }

func (p pipeWriter) Write(data []byte) (int, error) {
	if err := p.SetWriteDeadline(time.Now().Add(2 * time.Second)); err != nil {
		return 0, err
	}
	return p.Conn.Write(data)
}

func bridgeService() int {
	connection, info := serviceConnection()
	if connection == nil {
		message := "Windows TUN 服务不可用，请在设置中检查"
		if info.Status == "upgrade" {
			message = "请先在设置中升级 Windows TUN 服务"
		}
		_ = json.NewEncoder(os.Stdout).Encode(state{State: "failed", Message: message, Service: info})
		return 1
	}
	defer connection.Close()
	if json.NewEncoder(os.Stdout).Encode(state{State: "stopped", Service: info}) != nil {
		return 1
	}
	bridge := userRecoveryBridge()
	go func() {
		bridge.sendCommands(os.Stdin, pipeWriter{connection})
		_ = connection.Close()
	}()
	bridge.receiveStates(connection, json.NewEncoder(os.Stdout))
	return 0
}

func connectService(ctx context.Context) (net.Conn, error) {
	expectedPID, err := runningServicePID()
	if err != nil {
		return nil, err
	}
	connection, err := winio.DialPipeAccess(ctx, servicePipe, pipeClientAccess)
	if err != nil {
		return nil, err
	}
	handle, ok := connection.(interface{ Fd() uintptr })
	var pid uint32
	if !ok || windows.GetNamedPipeServerProcessId(windows.Handle(handle.Fd()), &pid) != nil || pid != expectedPID {
		_ = connection.Close()
		return nil, errors.New("unexpected Windows service pipe owner")
	}
	return connection, nil
}

func runningServicePID() (uint32, error) {
	manager, err := windows.OpenSCManager(nil, nil, windows.SC_MANAGER_CONNECT)
	if err != nil {
		return 0, err
	}
	defer windows.CloseServiceHandle(manager)
	name, _ := windows.UTF16PtrFromString(serviceName)
	service, err := windows.OpenService(manager, name, windows.SERVICE_QUERY_STATUS)
	if err != nil {
		return 0, err
	}
	defer windows.CloseServiceHandle(service)
	status := windows.SERVICE_STATUS_PROCESS{}
	var needed uint32
	err = windows.QueryServiceStatusEx(service, windows.SC_STATUS_PROCESS_INFO,
		(*byte)(unsafe.Pointer(&status)), uint32(unsafe.Sizeof(status)), &needed)
	if err != nil {
		return 0, err
	}
	if status.CurrentState != windows.SERVICE_RUNNING || status.ProcessId == 0 {
		return 0, errServiceStopped
	}
	return status.ProcessId, nil
}
