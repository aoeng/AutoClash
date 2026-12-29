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

func TestTeardownRequiresCreatedWintunIdentity(t *testing.T) {
	const config = "{12345678-9abc-4321-8877-001122334455}"
	id, err := windows.GUIDFromString(config)
	if err != nil {
		t.Fatal(err)
	}
	a := &adapterLease{guid: id}
	const instance = "SWD\\Wintun\\device"
	if !a.ownsDevice(instance, "{12345678-9ABC-4321-8877-001122334455}") {
		t.Fatal("rejected owned Wintun")
	}
	for _, pair := range [][2]string{
		{"SWD\\Other\\device", config},
		{"SWD\\Wintun2\\device", config},
		{"SWD\\Wintun\\", config},
		{instance, "{12345678-9abc-4321-8877-001122334456}"},
		{instance, ""},
	} {
		if a.ownsDevice(pair[0], pair[1]) {
			t.Fatal("accepted foreign or unidentified device")
		}
	}
	if (&adapterLease{}).ownsDevice(instance, "{00000000-0000-0000-0000-000000000000}") {
		t.Fatal("accepted empty identity")
	}
}
