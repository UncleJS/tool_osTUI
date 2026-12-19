// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 UncleJS

package app

import (
	"errors"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"

	"github.com/UncleJS/tool_osTUI/internal/collect/systemd"
	"github.com/UncleJS/tool_osTUI/internal/core"
	"github.com/UncleJS/tool_osTUI/internal/state"
	"github.com/UncleJS/tool_osTUI/internal/tabs/placeholder"
	systemdtab "github.com/UncleJS/tool_osTUI/internal/tabs/systemd"
	"github.com/UncleJS/tool_osTUI/internal/ui"
)

func newTestModel(t *testing.T) *Model {
	th := ui.Dark()
	cfg := state.Defaults()
	dir := t.TempDir()
	c := &core.Ctx{Store: core.NewStore(), Theme: &th, Config: &cfg, Paths: state.Paths{ConfigDir: dir, StateDir: dir}, Version: "test"}
	tabs := []core.Tab{placeholder.New(c, "One", "a"), placeholder.New(c, "Two", "b")}
	m := New(c, nil, tabs)
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	return m
}

func key(s string) tea.KeyMsg { return tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(s)} }

var ctrlT = tea.KeyMsg{Type: tea.KeyCtrlT}

func TestTabSwitchAndTheme(t *testing.T) {
	m := newTestModel(t)
	m.Update(key("2"))
	if m.active != 1 {
		t.Fatalf("active = %d", m.active)
	}
	m.Update(key("9")) // out of range: ignored
	if m.active != 1 {
		t.Fatalf("active = %d", m.active)
	}
	m.Update(key("t")) // not a global key
	if m.ctx.Theme.Name != "dark" {
		t.Fatalf("t toggled the theme")
	}
	m.Update(key("T")) // not a global key either
	if m.ctx.Theme.Name != "dark" {
		t.Fatalf("T toggled the theme")
	}
	m.Update(ctrlT)
	if m.ctx.Theme.Name != "light" || m.ctx.Config.Theme != "light" {
		t.Fatalf("theme = %s", m.ctx.Theme.Name)
	}
	cfg, err := state.LoadConfig(m.ctx.Paths)
	if err != nil || cfg.Theme != "light" {
		t.Fatalf("saved theme = %+v %v", cfg, err)
	}
}

func TestViewSizeAndHelp(t *testing.T) {
	m := newTestModel(t)
	lines := strings.Split(m.View(), "\n")
	if len(lines) != 30 {
		t.Fatalf("height = %d", len(lines))
	}
	m.Update(key("?"))
	out := ansi.Strip(m.View())
	if !strings.Contains(out, "AGPL-3.0-or-later") || !strings.Contains(out, "Global keys") {
		t.Fatal("help overlay missing content")
	}
}

// rowTab is a tab with one marked list that records the keys it receives.
type rowTab struct {
	title string
	cur   int
	fk    string // focus key put on the rows
	keys  []string
	help  []core.KeyHelp
}

func (r *rowTab) Title() string        { return r.title }
func (r *rowTab) Init() tea.Cmd        { return nil }
func (r *rowTab) Capturing() bool      { return false }
func (r *rowTab) Help() []core.KeyHelp { return r.help }
func (r *rowTab) Update(msg tea.Msg) tea.Cmd {
	if k, ok := msg.(tea.KeyMsg); ok {
		r.keys = append(r.keys, k.String())
		switch k.String() {
		case "down":
			r.cur++
		case "up":
			r.cur--
		}
	}
	return nil
}
func (r *rowTab) View(w, h int) string {
	lines := make([]string, h)
	for i := range lines {
		l := ui.PadRight("row", w)
		if i < 10 {
			l = ui.Mark(ui.RowZone{Row: i, Cursor: r.cur, FocusKey: r.fk}, l)
		}
		lines[i] = l
	}
	return strings.Join(lines, "\n")
}

func mouseModel(t *testing.T) (*Model, *rowTab) {
	t.Helper()
	m := newTestModel(t)
	rt := &rowTab{title: "Rows", fk: "f", help: []core.KeyHelp{{Key: "c/m", Desc: "sort"}, {Key: "x", Desc: "kill"}, {Key: "0-7", Desc: "levels"}}}
	m.tabs = append(m.tabs, rt)
	m.active = 2
	m.View()
	return m, rt
}

func click(x, y int) tea.MouseMsg {
	return tea.MouseMsg{X: x, Y: y, Action: tea.MouseActionPress, Button: tea.MouseButtonLeft}
}

// find returns the cell of the first occurrence of s in the stripped frame.
func find(t *testing.T, frame, s string) (int, int) {
	t.Helper()
	for y, l := range strings.Split(ansi.Strip(frame), "\n") {
		if i := strings.Index(l, s); i >= 0 {
			return ansi.StringWidth(l[:i]), y
		}
	}
	t.Fatalf("%q not on screen:\n%s", s, ansi.Strip(frame))
	return 0, 0
}

func TestMouseTabBar(t *testing.T) {
	m, _ := mouseModel(t)
	frame := m.View()
	if regexp.MustCompile(`\x1b\[\d+z`).MatchString(frame) {
		t.Fatal("zone markers leaked into the frame")
	}
	x, y := find(t, frame, "Two")
	m.Update(click(x, y))
	if m.active != 1 {
		t.Fatalf("active = %d after clicking Two", m.active)
	}
}

func TestMouseFooterKeys(t *testing.T) {
	m, rt := mouseModel(t)
	frame := m.View()
	x, y := find(t, frame, "kill")
	m.Update(click(x, y)) // whole single-key hint is clickable
	x, y = find(t, frame, "c/m")
	m.Update(click(x+2, y)) // the "m" of "c/m"
	x, y = find(t, frame, "levels")
	m.Update(click(x, y)) // "0-7" is not a single key
	if got := strings.Join(rt.keys, ","); got != "x,m" {
		t.Fatalf("keys = %s", got)
	}
	x, y = find(t, m.View(), "help")
	m.Update(click(x, y))
	if !m.showHelp {
		t.Fatal("clicking ? help should open help")
	}
	m.View()
	m.Update(click(0, 5))
	if m.showHelp {
		t.Fatal("a click should close help")
	}
}

func TestMouseRowsAndWheel(t *testing.T) {
	m, rt := mouseModel(t)
	m.Update(click(1, 1+3)) // body starts below the tab bar; row 3
	if got := strings.Join(rt.keys, ","); got != "f,down,down,down" || rt.cur != 3 {
		t.Fatalf("keys = %s cur = %d", got, rt.cur)
	}
	rt.keys = nil
	m.View()
	m.Update(click(1, 1+3)) // selected row again
	if got := strings.Join(rt.keys, ","); got != "f" {
		t.Fatalf("re-click on an unfocused table = %s", got)
	}
	rt.keys, rt.fk = nil, ""
	m.View()
	m.Update(click(1, 1+3))
	if got := strings.Join(rt.keys, ","); got != "enter" {
		t.Fatalf("click on the selected row = %s, want enter", got)
	}
	rt.keys, rt.fk = nil, "f"
	m.View()
	m.Update(tea.MouseMsg{X: 1, Y: 2, Action: tea.MouseActionPress, Button: tea.MouseButtonWheelUp})
	if got := strings.Join(rt.keys, ","); got != "f,up,up,up" {
		t.Fatalf("wheel keys = %s", got)
	}
}

func TestKeySegments(t *testing.T) {
	cases := map[string]string{
		"c/m/p/n":   "c m p n",
		"/":         "/",
		"↑↓/j/k":    "up down j k",
		"pgup/pgdn": "pgup pgdown",
		"0-7":       "",
		"S-tab":     "",
		"enter":     "enter",
		"+/-":       "+ -",
	}
	for in, want := range cases {
		var keys, text []string
		for _, s := range keySegments(in) {
			text = append(text, s.text)
			if s.key != "" {
				keys = append(keys, s.key)
			}
		}
		if got := strings.Join(keys, " "); got != want {
			t.Errorf("%q keys = %q, want %q", in, got, want)
		}
		if strings.Join(text, "") != in {
			t.Errorf("%q text changed: %q", in, strings.Join(text, ""))
		}
	}
}

func TestSystemdTimersKeyNotShadowed(t *testing.T) {
	m := newTestModel(t)
	now := time.Now()
	core.Put(m.ctx.Store, systemd.Key, systemd.Snapshot{
		Failed: []systemd.Unit{{Scope: systemd.System, Name: "broken-unit.service", Active: "failed"}},
		Timers: []systemd.Timer{{Scope: systemd.System, Unit: "fstrim-unique.timer", Activates: "fstrim.service", Next: now.Add(time.Hour)}},
	}, nil)
	m.tabs = append(m.tabs, systemdtab.NewTab(m.ctx))
	m.Update(key("3"))
	if !strings.Contains(ansi.Strip(m.View()), "broken-unit") {
		t.Fatal("systemd tab should start on failed units")
	}
	m.Update(key("t"))
	if m.ctx.Theme.Name != "dark" {
		t.Fatal("t on the systemd tab toggled the theme")
	}
	if out := ansi.Strip(m.View()); !strings.Contains(out, "fstrim-unique") || strings.Contains(out, "broken-unit") {
		t.Fatalf("t should show timers:\n%s", out)
	}
	m.Update(ctrlT)
	if m.ctx.Theme.Name != "light" {
		t.Fatal("ctrl+t should toggle the theme")
	}
}

func TestTabKeepsT(t *testing.T) {
	m := newTestModel(t)
	kt := &rowTab{title: "Tree", help: []core.KeyHelp{{Key: "T", Desc: "tree view"}}}
	m.tabs = append(m.tabs, kt)
	m.Update(key("3"))
	m.Update(key("T"))
	if m.ctx.Theme.Name != "dark" || len(kt.keys) != 1 || kt.keys[0] != "T" {
		t.Fatalf("theme %s keys %v", m.ctx.Theme.Name, kt.keys)
	}
}

// actTab counts activations.
type actTab struct {
	rowTab
	n int
}

func (a *actTab) Activated() tea.Cmd { a.n++; return nil }

func TestActivatedOnSwitch(t *testing.T) {
	m := newTestModel(t)
	at := &actTab{rowTab: rowTab{title: "Act"}}
	m.tabs = append(m.tabs, at)
	m.Update(key("3"))
	m.Update(key("3")) // already active: no second call
	m.Update(key("1"))
	m.Update(key("left")) // wraps to 3
	if at.n != 2 {
		t.Fatalf("activated %d times", at.n)
	}
}

func TestInvalidConfigFlashedAndNotOverwritten(t *testing.T) {
	dir := t.TempDir()
	p := state.Paths{ConfigDir: dir, StateDir: dir}
	if err := os.WriteFile(p.ConfigFile(), []byte("theme = ["), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, err := state.LoadConfig(p)
	if err == nil {
		t.Fatal("expected a load error")
	}
	th := ui.Dark()
	c := &core.Ctx{Store: core.NewStore(), Theme: &th, Config: cfg, Paths: p, Version: "test"}
	m := New(c, nil, []core.Tab{placeholder.New(c, "One", "a")})
	m.Update(tea.WindowSizeMsg{Width: 200, Height: 30})
	if out := ansi.Strip(m.View()); !strings.Contains(out, "config not loaded") {
		t.Fatalf("startup warning missing:\n%s", out)
	}
	m.Update(ctrlT)
	if !strings.Contains(m.status, "not saved") {
		t.Fatalf("status %q", m.status)
	}
	if b, _ := os.ReadFile(p.ConfigFile()); string(b) != "theme = [" {
		t.Fatalf("config overwritten: %q", b)
	}
	if !errors.Is(state.SaveConfig(p, cfg), state.ErrConfigInvalid) {
		t.Fatal("save should refuse")
	}
}
