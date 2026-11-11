// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 UncleJS

// Package placeholder is a stand-in tab for views not built yet.
package placeholder

import (
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/UncleJS/tool_osTUI/internal/core"
	"github.com/UncleJS/tool_osTUI/internal/ui"
)

// Tab shows a "coming soon" note.
type Tab struct {
	ctx         *core.Ctx
	title, note string
}

// New returns a placeholder tab.
func New(c *core.Ctx, title, note string) *Tab { return &Tab{ctx: c, title: title, note: note} }

func (t *Tab) Title() string          { return t.title }
func (t *Tab) Init() tea.Cmd          { return nil }
func (t *Tab) Update(tea.Msg) tea.Cmd { return nil }
func (t *Tab) Capturing() bool        { return false }
func (t *Tab) Help() []core.KeyHelp   { return nil }

// View centres the note.
func (t *Tab) View(w, h int) string {
	th := t.ctx.Theme
	msg := th.Bold(t.title) + "\n\n" + th.Dim(t.note)
	return ui.FitBlock(lipgloss.Place(w, h, lipgloss.Center, lipgloss.Center, msg), w, h)
}
