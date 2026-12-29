package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"os"
	"slices"
	"time"

	"autoclash/apps/desktop/internal/core"
	"golang.org/x/sys/windows"
)

// The pipe ACL and server PID check authenticate the peer. This greeting is
// only for compatibility. Never send user data until it has been checked.
const serviceProtocol = 2
const serviceBuild = "2.13"

type serviceInfo struct {
	Status   string   `json:"status"`
	Version  string   `json:"version,omitempty"`
	Protocol int      `json:"protocol,omitempty"`
	Engine   string   `json:"engine,omitempty"`
	Features []string `json:"features,omitempty"`
}

func localServiceInfo() *serviceInfo {
	return &serviceInfo{Status: "ready", Version: serviceBuild, Protocol: serviceProtocol, Engine: core.WindowsEngineVersion,
		Features: []string{"groups", "rule_ack", "recovery", "delta", "source_tasks"}}
}

func readGreeting(input io.Reader) *serviceInfo {
	var first state
	if json.NewDecoder(io.LimitReader(input, 8192)).Decode(&first) != nil || first.State != "stopped" {
		return &serviceInfo{Status: "unavailable"}
	}
	remote := first.Service
	if remote == nil {
		return &serviceInfo{Status: "upgrade"}
	}
	expected := localServiceInfo()
	if remote.Protocol != expected.Protocol || remote.Engine != expected.Engine || remote.Version != expected.Version {
		remote.Status = "upgrade"
	}
	for _, feature := range expected.Features {
		if !slices.Contains(remote.Features, feature) {
			remote.Status = "upgrade"
		}
	}
	return remote
}

func serviceConnection() (net.Conn, *serviceInfo) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	conn, err := connectService(ctx)
	if err != nil {
		status := "unavailable"
		if errors.Is(err, windows.ERROR_SERVICE_DOES_NOT_EXIST) {
			status = "missing"
		}
		if errors.Is(err, errServiceStopped) {
			status = "stopped"
		}
		return nil, &serviceInfo{Status: status}
	}
	if conn.SetReadDeadline(time.Now().Add(3*time.Second)) != nil {
		conn.Close()
		return nil, &serviceInfo{Status: "unavailable"}
	}
	info := readGreeting(conn)
	if info.Status != "ready" || conn.SetReadDeadline(time.Time{}) != nil {
		conn.Close()
		if info.Status == "ready" {
			info.Status = "unavailable"
		}
		return nil, info
	}
	return conn, info
}

func reportService() {
	conn, info := serviceConnection()
	if conn != nil {
		conn.Close()
	}
	_ = json.NewEncoder(os.Stdout).Encode(info)
}

var errServiceStopped = errors.New("Windows AutoClash TUN service is stopped")
