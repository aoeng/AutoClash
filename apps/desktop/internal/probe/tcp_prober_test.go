package probe

import (
	"context"
	"net"
	"testing"
	"time"

	"autoclash/apps/desktop/internal/subscription"
)

func TestTCPProberMeasuresReachableServer(t *testing.T) {
	t.Parallel()

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	go acceptAndClose(listener)

	port := listener.Addr().(*net.TCPAddr).Port
	outcome := (TCPProber{DialTimeout: time.Second}).Probe(
		context.Background(),
		subscription.Node{Server: "127.0.0.1", Port: port},
	)
	if !outcome.Succeeded || outcome.LatencyMillis < 0 {
		t.Fatalf("outcome = %#v, want success", outcome)
	}
}

func TestTCPProberReportsDialFailure(t *testing.T) {
	t.Parallel()

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := listener.Addr().(*net.TCPAddr).Port
	_ = listener.Close()

	outcome := (TCPProber{DialTimeout: time.Second}).Probe(
		context.Background(),
		subscription.Node{Server: "127.0.0.1", Port: port},
	)
	if outcome.Succeeded || outcome.Err != "dial failed" {
		t.Fatalf("outcome = %#v, want dial failure", outcome)
	}
}

func acceptAndClose(listener net.Listener) {
	for {
		connection, err := listener.Accept()
		if err != nil {
			return
		}
		_ = connection.Close()
	}
}
