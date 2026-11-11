// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 UncleJS

package updates

import (
	"context"
	"os"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/UncleJS/tool_osTUI/internal/core"
	"github.com/UncleJS/tool_osTUI/internal/execx"
	"github.com/UncleJS/tool_osTUI/internal/state"
)

const (
	// CheckTimeout bounds one full check (a first dnf metadata refresh can
	// take several minutes).
	CheckTimeout = 15 * time.Minute
	// ReloadEvery is how often the state file's mtime is checked, so results
	// written by the background timer show up in a running TUI.
	ReloadEvery = 60 * time.Second
)

type checkFunc func(ctx context.Context, r execx.Runner, p state.Paths) (Snapshot, error)

// module is the background component that owns the updates store key.
type module struct {
	c       *core.Ctx
	snap    Snapshot
	running bool
	mtime   time.Time
	check   checkFunc
	every   time.Duration
}

type (
	checkDoneMsg struct {
		snap  Snapshot
		mtime time.Time
	}
	reloadTickMsg struct{}
	reloadedMsg   struct {
		snap  Snapshot
		mtime time.Time
		err   error
	}
)

// NewModule loads updates.json on Init, auto-checks when the last check is
// older than Config.UpdateCheckHours, checks on CheckUpdatesMsg ("u") and
// re-reads the state file when the timer changed it. RefreshMsg is ignored.
func NewModule(c *core.Ctx) core.Component {
	return &module{c: c, check: CheckAndSave, every: ReloadEvery}
}

func fileMtime(p state.Paths) time.Time {
	fi, err := os.Stat(p.StateFile(StateFile))
	if err != nil {
		return time.Time{}
	}
	return fi.ModTime()
}

func (m *module) publish() {
	s := m.snap
	s.Running = m.running
	core.Put(m.c.Store, Key, s, nil)
}

func (m *module) stale(now time.Time) bool {
	if m.snap.LastChecked.IsZero() {
		return true
	}
	hours := 6
	if m.c.Config != nil && m.c.Config.UpdateCheckHours > 0 {
		hours = m.c.Config.UpdateCheckHours
	}
	return now.Sub(m.snap.LastChecked) >= time.Duration(hours)*time.Hour
}

// Init implements core.Component.
func (m *module) Init() tea.Cmd {
	snap, err := Load(m.c.Paths)
	if err != nil {
		snap.LoadErr = "state: " + err.Error()
	}
	m.snap = snap
	m.mtime = fileMtime(m.c.Paths)
	cmds := []tea.Cmd{m.tick()}
	if m.stale(time.Now()) {
		cmds = append(cmds, m.start())
	}
	m.publish()
	return tea.Batch(cmds...)
}

func (m *module) tick() tea.Cmd {
	return tea.Tick(m.every, func(time.Time) tea.Msg { return reloadTickMsg{} })
}

// start launches a check unless one is running.
func (m *module) start() tea.Cmd {
	if m.running {
		return nil
	}
	m.running = true
	m.publish()
	run, paths, check := m.c.Run, m.c.Paths, m.check
	if run == nil {
		run = execx.OS{}
	}
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), CheckTimeout)
		defer cancel()
		snap, _ := check(ctx, run, paths) // a save error is kept in snap.LoadErr
		return checkDoneMsg{snap: snap, mtime: fileMtime(paths)}
	}
}

func (m *module) reload() tea.Cmd {
	paths, last := m.c.Paths, m.mtime
	return func() tea.Msg {
		mt := fileMtime(paths)
		if mt.IsZero() || mt.Equal(last) {
			return nil
		}
		snap, err := Load(paths)
		return reloadedMsg{snap: snap, mtime: mt, err: err}
	}
}

// Update implements core.Component.
func (m *module) Update(msg tea.Msg) tea.Cmd {
	switch msg := msg.(type) {
	case core.CheckUpdatesMsg:
		return m.start()
	case checkDoneMsg:
		m.running = false
		m.snap = msg.snap
		m.mtime = msg.mtime
		m.publish()
	case reloadTickMsg:
		return tea.Batch(m.reload(), m.tick())
	case reloadedMsg:
		m.mtime = msg.mtime
		if msg.err != nil {
			m.snap.LoadErr = "state: " + msg.err.Error()
		} else {
			m.snap = msg.snap
		}
		m.publish()
	}
	return nil
}
