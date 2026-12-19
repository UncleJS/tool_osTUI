// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 UncleJS

package ui

import (
	"strings"

	"github.com/charmbracelet/x/ansi"
)

// Column describes one table column. Width 0 means "flex": flex columns share
// the space left after fixed columns.
type Column struct {
	Title string
	Width int
	Right bool // right-align (numbers)
}

// Table is a scrollable, selectable table that renders to an exact w×h.
// Cells may contain SGR styling (lipgloss output); the selected row is
// re-styled as a whole. As a backstop against terminal escape injection,
// View keeps only SGR sequences in cells and neutralises every other escape
// and control character (see sanitizeStyled); cell data should still be
// sanitized where it is collected (Sanitize).
type Table struct {
	Cols   []Column
	Rows   [][]string
	Cursor int
	// FocusKey, when set, is sent before a mouse click on a row so a tab
	// with several tables focuses this one first. Tabs set it only on the
	// tables that are not focused.
	FocusKey string

	offset int
	pageH  int
}

// SetRows replaces the rows and keeps the cursor in range.
func (t *Table) SetRows(rows [][]string) {
	t.Rows = rows
	t.clamp()
}

// Selected returns the cursor index, or -1 when the table is empty.
func (t *Table) Selected() int {
	if len(t.Rows) == 0 {
		return -1
	}
	return t.Cursor
}

// Move shifts the cursor by delta rows.
func (t *Table) Move(delta int) {
	t.Cursor += delta
	t.clamp()
}

func (t *Table) clamp() {
	if t.Cursor >= len(t.Rows) {
		t.Cursor = len(t.Rows) - 1
	}
	if t.Cursor < 0 {
		t.Cursor = 0
	}
}

// HandleKey applies navigation keys (↑↓ j k pgup pgdown home end g G).
// It reports whether the key was consumed.
func (t *Table) HandleKey(k string) bool {
	page := max(1, t.pageH-1)
	switch k {
	case "up", "k":
		t.Move(-1)
	case "down", "j":
		t.Move(1)
	case "pgup", "ctrl+u":
		t.Move(-page)
	case "pgdown", "ctrl+d", " ":
		t.Move(page)
	case "home", "g":
		t.Cursor = 0
	case "end", "G":
		t.Cursor = len(t.Rows) - 1
		t.clamp()
	default:
		return false
	}
	return true
}

// View renders the header and the visible rows in exactly w×h cells.
func (t *Table) View(th *Theme, w, h int) string {
	if h < 1 || w < 1 {
		return ""
	}
	widths := t.widths(w)
	var lines []string
	var hdr []string
	for i, c := range t.Cols {
		hdr = append(hdr, align(c.Title, widths[i], c.Right))
	}
	lines = append(lines, th.C(th.Accent).Bold(true).Render(strings.Join(hdr, " ")))

	t.pageH = h - 1
	if t.Cursor < t.offset {
		t.offset = t.Cursor
	}
	if t.pageH > 0 && t.Cursor >= t.offset+t.pageH {
		t.offset = t.Cursor - t.pageH + 1
	}
	if t.offset > max(0, len(t.Rows)-t.pageH) {
		t.offset = max(0, len(t.Rows)-t.pageH)
	}
	for i := t.offset; i < len(t.Rows) && len(lines) < h; i++ {
		var cells []string
		for j, c := range t.Cols {
			v := ""
			if j < len(t.Rows[i]) {
				v = sanitizeStyled(t.Rows[i][j])
			}
			if i == t.Cursor {
				v = ansi.Strip(v)
			}
			cells = append(cells, align(v, widths[j], c.Right))
		}
		line := strings.Join(cells, " ")
		if i == t.Cursor {
			line = th.Selected().Render(PadRight(line, w))
		}
		lines = append(lines, Mark(RowZone{Row: i, Cursor: t.Cursor, FocusKey: t.FocusKey}, line))
	}
	if len(t.Rows) == 0 && h > 1 {
		lines = append(lines, th.Dim("  (no rows)"))
	}
	return FitBlock(strings.Join(lines, "\n"), w, h)
}

func (t *Table) widths(w int) []int {
	widths := make([]int, len(t.Cols))
	fixed, flex := 0, 0
	for i, c := range t.Cols {
		widths[i] = c.Width
		fixed += c.Width
		if c.Width == 0 {
			flex++
		}
	}
	gaps := max(0, len(t.Cols)-1)
	if flex > 0 {
		rest := max(0, w-fixed-gaps)
		each := rest / flex
		for i, c := range t.Cols {
			if c.Width == 0 {
				widths[i] = max(1, each)
			}
		}
	}
	return widths
}

func align(s string, w int, right bool) string {
	if right {
		return PadLeft(s, w)
	}
	return PadRight(s, w)
}

// ScrollStatus returns "cursor+1/len" for footers.
func (t *Table) ScrollStatus() string {
	if len(t.Rows) == 0 {
		return "0/0"
	}
	return itoa(t.Cursor+1) + "/" + itoa(len(t.Rows))
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b [20]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	return string(b[i:])
}
