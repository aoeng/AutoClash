package core

import (
	"context"
	"errors"
	"net"
	"path/filepath"
	"strings"
	"sync"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

const standbyLifetime = 10 * time.Second
const leaseEnv = "CLASH_AUTOCLASH_WINTUN_LUID"

type standbyKey struct{}

// The service serializes connections. Only the expiration callback can
// compete for the single empty adapter, never for a running session.
type tunnelStandby struct {
	mu      sync.Mutex
	driver  *windows.LazyDLL
	network func() (string, uint64)
	idle    *adapterLease
	timer   *time.Timer
}

type adapterLease struct {
	owner        *tunnelStandby
	handle       uintptr
	closeAdapter *windows.LazyProc
	luid         uint64
	network      string
	generation   uint64
	ipv4, ipv6   uint32
	expires      time.Time
}

// WithTunnelStandby is for the installed service with a trusted engine
// directory. No DLL is loaded until an actual TUN launch is requested.
func WithTunnelStandby(ctx context.Context, network func() (string, uint64)) (context.Context, func()) {
	s := &tunnelStandby{network: network}
	return context.WithValue(ctx, standbyKey{}, s), func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		s.drop()
	}
}

func (s *tunnelStandby) drop() {
	if s.idle != nil {
		s.timer.Stop()
		s.idle.destroy()
		s.idle = nil
	}
}

func (s *tunnelStandby) acquire(binary string) (*adapterLease, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if a := s.idle; a != nil {
		if time.Now().Before(a.expires) && a.clean() == "" {
			s.timer.Stop()
			s.idle = nil
			return a, nil
		}
		s.drop()
	}
	// Never open, change or destroy a device that we didn't create.
	interfaces, err := net.Interfaces()
	if err != nil {
		return nil, err
	}
	for _, nic := range interfaces {
		if strings.EqualFold(nic.Name, WindowsTunnelDevice) {
			return nil, errors.New("TUN name is in use")
		}
	}
	if !filepath.IsAbs(binary) {
		return nil, errors.New("absolute engine path required")
	}
	if s.driver == nil {
		s.driver = windows.NewLazyDLL(filepath.Join(filepath.Dir(binary), "wintun.dll"))
	}
	dll := s.driver
	create := dll.NewProc("WintunCreateAdapter")
	closeAdapter := dll.NewProc("WintunCloseAdapter")
	getID := dll.NewProc("WintunGetAdapterLUID")
	if create.Find() != nil || closeAdapter.Find() != nil || getID.Find() != nil {
		return nil, errors.New("unavailable Wintun driver")
	}
	network, generation := s.network()
	v4, v6 := preferredInterfaces()
	name, _ := windows.UTF16PtrFromString(WindowsTunnelDevice)
	kind, _ := windows.UTF16PtrFromString("AutoClash")
	h, _, _ := create.Call(uintptr(unsafe.Pointer(name)), uintptr(unsafe.Pointer(kind)), 0)
	if h == 0 {
		return nil, errors.New("cannot create TUN adapter")
	}
	a := &adapterLease{owner: s, handle: h, closeAdapter: closeAdapter, network: network, generation: generation, ipv4: v4, ipv6: v6}
	getID.Call(h, uintptr(unsafe.Pointer(&a.luid)))
	if a.luid == 0 {
		a.destroy()
		return nil, errors.New("invalid Wintun identity")
	}
	return a, nil
}

func (a *adapterLease) destroy() {
	if a != nil && a.handle != 0 {
		a.closeAdapter.Call(a.handle)
		a.handle = 0
	}
}

func (a *adapterLease) park() bool {
	if a == nil {
		return false
	}
	s := a.owner
	s.mu.Lock()
	defer s.mu.Unlock()
	if a.clean() != "" {
		return false
	}
	s.drop()
	expires := time.Now().Add(standbyLifetime)
	a.expires = expires
	s.idle = a
	s.timer = time.AfterFunc(standbyLifetime, func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.idle == a && a.expires == expires {
			s.drop()
		}
	})
	return true
}

// Verify both on return and on checkout. A down interface alone says
// nothing about configured addresses, DNS or routes held by the OS.
func (a *adapterLease) clean() string {
	network, generation := a.owner.network()
	if network == "" || network != a.network || generation != a.generation {
		return "network"
	}
	if v4, v6 := preferredInterfaces(); v4 == 0 || v4 != a.ipv4 || v6 != a.ipv6 {
		return "uplink"
	}
	if reason := a.checkInterface(); reason != "" {
		return reason
	}
	var ips *windows.MibUnicastIpAddressTable
	if windows.GetUnicastIpAddressTable(windows.AF_UNSPEC, &ips) != nil {
		return "ip_table"
	}
	defer windows.FreeMibTable(unsafe.Pointer(ips))
	for _, row := range unsafe.Slice(&ips.Table[0], ips.NumEntries) {
		if row.InterfaceLuid == a.luid {
			return "ip"
		}
	}
	var routes *windows.MibIpForwardTable2
	if windows.GetIpForwardTable2(windows.AF_UNSPEC, &routes) != nil {
		return "route_table"
	}
	defer windows.FreeMibTable(unsafe.Pointer(routes))
	for _, row := range routes.Rows() {
		if row.InterfaceLuid == a.luid && row.Protocol != 2 {
			return "route"
		} // MIB_IPPROTO_LOCAL is OS-owned.
	}
	return ""
}

func (a *adapterLease) checkInterface() string {
	size := uint32(16 << 10)
	for range 3 {
		buffer := make([]byte, size)
		first := (*windows.IpAdapterAddresses)(unsafe.Pointer(&buffer[0]))
		err := windows.GetAdaptersAddresses(windows.AF_UNSPEC, windows.GAA_FLAG_INCLUDE_ALL_INTERFACES, 0, first, &size)
		if err == windows.ERROR_BUFFER_OVERFLOW {
			continue
		}
		if err != nil {
			return "interface_table"
		}
		for nic := first; nic != nil; nic = nic.Next {
			if nic.Luid != a.luid {
				continue
			}
			if windows.UTF16PtrToString(nic.FriendlyName) != WindowsTunnelDevice || nic.IfType != 53 {
				return "identity"
			}
			if nic.OperStatus != windows.IfOperStatusDown {
				return "online"
			}
			if nic.FirstDnsServerAddress != nil {
				return "dns"
			}
			return ""
		}
		break
	}
	return "missing"
}
