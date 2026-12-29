// Package mobile is the gomobile binding for an OS-owned Android or Apple VPN.
// The OS owns authorization, routes and physical network changes.
package mobile

import (
	"context"
	"maps"
	"net/netip"
	"time"

	"autoclash/apps/desktop/internal/core"
	"autoclash/apps/desktop/internal/portable"
	"autoclash/apps/desktop/internal/probe"
	"autoclash/apps/desktop/internal/routing"
	"autoclash/apps/desktop/internal/subscription"
	"github.com/metacubex/mihomo/adapter"
	"github.com/metacubex/mihomo/common/utils"
	"github.com/metacubex/mihomo/component/process"
	"github.com/metacubex/mihomo/config"
	C "github.com/metacubex/mihomo/constant"
	"github.com/metacubex/mihomo/hub/executor"
	"github.com/metacubex/mihomo/listener"
	LC "github.com/metacubex/mihomo/listener/config"
	"github.com/metacubex/mihomo/log"
	"github.com/metacubex/mihomo/tunnel"
	"github.com/metacubex/mihomo/tunnel/statistic"
)

const (
	selectorName = "AutoClash"
	bootstrapDNS = "223.5.5.5"
)

func engineConfig(rules []routing.Rule, outbounds []core.Outbound) (*config.Config, error) {
	data, err := core.Generate(core.Config{SelectorName: selectorName, DisableTUN: true, Rules: rules, Outbounds: outbounds})
	if err != nil {
		return nil, err
	}
	defer clear(data)
	raw, err := config.UnmarshalRawConfig(data)
	if err != nil {
		return nil, err
	}
	raw.LogLevel = log.SILENT
	raw.FindProcessMode = process.FindProcessOff
	raw.Profile.StoreSelected = false
	raw.Profile.StoreFakeIP = false
	raw.DNS.IPv6 = true
	raw.DNS.NameServer = []string{bootstrapDNS}
	raw.DNS.DefaultNameserver = []string{bootstrapDNS}
	raw.Tun.Stack = C.TunGvisor
	raw.Tun.MTU = 1500
	raw.Tun.DNSHijack = []string{"any:53", "tcp://any:53"}
	raw.Tun.RecvMsgX = false
	raw.Tun.SendMsgX = false
	cfg, err := config.ParseRawConfig(raw)
	if err != nil {
		return nil, err
	}
	// Mihomo otherwise derives the interface IP from its separate fake-IP pool.
	cfg.General.Tun.Inet4Address = []netip.Prefix{netip.MustParsePrefix("172.19.0.1/30")}
	cfg.General.Tun.Inet6Address = []netip.Prefix{netip.MustParsePrefix("fdfe:dcba:9876::1/126")}
	return cfg, nil
}

func openEngine(fd int64, port int, home string, network *network, rules []routing.Rule) bool {
	log.SetLevel(log.SILENT)
	C.SetHomeDir(home)
	cfg, err := engineConfig(rules, nil)
	if err != nil {
		return false
	}
	if port != 0 {
		cfg.General.AllowLan = false
		cfg.General.BindAddress = "127.0.0.1"
		cfg.General.MixedPort = port
		cfg.DNS.Enable = false
		activeNetwork.Store(network)
		executor.ApplyConfig(cfg, true)
		if listener.GetPorts().MixedPort != port {
			closeEngine()
			return false
		}
		return true
	}
	owned, err := borrow(fd)
	if err != nil {
		return false
	}
	activeNetwork.Store(network)
	cfg.General.Tun.Enable = true
	cfg.General.Tun.FileDescriptor = owned
	executor.ApplyConfig(cfg, true)
	actual := listener.GetTunConf()
	if !actual.Enable || actual.FileDescriptor != owned {
		closeEngine()
		return false
	}
	return true
}

func closeEngine() {
	activeNetwork.Store(nil)
	tunnel.OnSuspend()
	// Shutdown alone leaves LastTunConf enabled. A reused fd would make
	// ReCreateTun skip the next listener after a network change.
	listener.ReCreateTun(LC.Tun{}, tunnel.Tunnel)
	if listener.GetPorts().MixedPort != 0 {
		listener.ReCreateMixed(0, tunnel.Tunnel)
	}
	statistic.DefaultManager.Range(func(c statistic.Tracker) bool { _ = c.Close(); return true })
	executor.Shutdown()
	tunnel.UpdateProxies(nil, nil)
	tunnel.UpdateRules(nil, nil, nil)
}

func setChoice(proxies map[string]C.Proxy, id string) bool {
	group := proxies[selectorName]
	if group == nil {
		return false
	}
	selector, ok := group.Adapter().(interface {
		Set(string) error
		Now() string
	})
	return ok && selector.Set(id) == nil && selector.Now() == id
}

// Prepare a complete replacement off the live path. Updating the proxies
// does not re-open the host fd, reset DNS or revert a concurrent rule edit.
func replaceNodes(outbounds []core.Outbound, id string) bool {
	cfg, err := engineConfig(nil, outbounds)
	if err != nil || !setChoice(cfg.Proxies, id) {
		return false
	}
	tunnel.UpdateProxies(cfg.Proxies, cfg.Providers)
	return true
}

func replaceRules(rules []routing.Rule) bool {
	cfg, err := engineConfig(rules, nil)
	if err != nil {
		return false
	}
	tunnel.UpdateRules(cfg.Rules, cfg.SubRules, cfg.RuleProviders)
	return true
}

type httpsProbe struct {
	fields map[string]map[string]any
}

func (p httpsProbe) Probe(ctx context.Context, node subscription.Node) probe.Outcome {
	// Multiple rounds can use the same read-only configuration. Avoid
	// mutating the live selector or a previous scan's snapshot.
	fields := maps.Clone(p.fields[node.Fingerprint])
	if fields == nil || node.Fingerprint == "" {
		return probe.Outcome{Err: "config"}
	}
	fields["name"] = node.Fingerprint
	outbound, err := adapter.ParseProxy(fields)
	if err != nil {
		return probe.Outcome{Err: "config"}
	}
	defer outbound.Close()
	return portable.VerifyHTTPS(ctx, func(call context.Context, target string, _ time.Duration) (int, bool) {
		delay, err := outbound.URLTest(call, target, utils.IntRanges[uint16]{utils.NewRange[uint16](204, 204)})
		// URLTest may return nil error for non-204 responses. The per-URL
		// history, not aggregate proxy health, confirms the expected status.
		return int(delay), err == nil && delay > 0 && outbound.LastDelayForTestUrl(target) == delay
	})
}
