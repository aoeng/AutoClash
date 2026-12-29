package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
	"time"

	"autoclash/apps/desktop/internal/storage"
)

type probeUpdate struct {
	Status  string `json:"status"`
	Latency int    `json:"latency_ms,omitempty"`
}

type measurement struct {
	sweepProgress
	Pending        int                     `json:"pending,omitempty"`
	Deferred       int                     `json:"deferred,omitempty"`
	InventoryDelta bool                    `json:"inventory_delta,omitempty"`
	Removed        []string                `json:"removed,omitempty"`
	Tests          map[string]probeUpdate  `json:"tests,omitempty"`
	Sources        map[string]sourceStatus `json:"source_status,omitempty"`
	Initialization bool                    `json:"initialization,omitempty"`
	HistorySaved   bool                    `json:"history_saved,omitempty"`
	Stage          string                  `json:"stage"`
	Completed      int64                   `json:"completed"`
	Total          int                     `json:"total"`
	Message        string                  `json:"message,omitempty"`
	Nodes          []measurementNode       `json:"nodes,omitempty"`
}

// Only timestamps and counts are forwarded to Flutter. Validators can contain
// a subscription URL, so never use sourceSchedule for the public report.
type sourceStatus struct {
	sourceQuality
	Updated time.Time `json:"updated"`
	Failed  time.Time `json:"failed"`
	Next    time.Time `json:"next"`
	Count   int       `json:"count"`
}

type measurementNode struct {
	ID          string              `json:"id,omitempty"`
	RetryAt     *time.Time          `json:"retry_at,omitempty"`
	History     []measurementSample `json:"history,omitempty"`
	Name        string              `json:"name"`
	Country     string              `json:"country,omitempty"`
	City        string              `json:"city,omitempty"`
	Protocol    string              `json:"protocol"`
	Sources     []string            `json:"sources"`
	At          time.Time           `json:"at"`
	Latency     int                 `json:"latency_ms"`
	Passed      bool                `json:"passed"`
	Failure     string              `json:"failure,omitempty"`
	Status      string              `json:"status,omitempty"`
	UDP         *udpMeasurement     `json:"udp,omitempty"`
	DownloadBPS *int64              `json:"download_bps,omitempty"`
	Groups      []string            `json:"groups"`
}

type measurementRecord struct {
	Version   int         `json:"version"`
	SourceKey string      `json:"source_key"`
	Result    measurement `json:"result"`
}

func runMeasurement() {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	output := json.NewEncoder(os.Stdout)
	commands := make(chan command)
	go readCommands(ctx, os.Stdin, commands, false)
	request, ok := <-commands
	if !ok {
		return
	}
	switch request.Action {
	case "initialize", "measurement_history", "idle_sync", "warmup":
	default:
		return
	}
	cache := userRecoveryBridge()
	if request.Action == "measurement_history" {
		result := measurement{Stage: "idle"}
		if cache.file.Path != "" {
			result = loadMeasurementHistory(cache.file, request.Sources)
		}
		_ = output.Encode(result)
		return
	}
	go func() {
		for next := range commands {
			if next.Action == "cancel" {
				break
			}
		}
		cancel()
	}()
	if cache.file.Path == "" {
		_ = output.Encode(measurement{Stage: "failed", Message: "无法打开 Windows 用户数据目录"})
		return
	}
	executable, err := os.Executable()
	if err != nil {
		_ = output.Encode(measurement{Stage: "failed", Message: "无法定位 Windows 助手"})
		return
	}
	binary := filepath.Join(filepath.Dir(executable), "mihomo.exe")
	var progressLock sync.Mutex
	var last measurement
	var inventory *measurement
	var lastUpdate time.Time
	emit := func(progress measurement) {
		progressLock.Lock()
		defer progressLock.Unlock()
		if progress.Sources == nil && progress.Tests == nil && progress.Stage == last.Stage &&
			(progress.Completed < last.Completed || progress.Completed != int64(progress.Total) && time.Since(lastUpdate) < 150*time.Millisecond) {
			return
		}
		frame := inventoryFrame(inventory, &progress)
		if progress.Sources != nil {
			inventory = &progress
		}
		last, lastUpdate = progress, time.Now()
		if output.Encode(frame) != nil {
			cancel()
		}
	}
	result := measureWhileStopped(ctx, request, binary, cache, emit)
	if ctx.Err() != nil {
		result = measurement{Stage: "canceled"}
	}
	_ = output.Encode(result)
}

func measureNodes(ctx context.Context, sources []source, binary string, cache storage.UserSecretFile, emit func(measurement)) measurement {
	return measureWhileStopped(ctx, command{Action: "initialize", Sources: sources}, binary, &recoveryBridge{file: cache}, emit)
}

const sampleHistoryLimit = 10

type measurementSample struct {
	At               time.Time `json:"at"`
	Passed           bool      `json:"passed"`
	Latency          int       `json:"latency_ms"`
	Failure          string    `json:"failure,omitempty"`
	ConfirmedFailure bool      `json:"confirmed_failure,omitempty"`
}

func appendSample(history []measurementSample, entry measurementSample) []measurementSample {
	// A canceled background job must never change the previous round's slice.
	return append([]measurementSample{entry}, history[:min(len(history), sampleHistoryLimit-1)]...)
}

func safeFailure(reason string) string {
	switch reason {
	case "", "timeout", "unsupported", "unreachable", "resolve", "https probe failed":
		return reason
	default:
		return "https probe failed"
	}
}

func saveUserMeasurement(cache storage.UserSecretFile, snapshot *recoverySnapshot, result measurement) measurement {
	result.HistorySaved = false
	data, err := json.Marshal(snapshot)
	defer clear(data)
	if err != nil || cache.Save(data) != nil {
		result.Message = "测速已完成，未能更新恢复缓存"
	}
	record, err := json.Marshal(measurementRecord{Version: 1, SourceKey: snapshot.SourceKey, Result: result})
	defer clear(record)
	if err != nil || measurementHistoryFile(cache).Save(record) != nil {
		if result.Message != "" {
			result.Message += "。"
		}
		result.Message += "本轮结果未能保存到历史"
	} else {
		result.HistorySaved = true
	}
	return result
}

func measurementHistoryFile(cache storage.UserSecretFile) storage.UserSecretFile {
	return storage.UserSecretFile{
		Path: filepath.Join(filepath.Dir(cache.Path), "initialization-results.dpapi"), MaxBytes: reportLimit,
	}
}

func loadMeasurementHistory(cache storage.UserSecretFile, sources []source) measurement {
	idle := measurement{Stage: "idle"}
	key := recoverySourceKey(sources)
	if key == "" || len(sources) == 0 {
		return idle
	}
	data, err := measurementHistoryFile(cache).Load()
	if err != nil {
		return idle
	}
	defer clear(data)
	var record measurementRecord
	if json.Unmarshal(data, &record) != nil || record.Version != 1 ||
		record.SourceKey != key || record.Result.Stage != "done" {
		return idle
	}
	record.Result.HistorySaved = true
	return record.Result
}
