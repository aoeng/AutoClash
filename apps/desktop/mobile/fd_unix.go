//go:build linux || darwin

package mobile

import (
	"golang.org/x/sys/unix"
	"math"
)

// The native host closes its handle immediately after Start. sing-tun takes
// ownership of the duplicate and closes it when the listener is released.
func borrow(fd int64) (int, error) {
	if fd < 0 || fd > math.MaxInt32 {
		return -1, unix.EBADF
	}
	copyFD, err := unix.FcntlInt(uintptr(fd), unix.F_DUPFD_CLOEXEC, 3)
	if err != nil {
		return -1, err
	}
	if err = unix.SetNonblock(copyFD, true); err != nil {
		unix.Close(copyFD)
		return -1, err
	}
	return copyFD, nil
}
