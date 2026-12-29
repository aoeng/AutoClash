package core

import (
	"fmt"
	"os"
	"strings"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

func wintunInstance(instance string) bool {
	const prefix = "swd\\wintun\\"
	return len(instance) > len(prefix) && strings.EqualFold(instance[:len(prefix)], prefix)
}

func (a *adapterLease) ownsDevice(instance, config string) bool {
	if !wintunInstance(instance) || a.guid == (windows.GUID{}) {
		return false
	}
	id, err := windows.GUIDFromString(config)
	return err == nil && id == a.guid
}

// Match only the SWD Wintun device whose driver key identifies the exact
// interface returned by our creating handle. Never act on a friendly name.
func (a *adapterLease) findDevice(set windows.DevInfo) (*windows.DevInfoData, string) {
	for i := 0; ; i++ {
		d, err := set.EnumDeviceInfo(i)
		if err != nil {
			return nil, ""
		}
		instance, err := set.DeviceInstanceID(d)
		if err != nil || !wintunInstance(instance) {
			continue
		}
		h, err := set.OpenDevRegKey(d, windows.DICS_FLAG_GLOBAL, 0, windows.DIREG_DRV, registry.QUERY_VALUE)
		if err != nil {
			continue
		}
		key := registry.Key(h)
		config, _, err := key.GetStringValue("NetCfgInstanceId")
		key.Close()
		if err == nil && a.ownsDevice(instance, config) {
			return d, instance
		}
	}
}

func presentNetworkDevices() (windows.DevInfo, error) {
	// GUID_DEVCLASS_NET
	class, err := windows.GUIDFromString("{4d36e972-e325-11ce-bfc1-08002be10318}")
	if err != nil {
		return 0, err
	}
	return windows.SetupDiGetClassDevsEx(&class, "", 0, windows.DIGCF_PRESENT, 0, "")
}

// A disabled device can vanish from IP Helper before PnP removal. Check
// the original instance ID directly, since its driver key may be gone.
func deviceRemoved(instance string) bool {
	if !wintunInstance(instance) {
		return false
	}
	set, err := presentNetworkDevices()
	if err != nil {
		return false
	}
	defer set.Close()
	for i := 0; ; i++ {
		d, err := set.EnumDeviceInfo(i)
		if err != nil {
			return err == windows.ERROR_NO_MORE_ITEMS
		}
		id, err := set.DeviceInstanceID(d)
		if err != nil || strings.EqualFold(id, instance) {
			return false
		}
	}
}

// Closing a long-lived adapter directly can leave a stale IP Helper entry
// even when PnP has already removed the device. Disable it while we still
// own the creating handle, only on final teardown, never on parking.
// If any check fails, fall back to WintunCloseAdapter alone.
func (a *adapterLease) disableBeforeClose() string {
	if !a.reusable || a.guid == (windows.GUID{}) {
		return ""
	}
	set, err := presentNetworkDevices()
	if err != nil {
		return ""
	}
	defer set.Close()
	d, instance := a.findDevice(set)
	if d == nil || a.detached() != "" {
		fmt.Printf("timing idle skip=true nil=%t reason=%s\n", d == nil, a.detached())
		return instance
	}
	if os.Getenv("AUTOCLASH_VARIANT") == "idle_direct" {
		return instance
	}
	a.diagTable("prior")
	params := windows.PropChangeParams{
		ClassInstallHeader: *windows.MakeClassInstallHeader(windows.DIF_PROPERTYCHANGE),
		StateChange:        windows.DICS_DISABLE,
		Scope:              windows.DICS_FLAG_GLOBAL,
	}
	if os.Getenv("AUTOCLASH_VARIANT") == "idle_restart" {
		params.StateChange = windows.DICS_PROPCHANGE
	}
	err = set.SetClassInstallParams(d, &params.ClassInstallHeader, uint32(unsafe.Sizeof(params)))
	if err == nil {
		err = set.CallClassInstaller(windows.DIF_PROPERTYCHANGE, d)
	}
	flags := uint32(0)
	if o, _ := set.DeviceInstallParams(d); o != nil {
		flags = uint32(o.Flags)
	}
	fmt.Printf("timing idle disable=%t flags=%x\n", err == nil, flags)
	for i := 0; i < 1; i++ {
		var state, problem uint32
		err = windows.CM_Get_DevNode_Status(&state, &problem, d.DevInst, 0)
		a.diagTable("disabled")
		reason := a.checkInterface(false)
		fmt.Printf("timing idle iter=%d status=%x problem=%d ok=%t nic=%s\n", i, state, problem, err == nil, reason)
		if !strings.Contains(os.Getenv("AUTOCLASH_VARIANT"), "delay") {
			break
		}
		time.Sleep(200 * time.Millisecond)
	}
	return instance
}

func (a *adapterLease) diagTable(phase string) {
	row := windows.MibIfRow2{InterfaceLuid: a.luid}
	found := windows.GetIfEntry2Ex(0, &row) == nil
	if4 := windows.MibIpInterfaceRow{Family: windows.AF_INET, InterfaceLuid: a.luid}
	if6 := windows.MibIpInterfaceRow{Family: windows.AF_INET6, InterfaceLuid: a.luid}
	err4, err6 := windows.GetIpInterfaceEntry(&if4), windows.GetIpInterfaceEntry(&if6)
	fmt.Printf("timing idle absent4=%t absent6=%t\n", err4 == windows.ERROR_NOT_FOUND, err6 == windows.ERROR_NOT_FOUND)
	v4, v6 := err4 == nil, err6 == nil
	ips4, ips6, routes := 0, 0, 0
	var addrs *windows.MibUnicastIpAddressTable
	if windows.GetUnicastIpAddressTable(windows.AF_UNSPEC, &addrs) == nil {
		for _, x := range unsafe.Slice(&addrs.Table[0], addrs.NumEntries) {
			if x.InterfaceLuid != a.luid {
				continue
			}
			if x.Address.Family == windows.AF_INET {
				ips4++
			} else {
				ips6++
			}
		}
		windows.FreeMibTable(unsafe.Pointer(addrs))
	}
	var fw *windows.MibIpForwardTable2
	if windows.GetIpForwardTable2(windows.AF_UNSPEC, &fw) == nil {
		for _, x := range fw.Rows() {
			if x.InterfaceLuid == a.luid {
				routes++
			}
		}
		windows.FreeMibTable(unsafe.Pointer(fw))
	}
	fmt.Printf("timing idle phase=%s found=%t flags=%x admin=%d media=%d v4=%t v6=%t ips4=%d ips6=%d routes=%d\n", phase, found, row.InterfaceAndOperStatusFlags, row.AdminStatus, row.MediaConnectState, v4, v6, ips4, ips6, routes)
}
