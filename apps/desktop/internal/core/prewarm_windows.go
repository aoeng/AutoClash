package core

import (
	"context"
	"time"

	"golang.org/x/sys/windows"
)

// MaintainTunnelStandby lives exactly as long as the dedicated client pipe.
// There is no controller, engine, user configuration or routing in this path.
func MaintainTunnelStandby(ctx context.Context, binary string) {
	s, _ := ctx.Value(standbyKey{}).(*tunnelStandby)
	if s == nil || ctx.Err() != nil {
		return
	}
	s.mu.Lock()
	if s.closed || s.resident {
		s.mu.Unlock()
		return
	}
	s.resident, s.wasResident = true, true
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		s.resident = false
		s.drop()
	}()
	ticker := time.NewTicker(15 * time.Second)
	defer ticker.Stop()
	for {
		s.prepareIdle(ctx, binary, true)
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// PrepareTunnel overlaps Wintun creation with the connection's network and
// cached-node checks, including launches that race the UI's standby request.
// The caller must release an unclaimed preparation on every exit path.
func PrepareTunnel(ctx context.Context, binary string) func() {
	s, _ := ctx.Value(standbyKey{}).(*tunnelStandby)
	if s == nil || ctx.Err() != nil {
		return func() {}
	}
	done := make(chan *adapterLease, 1)
	go func() { done <- s.prepareIdle(ctx, binary, false) }()
	return func() {
		a := <-done
		if a == nil {
			return
		}
		s.mu.Lock()
		defer s.mu.Unlock()
		if !s.resident && s.idle == a && a.expires.IsZero() {
			s.drop()
		}
	}
}

func (s *tunnelStandby) prepareIdle(ctx context.Context, binary string, resident bool) *adapterLease {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed || s.active != nil || ctx.Err() != nil {
		return nil
	}
	if a := s.idle; a != nil {
		if !resident {
			return nil
		}
		if a.clean() == "" {
			s.stopExpiry()
			a.expires = time.Time{}
			return nil
		}
		if !s.drop() {
			return nil
		}
	}
	// Do not create a speculative adapter over another tunnel or when offline.
	network, _ := s.network()
	v4, _ := preferredInterfaces()
	if network == "" || v4 == 0 || resident && !physicalDefault(v4) {
		return nil
	}
	// Avoid repeatedly creating and destroying a device on machines that
	// cannot establish a clean baseline. Explicit requests can always retry.
	if resident && time.Now().Before(s.nextAttempt) {
		return nil
	}
	s.nextAttempt = time.Now().Add(5 * time.Minute)
	a, err := s.create(binary)
	if err != nil {
		return nil
	}
	if ctx.Err() != nil || !a.reusable || a.clean() != "" {
		a.remove()
		return nil
	}
	s.nextAttempt = time.Time{}
	s.idle = a
	return a
}

func physicalDefault(index uint32) bool {
	row := windows.MibIfRow2{InterfaceIndex: index}
	if windows.GetIfEntry2Ex(0, &row) != nil {
		return false
	}
	const propVirtual = 53
	return row.Type != propVirtual && row.Type != windows.IF_TYPE_TUNNEL && row.Type != windows.IF_TYPE_SOFTWARE_LOOPBACK
}
