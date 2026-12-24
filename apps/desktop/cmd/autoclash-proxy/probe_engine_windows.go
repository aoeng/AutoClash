package main

import (
	"context"
	"os"
	"sync"
	"time"

	"autoclash/apps/desktop/internal/core"
)

// One idle, probe-only process per adaptive session. Active jobs have sole
// ownership of their process including the selector used for UDP/downloads.
type probeEngine struct {
	process   *core.Process
	directory string
}

func (e *probeEngine) close() {
	if e == nil {
		return
	}
	e.process.Close()
	_ = os.RemoveAll(e.directory)
}

type probePool struct {
	mu         sync.Mutex
	generation uint64
	idle       *probeEngine
	timer      *time.Timer
}

const probeIdleLimit = 35 * time.Second

func (p *probePool) take() (*probeEngine, uint64) {
	if p == nil {
		return nil, 0
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.timer != nil {
		p.timer.Stop()
		p.timer = nil
	}
	engine := p.idle
	p.idle = nil
	return engine, p.generation
}

func (p *probePool) reset() {
	p.mu.Lock()
	p.generation++
	engine := p.idle
	p.idle = nil
	if p.timer != nil {
		p.timer.Stop()
		p.timer = nil
	}
	p.mu.Unlock()
	engine.close()
}

func (p *probePool) release(engine *probeEngine, generation uint64, reusable bool) {
	if p == nil || !reusable {
		engine.close()
		return
	}
	p.mu.Lock()
	if generation != p.generation || p.idle != nil {
		p.mu.Unlock()
		engine.close()
		return
	}
	p.idle = engine
	// Each lease gets its own generation. Even a timeout callback already
	// queued when take stops the timer cannot close a newly leased process.
	p.generation++
	token := p.generation
	p.timer = time.AfterFunc(probeIdleLimit, func() {
		p.mu.Lock()
		if p.generation != token || p.idle != engine {
			p.mu.Unlock()
			return
		}
		p.idle, p.timer = nil, nil
		p.mu.Unlock()
		engine.close()
	})
	p.mu.Unlock()
}

func (p *probePool) acquire(ctx context.Context, binary string, path *physicalPath, outbounds []core.Outbound) (*probeEngine, uint64, error) {
	if err := ctx.Err(); err != nil {
		return nil, 0, err
	}
	engine, token := p.take()
	if engine != nil {
		reload, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
		err := engine.process.ReloadProbe(reload, outbounds)
		cancel()
		if err == nil && ctx.Err() == nil {
			return engine, token, nil
		}
		engine.close()
	}
	if ctx.Err() != nil {
		return nil, 0, ctx.Err()
	}
	directory, err := os.MkdirTemp("", "autoclash-background-*")
	if err != nil {
		return nil, 0, err
	}
	process, err := core.Launch(ctx, binary, directory, core.Config{
		ProbeOnly: true, SelectorName: groupName, InterfaceName: path.name, Outbounds: outbounds,
		DefaultNameservers: path.dns,
	})
	if err != nil {
		_ = os.RemoveAll(directory)
		return nil, 0, err
	}
	return &probeEngine{process: process, directory: directory}, token, nil
}
