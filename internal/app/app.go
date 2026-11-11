// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 UncleJS

// Package app is the root Bubble Tea model: tab bar, footer, global keys,
// help overlay and message routing.
package app

import (
	"fmt"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/UncleJS/tool_osTUI/internal/core"
	"github.com/UncleJS/tool_osTUI/internal/state"
	"github.com/UncleJS/tool_osTUI/internal/timefmt"
	"github.com/UncleJS/tool_osTUI/internal/ui"
)

// Model is the root model.
type Model struct {
	ctx      *core.Ctx
	modules  []core.Component
	tabs     []core.Tab
	active   int
	w, h     int
	showHelp bool
	now      time.Time
	status   string
	statusAt time.Time
}

type clockMsg time.Time

// New builds the root model from background modules and tabs (in tab order).
func New(c *core.Ctx, modules []core.Component, tabs []core.Tab) *Model {
	return &Model{ctx: c, modules: modules, tabs: tabs, now: time.Now()}
}

func clock() tea.Cmd {
	return tea.Every(time.Second, func(t time.Time) tea.Msg { return clockMsg(t) })
}

// Init starts every component and the clock.
func (m *Model) Init() tea.Cmd {
	cmds := []tea.Cmd{clock()}
	for _, c := range m.modules {
		cmds = append(cmds, c.Init())
	}
	for _, t := range m.tabs {
		cmds = append(cmds, t.Init())
	}
	return tea.Batch(cmds...)
}

func (m *Model) broadcast(msg tea.Msg) tea.Cmd {
	cmds := make([]tea.Cmd, 0, len(m.modules)+len(m.tabs))
	for _, c := range m.modules {
		cmds = append(cmds, c.Update(msg))
	}
	for _, t := range m.tabs {
		cmds = append(cmds, t.Update(msg))
	}
	return tea.Batch(cmds...)
}

func (m *Model) flash(s string) {
	m.status, m.statusAt = s, time.Now()
}

// Update routes messages.
func (m *Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.w, m.h = msg.Width, msg.Height
		return m, m.broadcast(msg)
	case clockMsg:
		m.now = time.Time(msg)
		return m, clock()
	case tea.KeyMsg:
		return m, m.handleKey(msg)
	}
	return m, m.broadcast(msg)
}

func (m *Model) handleKey(k tea.KeyMsg) tea.Cmd {
	if k.String() == "ctrl+c" {
		return tea.Quit
	}
	tab := m.tabs[m.active]
	if tab.Capturing() {
		return tab.Update(k)
	}
	if m.showHelp {
		switch k.String() {
		case "?", "esc", "q":
			m.showHelp = false
		}
		return nil
	}
	switch s := k.String(); s {
	case "q":
		return tea.Quit
	case "?":
		m.showHelp = true
		return nil
	case "tab", "right", "l":
		m.active = (m.active + 1) % len(m.tabs)
		return nil
	case "shift+tab", "left", "h":
		m.active = (m.active - 1 + len(m.tabs)) % len(m.tabs)
		return nil
	case "t":
		m.ctx.Theme.Toggle()
		m.ctx.Config.Theme = m.ctx.Theme.Name
		if err := state.SaveConfig(m.ctx.Paths, m.ctx.Config); err != nil {
			m.flash("theme not saved: " + err.Error())
		} else {
			m.flash("theme: " + m.ctx.Theme.Name)
		}
		return m.broadcast(core.ThemeChangedMsg{})
	case "r":
		m.flash("refreshing…")
		return m.broadcast(core.RefreshMsg{})
	case "u":
		m.flash("checking for updates…")
		return m.broadcast(core.CheckUpdatesMsg{})
	default:
		if len(s) == 1 && s[0] >= '1' && s[0] <= '9' {
			if i := int(s[0] - '1'); i < len(m.tabs) {
				m.active = i
			}
			return nil
		}
	}
	return tab.Update(k)
}

// View renders tab bar, body and footer.
func (m *Model) View() string {
	if m.w == 0 || m.h == 0 {
		return "starting…"
	}
	if m.w < 40 || m.h < 10 {
		return "terminal too small (min 40×10)"
	}
	bar := m.tabBar()
	footer := m.footer()
	bodyH := m.h - lipgloss.Height(bar) - lipgloss.Height(footer)
	var body string
	if m.showHelp {
		body = m.helpView(m.w, bodyH)
	} else {
		body = m.tabs[m.active].View(m.w, bodyH)
	}
	return lipgloss.JoinVertical(lipgloss.Left, bar, ui.FitBlock(body, m.w, bodyH), footer)
}

func (m *Model) tabBar() string {
	th := m.ctx.Theme
	var parts []string
	for i, t := range m.tabs {
		label := fmt.Sprintf(" %d %s ", i+1, t.Title())
		if i == m.active {
			parts = append(parts, lipgloss.NewStyle().Foreground(th.TabActiveFg).Background(th.TabActiveBg).Bold(true).Render(label))
		} else {
			parts = append(parts, th.Dim(label))
		}
	}
	return ui.PadRight(strings.Join(parts, ""), m.w)
}

func (m *Model) footer() string {
	th := m.ctx.Theme
	var hints []string
	for _, k := range m.tabs[m.active].Help() {
		hints = append(hints, th.C(th.Accent).Render(k.Key)+" "+th.Dim(k.Desc))
	}
	global := []string{th.C(th.Accent).Render("?") + " " + th.Dim("help"), th.C(th.Accent).Render("q") + " " + th.Dim("quit")}
	right := th.Dim(timefmt.Local(m.now)) + " "
	// Keep a gap of at least two cells before the clock and drop whole tab
	// hints from the end rather than cutting one in half.
	space := m.w - lipgloss.Width(right)
	left := " " + strings.Join(append(hints, global...), "  ")
	for len(hints) > 0 && lipgloss.Width(left) > space-2 {
		hints = hints[:len(hints)-1]
		left = " " + strings.Join(append(append([]string{}, hints...), global...), "  ")
	}
	if m.status != "" && time.Since(m.statusAt) < 4*time.Second {
		left = " " + th.C(th.Info).Render(m.status)
	}
	if space < 2 {
		return ui.PadRight(right, m.w)
	}
	return ui.PadRight(ui.PadRight(left, space-2), space) + right
}

func (m *Model) helpView(w, h int) string {
	th := m.ctx.Theme
	key := func(k, d string) string { return th.C(th.Accent).Render(ui.PadRight(k, 14)) + th.S().Render(d) }
	lines := []string{
		th.Bold("ostui " + m.ctx.Version), "",
		th.Bold("Global keys"),
		key("1-9", "switch tab"),
		key("tab / →  l", "next tab"),
		key("S-tab / ←  h", "previous tab"),
		key("r", "refresh everything now"),
		key("u", "check for updates now"),
		key("t", "toggle dark/light theme (saved)"),
		key("?  esc", "close this help"),
		key("q  ctrl+c", "quit"),
	}
	if hs := m.tabs[m.active].Help(); len(hs) > 0 {
		lines = append(lines, "", th.Bold(m.tabs[m.active].Title()+" keys"))
		for _, k := range hs {
			lines = append(lines, key(k.Key, k.Desc))
		}
	}
	lines = append(lines, "", th.Dim("© 2026 UncleJS — Licensed under AGPL-3.0-or-later"),
		th.Dim("https://www.gnu.org/licenses/agpl-3.0.txt"))
	box := lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).BorderForeground(th.Accent).Padding(1, 3).
		Render(strings.Join(lines, "\n"))
	return lipgloss.Place(w, h, lipgloss.Center, lipgloss.Center, box)
}
