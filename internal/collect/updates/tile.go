// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 UncleJS

package updates

import (
	"fmt"
	"strings"
	"time"

	"github.com/charmbracelet/x/ansi"

	"github.com/UncleJS/tool_osTUI/internal/core"
	"github.com/UncleJS/tool_osTUI/internal/timefmt"
	"github.com/UncleJS/tool_osTUI/internal/ui"
)

// DashTile is the dashboard tile: per-source counts (security in the crit
// colour, ✗ for a failed source), the last check time, and "checking…".
func DashTile(c *core.Ctx) core.DashTile {
	return core.DashTile{Title: "Updates", Body: func(w, h int) string {
		return tileBody(c, w, h, time.Now())
	}}
}

func tileBody(c *core.Ctx, w, h int, now time.Time) string {
	th := c.Theme
	if w <= 0 || h <= 0 {
		return ""
	}
	it, ok := core.Get[Snapshot](c.Store, Key)
	if !ok {
		return th.Dim("loading…")
	}
	s := it.Value

	var cells []string
	for _, name := range SourceNames() {
		r, ok := s.Source(name)
		cells = append(cells, th.Dim(name)+" "+SourceBadge(th, r, ok))
	}
	src := packCells(cells, w, "  ")

	var status, compact []string
	switch {
	case s.Running:
		status = []string{th.C(th.Info).Render("⟳ checking…")}
		if !s.LastChecked.IsZero() {
			status[0] += th.Dim(" last " + timefmt.Ago(now, s.LastChecked))
		}
		compact = status
	case s.LastChecked.IsZero():
		status = []string{th.Dim("never checked · press u")}
		compact = status
	default:
		ago := timefmt.Ago(now, s.LastChecked)
		full := "last checked: " + timefmt.Local(s.LastChecked) + " (" + ago + ")"
		if ansi.StringWidth(full) <= w {
			status = []string{th.Dim(full)}
		} else {
			status = []string{th.Dim("last checked: " + ago), th.Dim(timefmt.Local(s.LastChecked))}
		}
		compact = []string{th.Dim("checked " + ago)}
	}
	if s.LoadErr != "" {
		status = append(status, th.C(th.Crit).Render("✗ "+s.LoadErr))
	}
	if len(src)+len(status) > h {
		status = compact
	}
	if keep := h - len(status); len(src) > keep {
		src = src[:max(0, keep)]
	}
	lines := append(src, status...)
	if len(lines) > h {
		lines = lines[:h]
	}
	for i := range lines {
		lines[i] = ui.Truncate(lines[i], w)
	}
	return strings.Join(lines, "\n")
}

// SourceBadge renders a compact styled count for one source: "12 (3 sec)",
// "–" when skipped, "?" when never checked, with "✗" when the check failed.
func SourceBadge(th *ui.Theme, r SourceResult, ok bool) string {
	switch {
	case !ok:
		return th.Dim("?")
	case r.Skipped != "":
		return th.Dim("–")
	}
	var b strings.Builder
	if r.Failed() && r.Checked.IsZero() {
		b.WriteString(th.C(th.Crit).Render("✗"))
		return b.String()
	}
	col := th.Ok
	if r.Count > 0 {
		col = th.Warn
	}
	b.WriteString(th.C(col).Render(fmt.Sprint(r.Count)))
	if r.Security > 0 {
		b.WriteString(" " + th.C(th.Crit).Bold(true).Render(fmt.Sprintf("(%d sec)", r.Security)))
	}
	if r.Failed() {
		b.WriteString(th.C(th.Crit).Render(" ✗"))
	}
	return b.String()
}

// packCells joins styled cells into as few lines of at most w cells as
// possible (a cell wider than w gets its own line).
func packCells(cells []string, w int, sep string) []string {
	var lines []string
	cur := ""
	for _, c := range cells {
		switch {
		case cur == "":
			cur = c
		case ansi.StringWidth(cur)+len(sep)+ansi.StringWidth(c) <= w:
			cur += sep + c
		default:
			lines = append(lines, cur)
			cur = c
		}
	}
	if cur != "" {
		lines = append(lines, cur)
	}
	return lines
}
