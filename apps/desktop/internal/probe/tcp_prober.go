package probe

import (
	"context"
	"errors"
	"net"
	"strconv"
	"time"

	"autoclash/apps/desktop/internal/subscription"
)

// TCPProber measures basic TCP reachability to a node's advertised
// server:port. It is a lightweight bootstrap gate, not the through-proxy HTTPS
// latency the Mihomo adapter will provide.
type TCPProber struct {
	DialTimeout time.Duration
}

func (p TCPProber) Probe(ctx context.Context, node subscription.Node) Outcome {
	timeout := p.DialTimeout
	if timeout <= 0 {
		timeout = 4 * time.Second
	}
	dialer := net.Dialer{Timeout: timeout}
	start := time.Now()
	connection, err := dialer.DialContext(
		ctx,
		"tcp",
		net.JoinHostPort(node.Server, strconv.Itoa(node.Port)),
	)
	if err != nil {
		return Outcome{Err: classifyDialError(err)}
	}
	_ = connection.Close()
	return Outcome{Succeeded: true, LatencyMillis: int(time.Since(start).Milliseconds())}
}

func classifyDialError(err error) string {
	if errors.Is(err, context.DeadlineExceeded) || isTimeout(err) {
		return "timeout"
	}
	return "dial failed"
}

func isTimeout(err error) bool {
	type timeout interface{ Timeout() bool }
	value, ok := err.(timeout)
	return ok && value.Timeout()
}
