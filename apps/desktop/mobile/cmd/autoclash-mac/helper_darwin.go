//go:build darwin && !ios

package main

import (
	"context"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"golang.org/x/sys/unix"
)

// Injected at packaging time after signing the standalone network helper.
var helperSHA string

var errNetwork = errors.New("network helper unavailable")
var errConflict = errors.New("network already managed")
var errChanged = errors.New("uplink changed")
var errAuth = errors.New("authorization failed")

type physical int

func (index physical) Protect(fd int64) bool {
	address, err := unix.Getsockname(int(fd))
	if err != nil || index <= 0 {
		return false
	}
	switch address.(type) {
	case *unix.SockaddrInet4:
		return unix.SetsockoptInt(int(fd), unix.IPPROTO_IP, unix.IP_BOUND_IF, int(index)) == nil
	case *unix.SockaddrInet6:
		return unix.SetsockoptInt(int(fd), unix.IPPROTO_IPV6, unix.IPV6_BOUND_IF, int(index)) == nil
	}
	return false
}

type helper struct {
	conn *net.UnixConn
}

func (h *helper) close() {
	if h.conn != nil {
		h.conn.Close()
		h.conn = nil
	}
}

func (h *helper) call(op byte, port int) (int, physical, error) {
	bad := func() (int, physical, error) {
		h.close()
		return -1, 0, errNetwork
	}
	if h.conn == nil {
		return bad()
	}
	h.conn.SetDeadline(time.Now().Add(7 * time.Second))
	if n, err := h.conn.Write([]byte{op, byte(port >> 8), byte(port)}); n != 3 || err != nil {
		return bad()
	}
	var reply [5]byte
	rights := make([]byte, unix.CmsgSpace(4))
	n, olen, flags, _, err := h.conn.ReadMsgUnix(reply[:], rights)
	if err != nil || n < 1 || flags&unix.MSG_CTRUNC != 0 {
		return bad()
	}
	if _, err := io.ReadFull(h.conn, reply[n:]); err != nil {
		return bad()
	}
	switch reply[0] {
	case 'B':
		return -1, 0, errConflict
	case 'N':
		return -1, 0, errChanged
	case 'Y':
	default:
		return bad()
	}
	index := physical(binary.BigEndian.Uint32(reply[1:]))
	if op != 'T' {
		return -1, index, nil
	}
	control, err := unix.ParseSocketControlMessage(rights[:olen])
	if err != nil || len(control) != 1 {
		return bad()
	}
	fds, err := unix.ParseUnixRights(&control[0])
	if err != nil || len(fds) != 1 {
		return bad()
	}
	unix.CloseOnExec(fds[0])
	return fds[0], index, nil
}

func quote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", "'\\''") + "'"
}

// Copy into a private, root-owned staging directory BEFORE checking the digest.
// A writable app bundle must not let a replaced helper run with admin rights.
func privilegedCommand(binary, socket, digest string) (string, error) {
	if decoded, err := hex.DecodeString(digest); err != nil || len(decoded) != 32 || os.Geteuid() == 0 {
		return "", errAuth
	}
	return `set -eu
umask 077
d=$(/usr/bin/mktemp -d /private/var/run/autoclash.XXXXXXXX)
trap '/bin/rm -f "$d/net"; /bin/rmdir "$d"' EXIT
/bin/cp -X ` + quote(binary) + ` "$d/net"
/bin/chmod 500 "$d/net"
actual=$(/usr/bin/shasum -a 256 "$d/net")
test "${actual%% *}" = ` + quote(digest) + `
"$d/net" ` + quote(socket) + " " + strconv.Itoa(os.Geteuid()) + " " + strconv.Itoa(os.Getpid()), nil
}

func authorize(script string) *exec.Cmd {
	const prompt = `on run a
do shell script (item 1 of a) with prompt "AutoClash 需要管理当前会话的系统代理或 TUN，退出后自动恢复。" with administrator privileges
end run`
	return exec.Command("/usr/bin/osascript", "-e", prompt, script)
}

func (h *helper) connect(ctx context.Context, launcher func(string) *exec.Cmd, binary, digest string) error {
	if h.conn != nil {
		if _, _, err := h.call('S', 0); err == nil {
			return nil
		}
	}
	dir, err := os.MkdirTemp("/private/tmp", "autoclash-")
	if err != nil {
		return errAuth
	}
	defer os.Remove(dir)
	path := filepath.Join(dir, "session")
	server, err := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
	if err != nil {
		return errAuth
	}
	defer server.Close()
	script, err := privilegedCommand(binary, path, digest)
	if err != nil {
		return err
	}
	cmd := launcher(script)
	if cmd.Start() != nil {
		return errAuth
	}
	go func() {
		_ = cmd.Wait()
		server.Close()
	}()
	cancel := context.AfterFunc(ctx, func() {
		server.Close()
		_ = cmd.Process.Kill()
	})
	defer cancel()
	server.SetDeadline(time.Now().Add(75 * time.Second))
	conn, err := server.AcceptUnix()
	if err != nil {
		_ = cmd.Process.Kill()
		return errAuth
	}
	raw, err := conn.SyscallConn()
	var root bool
	if err == nil {
		err = raw.Control(func(fd uintptr) {
			cred, e := unix.GetsockoptXucred(int(fd), unix.SOL_LOCAL, unix.LOCAL_PEERCRED)
			root = e == nil && cred.Uid == 0
		})
	}
	if err != nil || !root || ctx.Err() != nil {
		conn.Close()
		return errAuth
	}
	h.conn = conn
	return nil
}
