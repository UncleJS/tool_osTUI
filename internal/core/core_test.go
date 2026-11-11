// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 UncleJS

package core

import (
	"context"
	"errors"
	"testing"
	"time"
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
