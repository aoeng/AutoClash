// Included only in the pinned sing-tun source copy for the Windows engine.
package tun

import (
	"encoding/binary"
	"errors"
	"os"
	"strconv"
	"sync"

	"github.com/metacubex/sing-tun/internal/winipcfg"
	"github.com/metacubex/sing-tun/internal/wintun"
	"golang.org/x/sys/windows"
)

const leaseKey = "CLASH_AUTOCLASH_WINTUN_PIPE"

// One inherited, read-only pipe per engine process. Reloads must use the
// same verified LUID without rereading or reopening a recycled handle.
var lease struct {
	once sync.Once
	id   uint64
}

func readLease(value string) uint64 {
	lease.once.Do(func() {
		fd, err := strconv.ParseUint(value, 10, 64)
		if err != nil || fd == 0 {
			return
		}
		reader := os.NewFile(uintptr(fd), "wintun-lease")
		if reader == nil {
			return
		}
		defer reader.Close()
		var id uint64
		if binary.Read(reader, binary.LittleEndian, &id) == nil {
			lease.id = id
		}
	})
	return lease.id
}

func autoClashAdapter(name string) (*wintun.Adapter, error) {
	value, managed := os.LookupEnv(leaseKey)
	if !managed {
		return wintun.CreateAdapter(name, TunnelType, generateGUIDByDeviceName(name))
	}
	id := readLease(value)
	if id != 0 && name == "AutoClash TUN" {
		a, err := wintun.OpenAdapter(name)
		if err == nil {
			if a.LUID() == id {
				return a, nil
			}
			_ = a.Close()
		}
	}
	// Never fall through to the upstream ErrExist name-only retry.
	return nil, errors.New("invalid AutoClash adapter lease")
}

// Undo only the state installed on this lease. The owner independently
// checks the OS tables after process exit and drops any dirty adapter.
func (t *NativeTun) releaseLease() {
	if _, managed := os.LookupEnv(leaseKey); !managed {
		return
	}
	luid := winipcfg.LUID(t.adapter.LUID())
	if t.options.AutoRoute {
		ranges, _ := t.options.BuildAutoRouteRanges(false)
		for _, r := range ranges {
			gw := t.options.Inet4GatewayAddr()
			if r.Addr().Is6() {
				gw = t.options.Inet6GatewayAddr()
			}
			_ = luid.DeleteRoute(r, gw)
		}
	}
	if len(t.options.Inet4Address) > 0 {
		_ = luid.FlushDNS(winipcfg.AddressFamily(windows.AF_INET))
		for _, p := range t.options.Inet4Address {
			_ = luid.DeleteIPAddress(p)
		}
	}
	if len(t.options.Inet6Address) > 0 {
		_ = luid.FlushDNS(winipcfg.AddressFamily(windows.AF_INET6))
		for _, p := range t.options.Inet6Address {
			_ = luid.DeleteIPAddress(p)
		}
	}
}
