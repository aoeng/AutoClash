package core

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

const WindowsTunnelDevice = "AutoClash TUN"

var getBestInterface = windows.NewLazySystemDLL("iphlpapi.dll").NewProc("GetBestInterfaceEx")

// TunnelReady reports whether Windows has routed at least one address family
// through the owned adapter.
func TunnelReady() bool {
	index, ipv4, ipv6 := tunnelRoutes()
	return index != 0 && (ipv4 == index || ipv6 == index)
}

func preferredInterfaces() (ipv4, ipv6 uint32) {
	v4 := windows.RawSockaddrInet4{Family: windows.AF_INET, Addr: [4]byte{1, 1, 1, 1}}
	v6 := windows.RawSockaddrInet6{Family: windows.AF_INET6, Addr: netip.MustParseAddr("2606:4700:4700::1111").As16()}
	return bestInterface(unsafe.Pointer(&v4)), bestInterface(unsafe.Pointer(&v6))
}

func tunnelRoutes() (index, ipv4, ipv6 uint32) {
	adapter, err := net.InterfaceByName(WindowsTunnelDevice)
	if err != nil || adapter.Flags&net.FlagUp == 0 {
		return 0, 0, 0
	}
	ipv4, ipv6 = preferredInterfaces()
	return uint32(adapter.Index), ipv4, ipv6
}

func bestInterface(address unsafe.Pointer) uint32 {
	var index uint32
	result, _, _ := getBestInterface.Call(uintptr(address), uintptr(unsafe.Pointer(&index)))
	if result != 0 {
		return 0
	}
	return index
}

// TunnelStartup contains timings only. Routes must be confirmed separately
// from a successful controller response. No addresses cross the service pipe.
type TunnelStartup struct {
	ControlMS int64 `json:"control_ms"`
	EnableMS  int64 `json:"enable_ms"`
	RouteMS   int64 `json:"route_ms"`
}

func (p *Process) StartupTiming() TunnelStartup { return p.startup }

func (p *Process) StartTunnel(ctx context.Context) error {
	_, originalIPv6 := preferredInterfaces()
	p.requiresIPv6 = originalIPv6 != 0
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	started := time.Now()
	if err := p.SetTunnel(ctx, true); err != nil {
		return errors.New("Mihomo 未接受 TUN 配置")
	}
	enabled := time.Now()
	p.startup.EnableMS = enabled.Sub(started).Milliseconds()
	// Promptly observe a warm adapter without polling at high frequency
	// throughout a slow driver installation.
	pause := 15 * time.Millisecond
	timer := time.NewTimer(pause)
	defer timer.Stop()
	for {
		if p.TunnelHealthy() {
			p.startup.RouteMS = time.Since(enabled).Milliseconds()
			return nil
		}
		select {
		case <-p.Done:
			return errors.New("Mihomo exited during TUN startup")
		case message := <-p.tunErrors:
			return errors.New(message)
		case <-ctx.Done():
			index, ipv4, ipv6 := tunnelRoutes()
			return fmt.Errorf("Windows 路由未就绪 (TUN=%d IPv4=%d IPv6=%d)", index, ipv4, ipv6)
		case <-timer.C:
			pause = min(100*time.Millisecond, 2*pause)
			timer.Reset(pause)
		}
	}
}

func (p *Process) TunnelHealthy() bool {
	index, ipv4, ipv6 := tunnelRoutes()
	return index != 0 && ipv4 == index && (ipv6 == index || ipv6 == 0 && !p.requiresIPv6)
}

func (p *Process) CloseTunnel() error { return p.closeTunnel(false) }

// StopTunnel permits a brief standby only after an explicit, clean stop.
func (p *Process) StopTunnel() error { return p.closeTunnel(true) }

func (p *Process) closeTunnel(standby bool) error {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	disabled := false
	select {
	case <-p.Done:
	default:
		disabled = p.SetTunnel(ctx, false) == nil
	}
	p.closeEngine()
	if standby && disabled && p.adapter.park() {
		p.adapter = nil
		return nil
	}
	if p.adapter != nil {
		if !p.adapter.destroy() {
			return errAdapterStillPresent
		}
		return nil
	}
	// Windows sometimes removes the adapter asynchronously after the last
	// Wintun handle closes.
	for range 50 {
		adapter, err := net.InterfaceByName(WindowsTunnelDevice)
		if err != nil {
			return nil
		}
		addresses, err := adapter.Addrs()
		if err == nil && (adapter.Flags&net.FlagUp == 0 || len(addresses) == 0) {
			return nil
		}
		time.Sleep(100 * time.Millisecond)
	}
	return errors.New("TUN adapter still has active addresses")
}
