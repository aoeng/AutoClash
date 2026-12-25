//go:build ((linux && !android) || (darwin && !ios)) && with_gvisor

package mobile

import (
	"encoding/binary"
	"encoding/json"
	"net/netip"
	"runtime"
	"testing"

	"autoclash/apps/desktop/internal/portable"
	"github.com/metacubex/mihomo/listener"
	"golang.org/x/sys/unix"
)

// Feed synthetic dual-stack DNS requests through a datagram pair, without creating
// a system TUN or installing routes. The local fake-IP handler must answer it.
func TestPacketEngineRestart(t *testing.T) {
	home := t.TempDir()
	for range 2 {
		func() {
			pair, err := unix.Socketpair(unix.AF_UNIX, unix.SOCK_DGRAM, 0)
			if err != nil {
				t.Fatal(err)
			}
			defer unix.Close(pair[0])
			var protector Protector = testProtector(false)
			if runtime.GOOS == "darwin" {
				protector = nil
			}
			raw := Start(int64(pair[1]), home, `{"action":"start","rules":[{"domain":"example.org","kind":"subtree"}]}`, protector)
			unix.Close(pair[1])
			defer Stop()
			var state portable.State
			if json.Unmarshal([]byte(raw), &state) != nil || state.State != "direct" || !state.Tunnel {
				t.Fatal("no listener")
			}
			fd := listener.GetTunConf().FileDescriptor
			sendQuery(t, pair[0], false)
			Command(`{"action":"rules","rules":[]}`)
			sendQuery(t, pair[0], true)
			Stop()
			if listener.GetTunConf().Enable || activeNetwork.Load() != nil {
				t.Fatal("listener still enabled")
			}
			if _, err := unix.FcntlInt(uintptr(fd), unix.F_GETFD, 0); err != unix.EBADF {
				t.Fatal("listener did not close its fd")
			}
		}()
	}
}

func checksum(data []byte) uint16 {
	var sum uint32
	for len(data) >= 2 {
		sum += uint32(binary.BigEndian.Uint16(data))
		data = data[2:]
	}
	if len(data) > 0 {
		sum += uint32(data[0]) << 8
	}
	for sum > 65535 {
		sum = (sum >> 16) + (sum & 65535)
	}
	return ^uint16(sum)
}

func sendQuery(t *testing.T, fd int, ipv6 bool) {
	t.Helper()
	udp := []byte{
		0xc0, 1, 0, 53, 0, 0, 0, 0,
		0x12, 0x34, 1, 0, 0, 1, 0, 0, 0, 0, 0, 0,
		7, 'e', 'x', 'a', 'm', 'p', 'l', 'e', 3, 'o', 'r', 'g', 0, 0, 1, 0, 1,
	}
	binary.BigEndian.PutUint16(udp[4:], uint16(len(udp)))
	header := []byte{0x45, 0, 0, 0, 0, 1, 0, 0, 64, 17, 0, 0, 172, 19, 0, 1, 172, 19, 0, 2}
	protocol := 9
	if ipv6 {
		protocol = 6
		header = make([]byte, 40)
		header[0], header[6], header[7] = 0x60, 17, 64
		binary.BigEndian.PutUint16(header[4:], uint16(len(udp)))
		copy(header[8:], netip.MustParseAddr("fdfe:dcba:9876::1").AsSlice())
		copy(header[24:], netip.MustParseAddr("fdfe:dcba:9876::2").AsSlice())
		pseudo := make([]byte, 40)
		copy(pseudo, header[8:])
		binary.BigEndian.PutUint32(pseudo[32:], uint32(len(udp)))
		pseudo[39] = 17
		binary.BigEndian.PutUint16(udp[6:], checksum(append(pseudo, udp...)))
	} else {
		binary.BigEndian.PutUint16(header[2:], uint16(len(header)+len(udp)))
		binary.BigEndian.PutUint16(header[10:], checksum(header))
	}
	packet := append(header, udp...)
	family := uint32(unix.AF_INET)
	if ipv6 {
		family = unix.AF_INET6
	}
	if runtime.GOOS == "darwin" {
		// PacketTunnelProvider sends a big-endian address family before each IP datagram.
		packet = append(binary.BigEndian.AppendUint32(nil, family), packet...)
	}
	if _, err := unix.Write(fd, packet); err != nil {
		t.Fatal(err)
	}
	n, err := unix.Poll([]unix.PollFd{{Fd: int32(fd), Events: unix.POLLIN}}, 5000)
	if err != nil || n != 1 {
		t.Fatal("DNS packet timed out")
	}
	var storage [1504]byte
	reply := storage[:]
	n, err = unix.Read(fd, reply)
	if runtime.GOOS == "darwin" {
		if err != nil || n < 4 || binary.BigEndian.Uint32(reply[:4]) != family {
			t.Fatal("incorrect Darwin address family")
		}
		reply, n = reply[4:], n-4
	}
	payload := reply[len(header):]
	if err != nil || n < len(header)+28 || reply[0]>>4 != header[0]>>4 || reply[protocol] != 17 || binary.BigEndian.Uint16(payload) != 53 ||
		binary.BigEndian.Uint16(payload[8:]) != 0x1234 || payload[10]&0x80 == 0 || binary.BigEndian.Uint16(payload[14:]) != 1 {
		t.Fatal("invalid DNS response")
	}
	address := netip.AddrFrom4([4]byte(reply[n-4 : n]))
	if !netip.MustParsePrefix("198.18.0.0/16").Contains(address) {
		t.Fatal("not a fake-IP answer")
	}
}
