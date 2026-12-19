// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 UncleJS

// Package core defines the shared plumbing between the root app, background
// collectors ("modules") and tabs: the context, the snapshot store, the
// component interfaces and the generic Poller.
package core

import (
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/UncleJS/tool_osTUI/internal/execx"
	"github.com/UncleJS/tool_osTUI/internal/state"
	"github.com/UncleJS/tool_osTUI/internal/ui"
)

// Ctx is shared by every component. It is only touched from the Bubble Tea
// update loop (never from Cmd goroutines), so it needs no locking.
type Ctx struct {
	Store   *Store
	Theme   *ui.Theme
	Run     execx.Runner
	Config  *state.Config
	Paths   state.Paths
	Version string
}

// Component is anything that participates in the update loop. Every non-key
// message is broadcast to every component; each ignores what isn't its own.
type Component interface {
	Init() tea.Cmd
	Update(msg tea.Msg) tea.Cmd
}

// Tab is a full-screen view selectable with the number keys. Key messages are
// only delivered to the active tab.
type Tab interface {
	Component
	Title() string
	// View renders exactly w×h cells.
	View(w, h int) string
	// Capturing reports that a text input has focus, so global hotkeys are
	// suspended and every key goes to the tab.
	Capturing() bool
	// Help lists the tab's own keys for the footer and help screen.
	Help() []KeyHelp
}

// Activatable is implemented by tabs that want to know when they become the
// active tab (e.g. to restart a refresh tick they stop while hidden). The
// root app calls Activated when the tab is switched to, and at start for
// the initial tab.
type Activatable interface {
	Activated() tea.Cmd
}

// KeyHelp documents one key binding.
type KeyHelp struct{ Key, Desc string }

// DashTile is a small dashboard panel contributed by a feature package.
type DashTile struct {
	Title string
	// Body renders the tile content for an inner area of w×h cells.
	Body func(w, h int) string
	// Tab, when set, is the title of the tab a mouse click on the tile opens.
	Tab string
}

// Broadcast messages sent by the root app.
type (
	// RefreshMsg asks every poller to collect now ("r").
	RefreshMsg struct{}
	// CheckUpdatesMsg asks the updates module to run a check now ("u").
	CheckUpdatesMsg struct{}
	// ThemeChangedMsg is sent after the theme toggled ("ctrl+t").
	ThemeChangedMsg struct{}
)

// Item is one stored snapshot with its collection error and time.
type Item[T any] struct {
	Value T
	Err   error
	At    time.Time
}

// Store holds the latest snapshot per key. Keys are owned by collector
// packages (e.g. cpu.Key).
type Store struct{ m map[string]any }

// NewStore returns an empty Store.
func NewStore() *Store { return &Store{m: map[string]any{}} }

// Put records a snapshot. On error the previous value is kept so views can
// keep showing stale data next to the error.
func Put[T any](s *Store, key string, v T, err error) {
	if err != nil {
		if old, ok := s.m[key].(Item[T]); ok {
			old.Err = err
			s.m[key] = old
			return
		}
	}
	s.m[key] = Item[T]{Value: v, Err: err, At: time.Now()}
}

// Get returns the stored snapshot for key.
func Get[T any](s *Store, key string) (Item[T], bool) {
	it, ok := s.m[key].(Item[T])
	return it, ok
}
