//go:build darwin && !ios

package mobile

// StartProxy enables only the loopback HTTP/SOCKS listener. The Mac host
// commits the system settings separately before publishing the snapshot.
func StartProxy(port int, home, request string) string {
	if port < 1024 || port > 65535 {
		return failed()
	}
	return start(-1, port, home, request, nil)
}
