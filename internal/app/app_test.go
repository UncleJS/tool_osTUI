// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 UncleJS

package app

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"

	"github.com/UncleJS/tool_osTUI/internal/core"
	"github.com/UncleJS/tool_osTUI/internal/state"
	"github.com/UncleJS/tool_osTUI/internal/tabs/placeholder"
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
	m.Update(key("t"))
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
