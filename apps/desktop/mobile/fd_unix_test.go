//go:build linux || darwin

package mobile

import (
	"golang.org/x/sys/unix"
	"testing"
)

func TestBorrowKeepsDescriptorAlive(t *testing.T) {
	pair, err := unix.Socketpair(unix.AF_UNIX, unix.SOCK_DGRAM, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer unix.Close(pair[0])
	fd, err := borrow(int64(pair[1]))
	unix.Close(pair[1])
	if err != nil {
		t.Fatal(err)
	}
	defer unix.Close(fd)
	if _, err = unix.Write(pair[0], []byte{42}); err != nil {
		t.Fatal(err)
	}
	var b [1]byte
	if _, err = unix.Read(fd, b[:]); err != nil || b[0] != 42 {
		t.Fatal("borrowed descriptor no longer usable")
	}
}
