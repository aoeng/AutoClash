package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"math/bits"
	"net"
	"net/netip"
	"slices"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"

	"autoclash/apps/desktop/internal/core"
	"autoclash/apps/desktop/internal/subscription"
)

type physicalKey struct{}

type physicalPath struct {
	pins     pinCache
	index    uint32
	name     string
	dns      []string
	resolver *net.Resolver
}

func physicalFrom(ctx context.Context) *physicalPath {
	path, _ := ctx.Value(physicalKey{}).(*physicalPath)
	return path
}

func capturePhysical() *physicalPath {
	return physicalFor(primaryUplink())
}

func physicalFor(u uplink) *physicalPath {
	index := u.index
	if index == 0 {
		return nil
	}
	adapter, err := net.InterfaceByIndex(int(index))
	if err != nil || adapter.Name == core.WindowsTunnelDevice || adapter.Flags&(net.FlagUp|net.FlagLoopback) != net.FlagUp {
		return nil
	}
	path := &physicalPath{index: index, name: adapter.Name, dns: u.dns}
	if len(path.dns) == 0 {
		return nil
	}
	path.resolver = &net.Resolver{PreferGo: true, Dial: func(ctx context.Context, network, _ string) (net.Conn, error) {
		var failure error
		for _, server := range path.dns {
			conn, err := path.dial(ctx, network, net.JoinHostPort(server, "53"))
			if err == nil {
				return conn, nil
			}
			failure = err
		}
		return nil, failure
	}}
	return path
}

// A TUN installs more-specific routes. Compare physical default routes only,
// so an unrelated container adapter appearing cannot invalidate a session.
type uplink struct {
	index     uint32
	metric    uint64
	gateway   uint32
	addresses []string
	dns       []string
}

func chooseUplink(routes []uplink) uplink {
	var best uplink
	for _, r := range routes {
		if r.index == 0 || len(r.addresses) == 0 {
			continue
		}
		if best.index == 0 || r.metric < best.metric || r.metric == best.metric && (r.index < best.index || r.index == best.index && r.gateway < best.gateway) {
			best = r
		}
	}
	return best
}

func (u uplink) identity() string {
	if u.index == 0 {
		return ""
	}
	addresses := slices.Clone(u.addresses)
	slices.Sort(addresses)
	sum := sha256.Sum256([]byte(fmt.Sprintf("uplink-v2/%d/%d/%v/%v", u.index, u.gateway, addresses, u.dns)))
	return hex.EncodeToString(sum[:])
}

func networkID() string { return primaryUplink().identity() }

// Wintun adapters (including third-party software) advertise ifType
// propVirtual(53). Their low-metric default route can return synthetic DNS
// addresses, which must never be used as real subscription destinations.
func eligibleUplink(kind uint32, name string) bool {
	const ifTypePropVirtual = 53
	return name != core.WindowsTunnelDevice && kind != ifTypePropVirtual &&
		kind != windows.IF_TYPE_TUNNEL && kind != windows.IF_TYPE_SOFTWARE_LOOPBACK
}

func primaryUplink() uplink {
	var table *windows.MibIpForwardTable2
	if windows.GetIpForwardTable2(windows.AF_INET, &table) != nil {
		return uplink{}
	}
	defer windows.FreeMibTable(unsafe.Pointer(table))
	var routes []uplink
	for adapter := adapters(); adapter != nil; adapter = adapter.Next {
		if adapter.OperStatus != windows.IfOperStatusUp || !eligibleUplink(adapter.IfType, windows.UTF16PtrToString(adapter.FriendlyName)) {
			continue
		}
		for _, row := range table.Rows() {
			if row.InterfaceIndex != adapter.IfIndex || row.DestinationPrefix.PrefixLength != 0 || row.Loopback != 0 || row.ValidLifetime == 0 {
				continue
			}
			u := uplink{index: row.InterfaceIndex, metric: uint64(row.Metric) + uint64(adapter.Ipv4Metric), gateway: row.NextHop.Data[0], dns: adapterDNS(adapter)}
			for addr := adapter.FirstUnicastAddress; addr != nil; addr = addr.Next {
				if ip := addr.Address.IP().To4(); ip != nil && ip.IsGlobalUnicast() {
					u.addresses = append(u.addresses, ip.String())
				}
			}
			routes = append(routes, u)
		}
	}
	return chooseUplink(routes)
}

func adapters() *windows.IpAdapterAddresses {
	size := uint32(15 << 10)
	for range 3 {
		buffer := make([]byte, size)
		first := (*windows.IpAdapterAddresses)(unsafe.Pointer(&buffer[0]))
		err := windows.GetAdaptersAddresses(windows.AF_UNSPEC, 0, 0, first, &size)
		if err == windows.ERROR_BUFFER_OVERFLOW {
			continue
		}
		if err != nil {
			return nil
		}
		return first
	}
	return nil
}

func adapterDNS(adapter *windows.IpAdapterAddresses) []string {
	var servers []string
	for entry := adapter.FirstDnsServerAddress; entry != nil; entry = entry.Next {
		ip := entry.Address.IP().To4()
		if ip != nil && !ip.IsLoopback() && !ip.IsUnspecified() {
			servers = append(servers, ip.String())
		}
	}
	return servers
}

func physicalDNS(index uint32) []string {
	for a := adapters(); a != nil; a = a.Next {
		if a.IfIndex == index {
			return adapterDNS(a)
		}
	}
	return nil
}

func (p *physicalPath) valid() bool {
	if p == nil {
		return false
	}
	adapter, err := net.InterfaceByIndex(int(p.index))
	return err == nil && adapter.Name == p.name && adapter.Flags&net.FlagUp != 0 && slices.Equal(physicalDNS(p.index), p.dns)
}

func (p *physicalPath) dial(ctx context.Context, network, address string) (net.Conn, error) {
	if network != "tcp" && network != "tcp4" && network != "udp" && network != "udp4" {
		return nil, errors.New("unsupported probe network")
	}
	const ipUnicastInterface = 31
	dialer := net.Dialer{Timeout: 4 * time.Second, Control: func(_, _ string, socket syscall.RawConn) error {
		var bindErr error
		err := socket.Control(func(fd uintptr) {
			bindErr = windows.SetsockoptInt(windows.Handle(fd), windows.IPPROTO_IP, ipUnicastInterface, int(bits.ReverseBytes32(p.index)))
		})
		return errors.Join(err, bindErr)
	}}
	return dialer.DialContext(ctx, network[:3]+"4", address)
}

func (p *physicalPath) lookupFunc() func(context.Context, string) ([]netip.Addr, error) {
	if p == nil {
		return nil
	}
	return func(ctx context.Context, host string) ([]netip.Addr, error) {
		return p.resolver.LookupNetIP(ctx, "ip4", host)
	}
}

func (p *physicalPath) fetchOptions() subscription.FetchOptions {
	options := subscription.FetchOptions{LookupHost: p.lookupFunc(), DialContext: p.dial}
	options.Transport = subscription.NewPublicTransport(options)
	return options
}
