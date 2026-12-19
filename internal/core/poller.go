// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 UncleJS

package core

import (
	"context"
	"errors"
	"fmt"
	"time"

	tea "github.com/charmbracelet/bubbletea"
)

// Poller is a Component that runs Fn on a fixed interval in a background Cmd
// and stores the result under Key. It never runs two collections at once,
// and RefreshMsg triggers an immediate collection without duplicating the
// tick chain (stale ticks are dropped by sequence number).
//
// A collection that overruns Timeout (because Fn ignores its ctx, e.g. a
// statfs on a dead FUSE mount) is reported at once as a timeout error, so
// the UI shows it. The poller then waits for that run to actually return
// before it starts another: collectors keep internal state (previous
// samples, cached connections) and are not safe for concurrent calls, so
// overlapping a new run with an abandoned one could corrupt them. The late
// result is discarded. If Fn never returns, its goroutine leaks and the
// poller stays stopped, showing the timeout error.
type Poller[T any] struct {
	Key     string
	Every   time.Duration // <= 0: collect once (and on RefreshMsg)
	Timeout time.Duration // per collection; default 10s
	Fn      func(ctx context.Context) (T, error)
	Store   *Store
	// OnResult, if set, runs in the update loop after the value is stored
	// (also after a timeout, with the zero value and the timeout error).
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
	key  string
	v    any
	err  error
	late bool // finished after its timeout was already reported
}

// pollTimeout reports a collection that overran its timeout; late delivers
// its result once Fn finally returns.
type pollTimeout struct {
	key  string
	err  error
	late <-chan pollResult
}

// ErrPollTimeout is wrapped by the error stored when a collection overruns
// its timeout without returning.
var ErrPollTimeout = errors.New("collection timed out")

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
		// Buffered: the goroutine can always deliver and exit, even when
		// nobody waits for a late result any more.
		done := make(chan pollResult, 1)
		go func() {
			defer cancel()
			v, err := fn(ctx)
			done <- pollResult{key: key, v: v, err: err}
		}()
		select {
		case r := <-done:
			return r
		case <-ctx.Done():
			// Prefer a result that raced with the deadline.
			select {
			case r := <-done:
				return r
			default:
			}
			return pollTimeout{key: key, err: fmt.Errorf("%s: %w after %s", key, ErrPollTimeout, timeout), late: done}
		}
	}
}

func (p *Poller[T]) next() tea.Cmd {
	if p.Every <= 0 {
		return nil
	}
	key, seq := p.Key, p.seq
	return tea.Tick(p.Every, func(time.Time) tea.Msg { return pollTick{key: key, seq: seq} })
}

// Update handles this poller's own tick/result messages and RefreshMsg.
func (p *Poller[T]) Update(msg tea.Msg) tea.Cmd {
	switch m := msg.(type) {
	case pollTick:
		if m.key != p.Key || m.seq != p.seq {
			return nil
		}
		return p.run()
	case pollTimeout:
		if m.key != p.Key {
			return nil
		}
		// Still in flight: no new run until the abandoned one returns.
		var zero T
		Put(p.Store, p.Key, zero, m.err)
		var cmds []tea.Cmd
		if p.OnResult != nil {
			cmds = append(cmds, p.OnResult(zero, m.err))
		}
		late := m.late
		cmds = append(cmds, func() tea.Msg {
			r := <-late
			r.late = true
			return r
		})
		return tea.Batch(cmds...)
	case pollResult:
		if m.key != p.Key {
			return nil
		}
		p.inflight = false
		if m.late {
			// The timeout was already reported; this value is stale.
			return p.next()
		}
		v, _ := m.v.(T)
		Put(p.Store, p.Key, v, m.err)
		var cmds []tea.Cmd
		if p.OnResult != nil {
			cmds = append(cmds, p.OnResult(v, m.err))
		}
		cmds = append(cmds, p.next())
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
