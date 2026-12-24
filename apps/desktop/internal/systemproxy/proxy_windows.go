// Package systemproxy applies and restores the current user's Windows LAN proxy.
package systemproxy

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	perConnectionOption = 75
	settingsChanged     = 39
	refresh             = 37
	proxyFlags          = 1
	proxyServer         = 2
	proxyBypass         = 3
	directAndProxy      = 3
)

var (
	queryOption = windows.NewLazySystemDLL("wininet.dll").NewProc("InternetQueryOptionW")
	setOption   = windows.NewLazySystemDLL("wininet.dll").NewProc("InternetSetOptionW")
	globalFree  = windows.NewLazySystemDLL("kernel32.dll").NewProc("GlobalFree")
)

// These layouts mirror INTERNET_PER_CONN_OPTIONW and its option list.
type option struct {
	kind  uint32
	value uintptr
}

type optionList struct {
	size       uint32
	connection *uint16
	count      uint32
	failed     uint32
	options    *option
}

type settings struct {
	Flags  uint32
	Server string
	Bypass string
}

func listOf(options []option) optionList {
	return optionList{size: uint32(unsafe.Sizeof(optionList{})), count: uint32(len(options)), options: &options[0]}
}

func read() (settings, error) {
	options := []option{{kind: proxyFlags}, {kind: proxyServer}, {kind: proxyBypass}}
	list := listOf(options)
	size := list.size
	ok, _, err := queryOption.Call(0, perConnectionOption, uintptr(unsafe.Pointer(&list)), uintptr(unsafe.Pointer(&size)))
	runtime.KeepAlive(options)
	defer globalFree.Call(options[1].value)
	defer globalFree.Call(options[2].value)
	if ok == 0 {
		return settings{}, err
	}
	return settings{
		Flags:  uint32(options[0].value),
		Server: windows.UTF16PtrToString(*(**uint16)(unsafe.Pointer(&options[1].value))),
		Bypass: windows.UTF16PtrToString(*(**uint16)(unsafe.Pointer(&options[2].value))),
	}, nil
}

func write(value settings) error {
	server, err := windows.UTF16PtrFromString(value.Server)
	if err != nil {
		return err
	}
	bypass, err := windows.UTF16PtrFromString(value.Bypass)
	if err != nil {
		return err
	}
	options := []option{
		{kind: proxyFlags, value: uintptr(value.Flags)},
		{kind: proxyServer, value: uintptr(unsafe.Pointer(server))},
		{kind: proxyBypass, value: uintptr(unsafe.Pointer(bypass))},
	}
	list := listOf(options)
	ok, _, err := setOption.Call(0, perConnectionOption, uintptr(unsafe.Pointer(&list)), uintptr(list.size))
	runtime.KeepAlive(options)
	runtime.KeepAlive(server)
	runtime.KeepAlive(bypass)
	if ok == 0 {
		return err
	}
	for _, notice := range []uintptr{settingsChanged, refresh} {
		setOption.Call(0, notice, 0, 0)
	}
	return nil
}

// Lock excludes another AutoClash session for the same user. The OS releases it
// if the helper stops unexpectedly.
func Lock(directory string) (windows.Handle, error) {
	path, err := windows.UTF16PtrFromString(filepath.Join(directory, "system-proxy.lock"))
	if err != nil {
		return 0, err
	}
	return windows.CreateFile(path, windows.GENERIC_READ|windows.GENERIC_WRITE, 0,
		nil, windows.OPEN_ALWAYS, windows.FILE_ATTRIBUTE_NORMAL, 0)
}

type journal struct {
	Original settings
	Applied  settings
}

// Activate records the prior state before changing anything. The caller owns
// the lock and must call Recover before releasing it.
func Activate(directory, server string) error {
	original, err := read()
	if err != nil {
		return err
	}
	state := journal{Original: original, Applied: settings{
		Flags: directAndProxy, Server: server, Bypass: "<local>",
	}}
	data, err := json.Marshal(state)
	if err != nil {
		return err
	}
	file, err := os.CreateTemp(directory, "proxy-*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	_, writeErr := file.Write(data)
	err = errors.Join(writeErr, file.Sync(), file.Close())
	if err != nil {
		return err
	}
	if err := os.Rename(file.Name(), journalPath(directory)); err != nil {
		return err
	}
	if err := write(state.Applied); err != nil {
		return err
	}
	current, err := read()
	if err != nil {
		return err
	}
	if current.Server != server || current.Flags&15 != directAndProxy {
		return errors.New("Windows did not apply the system proxy")
	}
	return nil
}

// Recover restores only a proxy still pointing to the address AutoClash set.
func Recover(directory string) error {
	path := journalPath(directory)
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	var state journal
	if err := json.Unmarshal(data, &state); err != nil {
		return err
	}
	current, err := read()
	if err != nil {
		return err
	}
	if current.Server == state.Applied.Server {
		if err := write(state.Original); err != nil {
			return err
		}
	}
	return os.Remove(path)
}

func journalPath(directory string) string {
	return filepath.Join(directory, "system-proxy-recovery.json")
}
