// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 UncleJS

package proc

import (
	"fmt"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/UncleJS/tool_osTUI/internal/core"
	"github.com/UncleJS/tool_osTUI/internal/ui"
)

// IdleEvery is the sampling interval while the Processes tab is not shown
// (the configured procs interval is used while it is, if that is larger).
const IdleEvery = 5 * time.Second

// activeWindow: the tab counts as visible if it rendered this recently. The
// root re-renders the active tab at least once a second (clock tick).
const activeWindow = 2500 * time.Millisecond

const activityKey = "proc.activity"

// activity is shared between the module and the Processes tab through the
// store. It is only touched from the update loop (Update, View, OnResult).
type activity struct {
	lastView time.Time
	idle     bool
}

func activityFor(c *core.Ctx) *activity {
	if it, ok := core.Get[*activity](c.Store, activityKey); ok && it.Value != nil {
		return it.Value
	}
	a := &activity{}
	core.Put(c.Store, activityKey, a, nil)
	return a
}

// wakeMsg asks the module to sample now and switch to the fast interval.
type wakeMsg struct{}

// MarkViewed records that the Processes tab was rendered. Call it from View.
func MarkViewed(c *core.Ctx) { activityFor(c).lastView = time.Now() }

// WakeCmd returns a Cmd that brings the module back to the fast interval
// when the tab is visible but the module is idling, else nil. Call it from
// the tab's Update (which sees every broadcast message).
func WakeCmd(c *core.Ctx) tea.Cmd {
	a := activityFor(c)
	if a.idle && time.Since(a.lastView) < activeWindow {
		a.idle = false
		return func() tea.Msg { return wakeMsg{} }
	}
	return nil
}

type module struct {
	p          *core.Poller[Snapshot]
	act        *activity
	fast, slow time.Duration
}

// NewModule samples processes every Config.Refresh.Procs seconds while the
// Processes tab is visible and every IdleEvery otherwise.
func NewModule(c *core.Ctx) core.Component {
	s := NewSampler(DefaultRoot)
	fast := core.Seconds(c.Config.Refresh.Procs)
	m := &module{act: activityFor(c), fast: fast, slow: max(fast, IdleEvery)}
	m.p = &core.Poller[Snapshot]{Key: Key, Every: fast, Store: c.Store, Fn: s.Sample, OnResult: m.onResult}
	return m
}

func (m *module) onResult(Snapshot, error) tea.Cmd {
	if time.Since(m.act.lastView) < activeWindow {
		m.p.Every, m.act.idle = m.fast, false
	} else {
		m.p.Every, m.act.idle = m.slow, true
	}
	return nil
}

func (m *module) Init() tea.Cmd { return m.p.Init() }

func (m *module) Update(msg tea.Msg) tea.Cmd {
	if _, ok := msg.(wakeMsg); ok {
		m.p.Every = m.fast
		return m.p.Trigger()
	}
	return m.p.Update(msg)
}

// Top returns the indexes of the n "best" processes by better (a beats b),
// best first. It is O(len·n) and does not copy the slice.
func Top(procs []Proc, n int, better func(a, b *Proc) bool) []int {
	var idx []int
	for i := range procs {
		pos := len(idx)
		for pos > 0 && better(&procs[i], &procs[idx[pos-1]]) {
			pos--
		}
		if pos >= n {
			continue
		}
		idx = append(idx, 0)
		copy(idx[pos+1:], idx[pos:])
		idx[pos] = i
		if len(idx) > n {
			idx = idx[:n]
		}
	}
	return idx
}

// ByCPU and ByMem order processes for Top.
func ByCPU(a, b *Proc) bool { return a.CPU > b.CPU || (a.CPU == b.CPU && a.PID < b.PID) }
func ByMem(a, b *Proc) bool { return a.RSS > b.RSS || (a.RSS == b.RSS && a.PID < b.PID) }

// DashTile shows the top 3 processes by CPU and the top one by memory.
func DashTile(c *core.Ctx) core.DashTile {
	return core.DashTile{Title: "Top processes", Body: func(w, h int) string { return tileBody(c, w, h) }}
}

func tileBody(c *core.Ctx, w, h int) string {
	th := c.Theme
	it, ok := core.Get[Snapshot](c.Store, Key)
	if !ok {
		return th.Dim("sampling…")
	}
	s := it.Value
	var lines []string
	valW := 9
	nameW := max(1, w-valW-1)
	for _, i := range Top(s.Procs, 3, ByCPU) {
		p := s.Procs[i]
		v := fmt.Sprintf("%.1f%%", p.CPU)
		lines = append(lines, th.S().Render(ui.PadRight(p.Name, nameW))+" "+th.C(th.Level(min(p.CPU, 100))).Render(ui.PadLeft(v, valW)))
	}
	if top := Top(s.Procs, 1, ByMem); len(top) > 0 {
		p := s.Procs[top[0]]
		lines = append(lines, th.Dim("mem ")+th.S().Render(ui.PadRight(p.Name, max(1, nameW-4)))+" "+th.C(th.Info).Render(ui.PadLeft(ui.Bytes(p.RSS), valW)))
	}
	if len(lines) == 0 {
		lines = append(lines, th.Dim("no processes"))
	}
	if it.Err != nil && len(lines) < h {
		lines = append(lines, th.C(th.Crit).Render(it.Err.Error()))
	}
	if len(lines) > h {
		lines = lines[:max(0, h)]
	}
	return strings.Join(lines, "\n")
}
