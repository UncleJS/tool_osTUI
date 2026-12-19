// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 UncleJS

package core

import (
	"context"
	"errors"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
)

func TestStoreKeepsValueOnError(t *testing.T) {
	s := NewStore()
	Put(s, "k", 5, nil)
	Put(s, "k", 0, errors.New("boom"))
	it, ok := Get[int](s, "k")
	if !ok || it.Value != 5 || it.Err == nil {
		t.Fatalf("got %+v ok=%v", it, ok)
	}
	if _, ok := Get[string](s, "k"); ok {
		t.Fatal("wrong type must not match")
	}
}

func TestPollerStoresAndDropsStaleTicks(t *testing.T) {
	s := NewStore()
	n := 0
	p := &Poller[int]{Key: "p", Every: time.Hour, Store: s, Fn: func(context.Context) (int, error) { n++; return n, nil }}

	msg := p.Init()()
	p.Update(msg)
	if it, _ := Get[int](s, "p"); it.Value != 1 {
		t.Fatalf("first value = %d", it.Value)
	}
	// Refresh bumps the sequence: the tick scheduled by the first result is stale.
	refresh := p.Update(RefreshMsg{})
	if cmd := p.Update(pollTick{key: "p", seq: 0}); cmd != nil {
		t.Fatal("stale tick should be ignored")
	}
	p.Update(refresh())
	if it, _ := Get[int](s, "p"); it.Value != 2 {
		t.Fatalf("after refresh = %d", it.Value)
	}
	// While in flight a second trigger is a no-op.
	p.Trigger()
	if p.Trigger() != nil {
		t.Fatal("expected no-op while in flight")
	}
}

// runCmd executes cmd, flattening batches, and returns the messages.
func runCmd(cmd tea.Cmd) []tea.Msg {
	if cmd == nil {
		return nil
	}
	msg := cmd()
	if b, ok := msg.(tea.BatchMsg); ok {
		var out []tea.Msg
		for _, c := range b {
			out = append(out, runCmd(c)...)
		}
		return out
	}
	return []tea.Msg{msg}
}

func TestPollerTimeoutWithCtxIgnoringFn(t *testing.T) {
	s := NewStore()
	release := make(chan struct{})
	calls := 0
	p := &Poller[int]{Key: "p", Every: time.Hour, Timeout: 20 * time.Millisecond, Store: s,
		Fn: func(context.Context) (int, error) {
			calls++
			if calls == 1 {
				<-release // ignores ctx, like statfs on a dead mount
				return 99, nil
			}
			return calls, nil
		}}

	msg := p.Init()()
	to, ok := msg.(pollTimeout)
	if !ok {
		t.Fatalf("expected a timeout, got %T", msg)
	}
	wait := p.Update(to)
	if it, _ := Get[int](s, "p"); !errors.Is(it.Err, ErrPollTimeout) {
		t.Fatalf("stored err = %v", it.Err)
	}
	// The abandoned run has not returned: no overlapping run may start.
	if p.Trigger() != nil {
		t.Fatal("new run started while the timed-out one is still running")
	}
	close(release)
	msgs := runCmd(wait)
	if len(msgs) != 1 {
		t.Fatalf("msgs %v", msgs)
	}
	if cmd := p.Update(msgs[0]); cmd == nil {
		t.Fatal("expected the next tick after the late result")
	}
	if it, _ := Get[int](s, "p"); it.Value == 99 || !errors.Is(it.Err, ErrPollTimeout) {
		t.Fatalf("late result must be discarded: %+v", it)
	}
	// The poller recovers.
	cmd := p.Trigger()
	if cmd == nil {
		t.Fatal("poller stuck after the late result")
	}
	p.Update(cmd())
	if it, _ := Get[int](s, "p"); it.Value != 2 || it.Err != nil {
		t.Fatalf("after recovery %+v", it)
	}
}
