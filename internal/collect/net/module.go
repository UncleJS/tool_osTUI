// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 UncleJS

package net

import (
	"fmt"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/UncleJS/tool_osTUI/internal/core"
	"github.com/UncleJS/tool_osTUI/internal/ui"
)

// Internal schedules for the slower parts.
const (
	SocketsEvery = 10 * time.Second
	OnlineEvery  = 30 * time.Second
)

type module struct{ parts []core.Component }

// NewModule polls interface rates on the fast interval, sockets every
// SocketsEvery and the online check every OnlineEvery.
func NewModule(c *core.Ctx) core.Component {
	s, sc, ch := NewSampler(), NewSocketCollector(), NewChecker()
	return &module{parts: []core.Component{
		&core.Poller[Snapshot]{Key: Key, Every: core.Seconds(c.Config.Refresh.Fast), Store: c.Store, Fn: s.Sample},
		&core.Poller[Sockets]{Key: SocketsKey, Every: SocketsEvery, Store: c.Store, Fn: sc.Collect},
		&core.Poller[Online]{Key: OnlineKey, Every: OnlineEvery, Timeout: 8 * time.Second, Store: c.Store, Fn: ch.Check},
	}}
}

func (m *module) Init() tea.Cmd {
	cmds := make([]tea.Cmd, 0, len(m.parts))
	for _, p := range m.parts {
		cmds = append(cmds, p.Init())
	}
	return tea.Batch(cmds...)
}

func (m *module) Update(msg tea.Msg) tea.Cmd {
	cmds := make([]tea.Cmd, 0, len(m.parts))
	for _, p := range m.parts {
		cmds = append(cmds, p.Update(msg))
	}
	return tea.Batch(cmds...)
}

// Sum adds two equally aligned histories (newest last).
func Sum(a, b []float64) []float64 {
	n := max(len(a), len(b))
	out := make([]float64, n)
	for i := 0; i < n; i++ {
		if j := len(a) - n + i; j >= 0 {
			out[i] += a[j]
		}
		if j := len(b) - n + i; j >= 0 {
			out[i] += b[j]
		}
	}
	return out
}

// StatusLine renders the online state ("● online · 23 ms") in ok/crit.
func StatusLine(th *ui.Theme, o Online, have bool) string {
	if !have {
		return th.Dim("● checking…")
	}
	if o.Status == StatusOnline {
		return th.C(th.Ok).Render("● online") + th.Dim(fmt.Sprintf(" · dns %d ms", o.Latency.Milliseconds()))
	}
	return th.C(th.Crit).Render("● " + o.Status)
}

// DashTile shows total rx/tx, a sparkline, the primary interface and the
// online state.
func DashTile(c *core.Ctx) core.DashTile {
	return core.DashTile{Title: "Network", Body: func(w, h int) string { return tileBody(c, w, h) }}
}

func tileBody(c *core.Ctx, w, h int) string {
	th := c.Theme
	it, ok := core.Get[Snapshot](c.Store, Key)
	on, haveOn := core.Get[Online](c.Store, OnlineKey)
	if !ok {
		return th.Dim("sampling…") + "\n\n\n" + StatusLine(th, on.Value, haveOn)
	}
	s := it.Value
	primary := th.Dim("no default route")
	if s.Primary != "" {
		primary = th.Dim(s.Primary+" ") + th.S().Render(orDash(s.PrimaryIP))
	}
	lines := []string{
		th.C(th.Info).Render("↓ "+ui.Rate(s.RxRate)) + "  " + th.C(th.Accent).Render("↑ "+ui.Rate(s.TxRate)),
		ui.Sparkline(th, Sum(s.RxHist, s.TxHist), w, 0, th.Info),
		primary,
		StatusLine(th, on.Value, haveOn),
	}
	if it.Err != nil {
		lines[2] = th.C(th.Crit).Render(it.Err.Error())
	}
	if len(lines) > h {
		lines = lines[:max(0, h)]
	}
	return strings.Join(lines, "\n")
}

func orDash(s string) string {
	if s == "" {
		return "-"
	}
	return s
}
