package core

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"path/filepath"
	"slices"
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
	reusable     bool
	refusal      string
	initialDNS   []netip.Addr
	linkLocal    netip.Addr
	renewed      bool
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

func (s *tunnelStandby) drop() bool {
	if s.idle == nil {
		return true
	}
	s.timer.Stop()
	a := s.idle
	s.idle = nil
	return a.destroy()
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
		if !s.drop() {
			return nil, errAdapterStillPresent
		}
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
	// Windows supplies link-local IPv6 and may report site-local DNS
	// placeholders even before the very first Wintun session.
	// An unknown baseline only disables standby for this adapter.
	a.reusable = a.checkInterface(true) == "" && a.checkAddresses(true) == ""
	return a, nil
}

var errAdapterStillPresent = errors.New("TUN adapter removal not confirmed")

func (a *adapterLease) destroy() bool {
	if a == nil || a.handle == 0 {
		return true
	}
	a.closeAdapter.Call(a.handle)
	a.handle = 0
	// Closing the creating handle has no return value. Windows may finish
	// removing the interface asynchronously, even after it reports down.
	until := time.Now().Add(4 * time.Second)
	for a.luid != 0 && time.Now().Before(until) {
		if a.checkInterface(false) == "missing" {
			return true
		}
		time.Sleep(50 * time.Millisecond)
	}
	return false
}

func (a *adapterLease) park() bool {
	if a == nil || !a.reusable {
		return false
	}
	s := a.owner
	s.mu.Lock()
	defer s.mu.Unlock()
	// IP Helper tables and link status can settle just after EndSession.
	// Do not acknowledge a stop or lend the adapter while either is dirty.
	until := time.Now().Add(250 * time.Millisecond)
	for {
		a.refusal = a.clean()
		if a.refusal == "" {
			break
		}
		if a.refusal == "network" || a.refusal == "identity" || a.refusal == "missing" || time.Now().After(until) {
			return false
		}
		time.Sleep(15 * time.Millisecond)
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
	if reason := a.checkInterface(false); reason != "" {
		return reason
	}
	if issue := a.checkAddresses(false); issue != "" {
		return issue
	}
	var routes *windows.MibIpForwardTable2
	if windows.GetIpForwardTable2(windows.AF_UNSPEC, &routes) != nil {
		return "route_table"
	}
	defer windows.FreeMibTable(unsafe.Pointer(routes))
	for _, row := range routes.Rows() {
		if row.InterfaceLuid == a.luid && row.Protocol != windows.MIB_IPPROTO_LOCAL {
			return "route"
		} // MIB_IPPROTO_LOCAL is OS-owned.
	}
	return ""
}

func (a *adapterLease) checkAddresses(initial bool) string {
	var ips *windows.MibUnicastIpAddressTable
	if windows.GetUnicastIpAddressTable(windows.AF_UNSPEC, &ips) != nil {
		return "address_table"
	}
	defer windows.FreeMibTable(unsafe.Pointer(ips))
	for _, row := range unsafe.Slice(&ips.Table[0], ips.NumEntries) {
		if row.InterfaceLuid != a.luid {
			continue
		}
		if row.Address.Family == windows.AF_INET {
			v4 := (*windows.RawSockaddrInet4)(unsafe.Pointer(&row.Address))
			if netip.AddrFrom4(v4.Addr).IsLinkLocalUnicast() {
				return "ipv4_local"
			}
			if row.PrefixOrigin == windows.IpPrefixOriginManual {
				return "ipv4_manual"
			}
			return "ipv4_other"
		}
		ip := netip.AddrFrom16(row.Address.Addr)
		if row.Address.Family != windows.AF_INET6 || !ip.IsLinkLocalUnicast() {
			return "ipv6_configured"
		}
		if row.PrefixOrigin != windows.IpPrefixOriginWellKnown || row.SuffixOrigin != windows.IpSuffixOriginLinkLayerAddress {
			return "ipv6_origin"
		}
		if initial {
			a.linkLocal = ip
		} else if ip != a.linkLocal {
			a.renewed = true
		}
	}
	return ""
}

func (a *adapterLease) checkInterface(initial bool) string {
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
			var dns []netip.Addr
			for n := nic.FirstDnsServerAddress; n != nil; n = n.Next {
				ip, ok := netip.AddrFromSlice(n.Address.IP())
				if !ok || !ip.Is6() || !netip.MustParsePrefix("fec0::/10").Contains(ip) {
					return "dns"
				}
				dns = append(dns, ip)
			}
			if initial {
				a.initialDNS = dns
			} else if len(dns) > 0 && !slices.Equal(a.initialDNS, dns) {
				return "dns"
			}
			return ""
		}
		return "missing"
	}
	return "interface_table"
}
