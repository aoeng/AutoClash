package core

import (
	"net/netip"
	"testing"
	"unsafe"

	"golang.org/x/sys/windows"
)

func TestStandbyOnlyAllowsAutomaticLinkLocal(t *testing.T) {
	row := windows.MibUnicastIpAddressRow{
		PrefixOrigin:       windows.IpPrefixOriginWellKnown,
		SuffixOrigin:       windows.IpSuffixOriginLinkLayerAddress,
		OnLinkPrefixLength: 16,
	}
	v4 := (*windows.RawSockaddrInet4)(unsafe.Pointer(&row.Address))
	v4.Family = windows.AF_INET
	v4.Addr = [4]byte{169, 254, 25, 12}
	if !automaticLinkLocal(&row) {
		t.Fatal("rejected Windows link-local address")
	}
	row.PrefixOrigin = windows.IpPrefixOriginManual
	if automaticLinkLocal(&row) {
		t.Fatal("accepted manual IPv4")
	}
	row.PrefixOrigin = windows.IpPrefixOriginWellKnown
	row.SuffixOrigin = windows.IpSuffixOriginManual
	if automaticLinkLocal(&row) {
		t.Fatal("accepted manual suffix")
	}
	row.SuffixOrigin = windows.IpSuffixOriginLinkLayerAddress
	row.OnLinkPrefixLength = 24
	if automaticLinkLocal(&row) {
		t.Fatal("accepted unexpected subnet")
	}
	row.OnLinkPrefixLength = 16
	v4.Addr = [4]byte{198, 18, 0, 1}
	if automaticLinkLocal(&row) {
		t.Fatal("accepted tunnel address")
	}
	row.Address = windows.RawSockaddrInet6{Family: windows.AF_INET6, Addr: netip.MustParseAddr("fe80::1").As16()}
	row.OnLinkPrefixLength = 64
	if !automaticLinkLocal(&row) {
		t.Fatal("rejected Windows IPv6 link-local")
	}
	row.Address.Addr = netip.MustParseAddr("fd00::1").As16()
	if automaticLinkLocal(&row) {
		t.Fatal("accepted configured IPv6")
	}
}
