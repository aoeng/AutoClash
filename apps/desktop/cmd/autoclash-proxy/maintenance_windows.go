package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"time"

	"autoclash/apps/desktop/internal/release"
	"golang.org/x/sys/windows"
)

// Release builds inject these four values. A source build has no remote.
var appVersion = "0.1.0"
var appBuild = "1"
var updateFeed string
var updatePublicKey string

type maintenanceRequest struct {
	Action   string          `json:"action"`
	Password string          `json:"password"`
	Data     json.RawMessage `json:"data"`
	Archive  []byte          `json:"archive"`
	Ticket   []byte          `json:"ticket"`
}
type maintenanceReply struct {
	Status     string          `json:"status"`
	Version    string          `json:"version,omitempty"`
	Build      int             `json:"build,omitempty"`
	Configured bool            `json:"configured,omitempty"`
	Data       json.RawMessage `json:"data,omitempty"`
	Archive    []byte          `json:"archive,omitempty"`
	Ticket     []byte          `json:"ticket,omitempty"`
}

func runMaintenance(input io.Reader, output io.Writer) {
	encoder := json.NewEncoder(output)
	reply := maintenanceReply{Status: "error"}
	var req maintenanceRequest
	raw, err := io.ReadAll(io.LimitReader(input, 1<<20))
	defer clear(raw)
	if err != nil || len(raw) >= 1<<20 || strictJSON(raw, &req) != nil {
		_ = encoder.Encode(reply)
		return
	}
	key, _ := base64.StdEncoding.DecodeString(updatePublicKey)
	build, _ := strconv.Atoi(appBuild)
	channel := release.Channel{URL: updateFeed, Key: key, Build: build}
	dir := filepath.Join(os.Getenv("LOCALAPPDATA"), "AutoClash", "updates")
	switch req.Action {
	case "export":
		if data, err := exportBackup(req.Password, req.Data); err == nil {
			reply.Status, reply.Archive = "ok", data
		}
	case "import":
		if data, err := importBackup(req.Password, req.Archive); err == nil {
			reply.Status, reply.Data = "ok", data
		}
	case "info":
		reply = maintenanceReply{Status: "ok", Version: appVersion, Build: build, Configured: channel.Configured()}
	case "check", "download":
		if !channel.Configured() || !filepath.IsAbs(dir) {
			reply.Status = "disabled"
			break
		}
		ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
		defer cancel()
		var m release.Manifest
		ticket := req.Ticket
		if req.Action == "check" {
			check, stop := context.WithTimeout(ctx, 15*time.Second)
			m, ticket, err = channel.Check(check)
			stop()
		} else {
			m, err = channel.Stage(ctx, dir, ticket)
		}
		if err != nil {
			reply.Status = "network"
			if errors.Is(err, release.ErrNoManifest) {
				reply.Status = "unpublished"
			} else if errors.Is(err, release.ErrInvalid) {
				reply.Status = "invalid"
			}
			break
		}
		reply.Version, reply.Build = m.Version, m.Build
		if m.Build <= build {
			reply.Status = "current"
			break
		}
		reply.Status, reply.Ticket = "available", ticket
		if req.Action == "download" {
			reply.Status = "ready"
		}
	case "install":
		if channel.Configured() && filepath.IsAbs(dir) && launchAfterExit(encoder, channel, dir, req.Ticket) {
			return
		}
		reply.Status = "invalid"
	}
	_ = encoder.Encode(reply)
}

// Keep the verified file locked against changes until the installer process
// has opened it. The parent exits only after its tunnel has stopped.
func launchAfterExit(encoder *json.Encoder, c release.Channel, dir string, ticket []byte) bool {
	m, err := release.Verify(ticket, c.Key, time.Now())
	if err != nil || m.Build <= c.Build {
		return false
	}
	parent, err := windows.OpenProcess(windows.SYNCHRONIZE, false, uint32(os.Getppid()))
	if err != nil {
		return false
	}
	defer windows.CloseHandle(parent)
	file := filepath.Join(dir, m.Name())
	name, err := windows.UTF16PtrFromString(file)
	if err != nil {
		return false
	}
	handle, err := windows.CreateFile(name, windows.GENERIC_READ, windows.FILE_SHARE_READ, nil, windows.OPEN_EXISTING, windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if err != nil {
		return false
	}
	f := os.NewFile(uintptr(handle), file)
	defer f.Close()
	if !m.Matches(f) {
		return false
	}
	if encoder.Encode(maintenanceReply{Status: "installing"}) != nil {
		return true
	}
	status, err := windows.WaitForSingleObject(parent, 120000)
	if err != nil || status != windows.WAIT_OBJECT_0 {
		return true
	}
	cmd := exec.Command(file, "/SILENT", "/NORESTART", "/SUPPRESSMSGBOXES", "/NOCLOSEAPPLICATIONS")
	cmd.Dir = dir
	if cmd.Start() == nil {
		_ = cmd.Process.Release()
	}
	return true
}
