// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 UncleJS

package core

import (
	"context"
	"time"

	tea "github.com/charmbracelet/bubbletea"
)

// Poller is a Component that runs Fn on a fixed interval in a background Cmd
// and stores the result under Key. It never runs two collections at once,
// and RefreshMsg triggers an immediate collection without duplicating the
// tick chain (stale ticks are dropped by sequence number).
type Poller[T any] struct {
	Key     string
	Every   time.Duration // <= 0: collect once (and on RefreshMsg)
	Timeout time.Duration // per collection; default 10s
	Fn      func(ctx context.Context) (T, error)
	Store   *Store
	// OnResult, if set, runs in the update loop after the value is stored.
	OnResult func(v T, err error) tea.Cmd
	// NoRefresh makes the poller ignore RefreshMsg (for expensive work).
	NoRefresh bool

	seq      int
	inflight bool
}

type pollTick struct {
	key string
	seq int
}

type pollResult struct {
	key string
	v   any
	err error
}

// Init starts the first collection.
func (p *Poller[T]) Init() tea.Cmd { return p.run() }

// Trigger collects now (no-op if a collection is in flight).
func (p *Poller[T]) Trigger() tea.Cmd {
	p.seq++
	return p.run()
}

func (p *Poller[T]) run() tea.Cmd {
	if p.inflight {
		return nil
	}
	p.inflight = true
	key, fn, timeout := p.Key, p.Fn, p.Timeout
	if timeout <= 0 {
		timeout = 10 * time.Second
	}
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), timeout)
		defer cancel()
		v, err := fn(ctx)
		return pollResult{key: key, v: v, err: err}
	}
}

// Update handles this poller's own tick/result messages and RefreshMsg.
func (p *Poller[T]) Update(msg tea.Msg) tea.Cmd {
	switch m := msg.(type) {
	case pollTick:
		if m.key != p.Key || m.seq != p.seq {
			return nil
		}
		return p.run()
	case pollResult:
		if m.key != p.Key {
			return nil
		}
		p.inflight = false
		v, _ := m.v.(T)
		Put(p.Store, p.Key, v, m.err)
		var cmds []tea.Cmd
		if p.OnResult != nil {
			cmds = append(cmds, p.OnResult(v, m.err))
		}
		if p.Every > 0 {
			key, seq := p.Key, p.seq
			cmds = append(cmds, tea.Tick(p.Every, func(time.Time) tea.Msg { return pollTick{key: key, seq: seq} }))
		}
		return tea.Batch(cmds...)
	case RefreshMsg:
		if p.NoRefresh {
			return nil
		}
		return p.Trigger()
	}
	return nil
}

// Seconds converts a config value to a duration.
func Seconds(n int) time.Duration { return time.Duration(n) * time.Second }
