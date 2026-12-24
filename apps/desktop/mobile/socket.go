package mobile

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"sync/atomic"
	"syscall"
	"time"

	"autoclash/apps/desktop/internal/subscription"
	"github.com/metacubex/mihomo/component/dialer"
)

// Protector binds a socket to the Android physical network before connect.
// A nil protector is valid only when the host excludes extension sockets.
type Protector interface {
	Protect(fd int64) bool
}

type network struct{ protector Protector }

var activeNetwork atomic.Pointer[network]
var errUnprotected = errors.New("physical network unavailable")

// Install once. Replacing the hook while Mihomo is dialing is a data race.
func init() {
	dialer.DefaultSocketHook = func(networkName, address string, conn syscall.RawConn) error {
		return activeNetwork.Load().control(networkName, address, conn)
	}
}

func (n *network) control(_, _ string, conn syscall.RawConn) error {
	if n == nil || n != activeNetwork.Load() {
		return errUnprotected
	}
	if n.protector == nil {
		return nil
	}
	allowed := false
	if err := conn.Control(func(fd uintptr) { allowed = n.protector.Protect(int64(fd)) }); err != nil {
		return err
	}
	if !allowed || n != activeNetwork.Load() {
		return errUnprotected
	}
	return nil
}

// Never ask a VPN DNS server to resolve the subscription or its nodes.
func (n *network) fetchOptions() subscription.FetchOptions {
	physical := &net.Dialer{Control: n.control, Timeout: 5 * time.Second}
	resolver := &net.Resolver{PreferGo: true, Dial: func(ctx context.Context, network, _ string) (net.Conn, error) {
		return physical.DialContext(ctx, network, bootstrapDNS+":53")
	}}
	return subscription.FetchOptions{
		DialContext: physical.DialContext,
		LookupHost: func(ctx context.Context, host string) ([]netip.Addr, error) {
			return resolver.LookupNetIP(ctx, "ip", host)
		},
	}
}
