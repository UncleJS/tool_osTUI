// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 UncleJS

// Package app is the root Bubble Tea model: tab bar, footer, global keys,
// help overlay and message routing.
package app

import (
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/UncleJS/tool_osTUI/internal/core"
	"github.com/UncleJS/tool_osTUI/internal/state"
	"github.com/UncleJS/tool_osTUI/internal/timefmt"
	"github.com/UncleJS/tool_osTUI/internal/ui"
)

// Model is the root model.
type Model struct {
	ctx       *core.Ctx
	modules   []core.Component
	tabs      []core.Tab
	active    int
	w, h      int
	showHelp  bool
	now       time.Time
	status    string
	statusAt  time.Time
	statusFor time.Duration
	zones     []ui.Zone // clickable regions of the last frame
}

type clockMsg time.Time

// themeKey toggles the theme. It is "T", not "t", because tabs use "t"
// (systemd: timers); a tab that binds "T" itself (processes: tree view,
// logs: time range) keeps it, see tabBinds.
const themeKey = "T"

// flashFor is how long a status message stays in the footer; startupFlashFor
// is used for the config warning shown at start.
const (
	flashFor        = 4 * time.Second
	startupFlashFor = 15 * time.Second
)

// New builds the root model from background modules and tabs (in tab order).
// A config file that failed to load is reported in the footer at start
// (the warning printed to stderr is hidden by the alt screen).
func New(c *core.Ctx, modules []core.Component, tabs []core.Tab) *Model {
	m := &Model{ctx: c, modules: modules, tabs: tabs, now: time.Now()}
	if err := c.Config.LoadErr(); err != nil {
		m.flashLong("config not loaded, using defaults (changes won't be saved): "+err.Error(), startupFlashFor)
	}
	return m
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
	if len(m.tabs) > 0 {
		cmds = append(cmds, activated(m.tabs[m.active]))
	}
	return tea.Batch(cmds...)
}

func activated(t core.Tab) tea.Cmd {
	if a, ok := t.(core.Activatable); ok {
		return a.Activated()
	}
	return nil
}

// setActive switches to tab i and tells it so.
func (m *Model) setActive(i int) tea.Cmd {
	if i == m.active {
		return nil
	}
	m.active = i
	return activated(m.tabs[i])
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

func (m *Model) flash(s string) { m.flashLong(s, flashFor) }

func (m *Model) flashLong(s string, d time.Duration) {
	m.status, m.statusAt, m.statusFor = s, time.Now(), d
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
	case tea.MouseMsg:
		return m, m.handleMouse(msg)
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
		return m.setActive((m.active + 1) % len(m.tabs))
	case "shift+tab", "left", "h":
		return m.setActive((m.active - 1 + len(m.tabs)) % len(m.tabs))
	case themeKey:
		if tabBinds(tab, s) {
			break
		}
		m.ctx.Theme.Toggle()
		m.ctx.Config.Theme = m.ctx.Theme.Name
		if err := state.SaveConfig(m.ctx.Paths, m.ctx.Config); err != nil {
			m.flash("theme " + m.ctx.Theme.Name + " not saved: " + err.Error())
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
				return m.setActive(i)
			}
			return nil
		}
	}
	return tab.Update(k)
}

// tabBinds reports whether the tab lists key among its own keys right now.
func tabBinds(t core.Tab, key string) bool {
	for _, h := range t.Help() {
		for _, sg := range keySegments(h.Key) {
			if sg.key == key {
				return true
			}
		}
	}
	return false
}

// View renders tab bar, body and footer and records the mouse zones.
func (m *Model) View() string {
	ui.ResetZones()
	out := m.render()
	out, m.zones = ui.ScanZones(out)
	return out
}

func (m *Model) render() string {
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
			label = lipgloss.NewStyle().Foreground(th.TabActiveFg).Background(th.TabActiveBg).Bold(true).Render(label)
		} else {
			label = th.Dim(label)
		}
		parts = append(parts, ui.Mark(ui.TabZone{Title: t.Title()}, label))
	}
	return ui.PadRight(strings.Join(parts, ""), m.w)
}

func (m *Model) footer() string {
	th := m.ctx.Theme
	var hints []string
	for _, k := range m.tabs[m.active].Help() {
		hints = append(hints, m.hint(k.Key, k.Desc))
	}
	global := []string{m.hint("?", "help"), m.hint("q", "quit")}
	right := th.Dim(timefmt.Local(m.now)) + " "
	// Keep a gap of at least two cells before the clock and drop whole tab
	// hints from the end rather than cutting one in half.
	space := m.w - lipgloss.Width(right)
	left := " " + strings.Join(append(hints, global...), "  ")
	for len(hints) > 0 && lipgloss.Width(left) > space-2 {
		hints = hints[:len(hints)-1]
		left = " " + strings.Join(append(append([]string{}, hints...), global...), "  ")
	}
	if m.status != "" && time.Since(m.statusAt) < m.statusFor {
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
		key(themeKey, "toggle dark/light theme (saved; tabs with their own T keep it)"),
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

// hint renders a footer key hint. Keys that can be sent by a click are
// marked: the whole hint when it names one key, else each key on its own.
func (m *Model) hint(key, desc string) string {
	th := m.ctx.Theme
	segs := keySegments(key)
	n, only := 0, ""
	for _, s := range segs {
		if s.key != "" {
			n, only = n+1, s.key
		}
	}
	var b strings.Builder
	for _, s := range segs {
		r := th.C(th.Accent).Render(s.text)
		if s.key != "" && n > 1 {
			r = ui.Mark(ui.KeyZone{Key: s.key}, r)
		}
		b.WriteString(r)
	}
	out := b.String() + " " + th.Dim(desc)
	if n == 1 {
		out = ui.Mark(ui.KeyZone{Key: only}, out)
	}
	return out
}

// wheelLines is how many rows one wheel step moves.
const wheelLines = 3

// handleMouse maps clicks and the wheel onto the keys the tabs already
// handle, so selection, focus and detail panes behave as with the keyboard.
func (m *Model) handleMouse(e tea.MouseMsg) tea.Cmd {
	if e.Action != tea.MouseActionPress {
		return nil
	}
	tab := m.tabs[m.active]
	if tab.Capturing() {
		return nil // a text input is open; finish it with the keyboard
	}
	z, hit := ui.ZoneAt(m.zones, e.X, e.Y)
	switch e.Button {
	case tea.MouseButtonWheelUp, tea.MouseButtonWheelDown:
		if m.showHelp {
			return nil
		}
		var cmds []tea.Cmd
		if r, ok := z.Target.(ui.RowZone); hit && ok && r.FocusKey != "" {
			cmds = append(cmds, tab.Update(keyMsg(r.FocusKey)))
		}
		k := "down"
		if e.Button == tea.MouseButtonWheelUp {
			k = "up"
		}
		for i := 0; i < wheelLines; i++ {
			cmds = append(cmds, tab.Update(keyMsg(k)))
		}
		return tea.Batch(cmds...)
	case tea.MouseButtonLeft:
	default:
		return nil
	}
	if !hit {
		m.showHelp = false
		return nil
	}
	switch t := z.Target.(type) {
	case ui.TabZone:
		for i, tb := range m.tabs {
			if tb.Title() == t.Title {
				m.showHelp = false
				return m.setActive(i)
			}
		}
		return nil
	case ui.KeyZone:
		return m.handleKey(keyMsg(t.Key))
	case ui.RowZone:
		if m.showHelp {
			m.showHelp = false
			return nil
		}
		return clickRow(tab, t)
	}
	return nil
}

// clickRow focuses the row's table if needed, then moves the cursor to the
// row. A click on the row that is already selected acts as enter.
func clickRow(tab core.Tab, r ui.RowZone) tea.Cmd {
	var cmds []tea.Cmd
	if r.FocusKey != "" {
		cmds = append(cmds, tab.Update(keyMsg(r.FocusKey)))
	}
	d := r.Row - r.Cursor
	if d == 0 && r.FocusKey == "" {
		return tab.Update(keyMsg("enter"))
	}
	k := "down"
	if d < 0 {
		k, d = "up", -d
	}
	for i := 0; i < d; i++ {
		cmds = append(cmds, tab.Update(keyMsg(k)))
	}
	return tea.Batch(cmds...)
}

// keyMsg builds the key message a key name (as tea.KeyMsg.String prints
// it) stands for.
func keyMsg(s string) tea.KeyMsg {
	switch s {
	case "enter":
		return tea.KeyMsg{Type: tea.KeyEnter}
	case "esc":
		return tea.KeyMsg{Type: tea.KeyEscape}
	case "tab":
		return tea.KeyMsg{Type: tea.KeyTab}
	case "up":
		return tea.KeyMsg{Type: tea.KeyUp}
	case "down":
		return tea.KeyMsg{Type: tea.KeyDown}
	case "left":
		return tea.KeyMsg{Type: tea.KeyLeft}
	case "right":
		return tea.KeyMsg{Type: tea.KeyRight}
	case "pgup":
		return tea.KeyMsg{Type: tea.KeyPgUp}
	case "pgdown":
		return tea.KeyMsg{Type: tea.KeyPgDown}
	case "home":
		return tea.KeyMsg{Type: tea.KeyHome}
	case "end":
		return tea.KeyMsg{Type: tea.KeyEnd}
	}
	return tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(s)}
}

// seg is one piece of a key hint; key is the key it sends, "" for text.
type seg struct{ text, key string }

// keySegments splits a hint such as "c/m/p/n", "+/-", "↑↓/j/k" or "/" into
// pieces, keeping every character so the hint renders unchanged.
func keySegments(k string) []seg {
	var out []seg
	for wi, w := range strings.Split(k, " ") {
		if wi > 0 {
			out = append(out, seg{text: " "})
		}
		if w == "/" {
			out = append(out, seg{"/", "/"})
			continue
		}
		for pi, p := range strings.Split(w, "/") {
			if pi > 0 {
				out = append(out, seg{text: "/"})
			}
			if arrows(p) {
				for _, r := range p {
					out = append(out, seg{string(r), arrowKeys[r]})
				}
				continue
			}
			out = append(out, seg{p, hintKey(p)})
		}
	}
	return out
}

var arrowKeys = map[rune]string{'↑': "up", '↓': "down", '←': "left", '→': "right"}

func arrows(p string) bool {
	if p == "" {
		return false
	}
	for _, r := range p {
		if _, ok := arrowKeys[r]; !ok {
			return false
		}
	}
	return true
}

// hintKey maps one hint token to a key name, or "" when it is not a single
// sendable key (ranges like "0-7", chords like "ctrl+c").
func hintKey(p string) string {
	switch p {
	case "enter", "esc", "tab", "home", "end", "pgup":
		return p
	case "pgdn", "pgdown":
		return "pgdown"
	}
	if utf8.RuneCountInString(p) == 1 {
		return p
	}
	return ""
}
