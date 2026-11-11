// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 UncleJS

package logs

import (
	"fmt"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"

	"github.com/UncleJS/tool_osTUI/internal/collect/journal"
	"github.com/UncleJS/tool_osTUI/internal/timefmt"
	"github.com/UncleJS/tool_osTUI/internal/ui"
)

const timeW = 19 // len("2006-01-02 15:04:05")

// View renders the tab at exactly w×h.
func (t *Tab) View(w, h int) string {
	t.lastView = time.Now()
	if w < 1 || h < 1 {
		return ""
	}
	if t.mode == modeDetail {
		return ui.FitBlock(t.detailView(w, h), w, h)
	}
	lines := []string{t.filterBar(w), t.statusLine(w), t.header(w)}
	listH := max(0, h-len(lines))
	if t.mode == modeLevels {
		lines = append(lines, t.levelPicker(w, listH))
	} else {
		lines = append(lines, t.list(w, listH))
	}
	return ui.FitBlock(strings.Join(lines, "\n"), w, h)
}

func (t *Tab) levelColor(p int) lipgloss.Style {
	th := t.c.Theme
	switch {
	case p <= 3:
		return th.C(th.Crit)
	case p == 4:
		return th.C(th.Warn)
	case p == 5:
		return th.C(th.Info)
	case p == 6:
		return th.S()
	default:
		return th.C(th.Muted)
	}
}

func (t *Tab) filterBar(w int) string {
	th := t.c.Theme
	lv := t.q.Levels
	if t.mode == modeLevels {
		lv = t.pending
	}
	var dots strings.Builder
	for p := 0; p <= 7; p++ {
		if lv.Has(p) {
			dots.WriteString(t.levelColor(p).Bold(true).Render(strconv.Itoa(p)))
		} else {
			dots.WriteString(th.Dim("·"))
		}
	}
	val := func(s string) string { return th.S().Render(s) }
	seg := func(label, v string) string { return th.Dim(label+" ") + v }
	unit := "any"
	if t.q.Unit != "" {
		unit = t.q.Unit
	}
	search := th.Dim("none")
	if t.q.Grep != "" {
		search = th.C(th.Accent).Render(strconv.Quote(t.q.Grep))
	}
	follow := th.Dim("off")
	if t.follow {
		follow = th.C(th.Ok).Bold(true).Render("on")
	}
	count := val(strconv.Itoa(len(t.rows)))
	if len(t.rows) != len(t.raw) {
		count += th.Dim("/" + strconv.Itoa(len(t.raw)))
	}
	parts := []string{
		seg("levels", dots.String()+" "+val(lv.String())),
		seg("scope", val(t.q.Scope.String())),
		seg("unit", val(unit)),
		seg("since", val(t.q.Since.String())),
		seg("search", search),
		seg("follow", follow),
		count + th.Dim(" entries"),
	}
	return ui.PadRight(" "+strings.Join(parts, th.Dim("  │ ")), w)
}

func (t *Tab) statusLine(w int) string {
	th := t.c.Theme
	if t.mode == modeUnit || t.mode == modeSearch {
		t.input.Width = max(1, w-ansi.StringWidth(t.input.Prompt)-3)
		return ui.PadRight(" "+t.input.View(), w)
	}
	var parts []string
	if t.flash != "" && time.Since(t.flashAt) < flashFor {
		parts = append(parts, th.C(th.Info).Render(t.flash))
	}
	if t.loading {
		parts = append(parts, th.C(th.Info).Render("loading…"))
	}
	if t.err != nil {
		parts = append(parts, th.C(th.Crit).Render("⚠ "+oneLine(t.err.Error())))
	}
	if t.warn != "" {
		parts = append(parts, th.C(th.Warn).Render("⚠ "+t.warn))
	}
	if t.loaded && t.err == nil {
		info := "updated " + timefmt.Local(t.at) + fmt.Sprintf(" in %.2fs", t.took.Seconds())
		if t.truncated {
			info += fmt.Sprintf(" · latest %d only", t.limit())
		}
		if t.follow {
			info += " · following"
		}
		parts = append(parts, th.Dim(info))
	}
	if !t.loaded && !t.loading && len(parts) == 0 {
		parts = append(parts, th.Dim("waiting…"))
	}
	return ui.PadRight(" "+strings.Join(parts, th.Dim(" · ")), w)
}

func (t *Tab) srcW(w int) int { return min(28, max(8, w/6)) }

func (t *Tab) header(w int) string {
	th := t.c.Theme
	h := ui.PadRight("TIME", timeW) + " " + ui.PadRight("LEVEL", 6) + " " + ui.PadRight("SOURCE", t.srcW(w)) + " MESSAGE"
	return th.C(th.Accent).Bold(true).Render(ui.PadRight(h, w))
}

// list renders only the visible window of rows.
func (t *Tab) list(w, h int) string {
	th := t.c.Theme
	t.page = h
	if h <= 0 {
		return ""
	}
	if len(t.rows) == 0 {
		msg := "  (no entries match the filters)"
		if !t.loaded {
			msg = "  loading…"
		}
		return th.Dim(msg)
	}
	if t.cur < t.off {
		t.off = t.cur
	}
	if t.cur >= t.off+h {
		t.off = t.cur - h + 1
	}
	if t.off > max(0, len(t.rows)-h) {
		t.off = max(0, len(t.rows)-h)
	}
	srcW := t.srcW(w)
	msgW := max(1, w-timeW-6-srcW-3)
	out := make([]string, 0, h)
	for i := t.off; i < len(t.rows) && len(out) < h; i++ {
		e := &t.raw[t.rows[i]]
		ts := ui.PadRight(timefmt.Local(e.Time), timeW)
		lvl := ui.PadRight(journal.LevelName(e.Priority), 6)
		src := ui.PadRight(clean(e.Source(), srcW*4), srcW)
		msg := ui.Truncate(clean(e.Message, msgW*4+8), msgW)
		zone := ui.RowZone{Row: i, Cursor: t.cur}
		if i == t.cur {
			out = append(out, ui.Mark(zone, th.Selected().Render(ui.PadRight(ts+" "+lvl+" "+src+" "+msg, w))))
			continue
		}
		out = append(out, ui.Mark(zone, th.Dim(ts)+" "+t.levelColor(e.Priority).Render(lvl)+" "+th.C(th.Accent).Render(src)+" "+t.levelMsgStyle(e.Priority).Render(msg)))
	}
	return strings.Join(out, "\n")
}

func (t *Tab) levelMsgStyle(p int) lipgloss.Style {
	if p == 6 || p == 5 {
		return t.c.Theme.S()
	}
	return t.levelColor(p)
}

func (t *Tab) levelPicker(w, h int) string {
	th := t.c.Theme
	lines := []string{th.Bold("Levels"), th.Dim("0-7 toggle · a all · p preset · enter apply · esc cancel"), ""}
	for p := 0; p <= 7; p++ {
		box := th.Dim("[ ]")
		if t.pending.Has(p) {
			box = th.C(th.Ok).Render("[x]")
		}
		lines = append(lines, box+" "+th.C(th.Accent).Render(strconv.Itoa(p))+" "+t.levelColor(p).Render(journal.LevelName(p)))
	}
	if t.flash != "" && time.Since(t.flashAt) < flashFor {
		lines = append(lines, "", th.C(th.Warn).Render(t.flash))
	}
	box := lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).BorderForeground(th.Accent).Padding(0, 2).
		Render(strings.Join(lines, "\n"))
	return lipgloss.Place(w, max(1, h), lipgloss.Left, lipgloss.Top, box)
}

func (t *Tab) detailView(w, h int) string {
	th := t.c.Theme
	e := t.detail
	vpH := max(1, h-1)
	if t.detailW != w {
		t.vp.SetContent(t.detailContent(w))
		t.detailW = w
	}
	t.vp.Width, t.vp.Height = w, vpH
	title := fmt.Sprintf(" %s  %s  %s", timefmt.Local(e.Time), journal.LevelName(e.Priority), clean(e.Source(), 200))
	pct := fmt.Sprintf("%3.0f%%  esc close ", t.vp.ScrollPercent()*100)
	head := th.C(th.Accent).Bold(true).Render(ui.PadRight(title, max(1, w-ansi.StringWidth(pct)))) + th.Dim(pct)
	return head + "\n" + ui.FitBlock(t.vp.View(), w, vpH)
}

// detailContent lists MESSAGE first, then every field sorted by name.
func (t *Tab) detailContent(w int) string {
	th := t.c.Theme
	e := t.detail
	names := e.FieldNames()
	keyW := 8
	for _, n := range names {
		keyW = max(keyW, len(n))
	}
	keyW = min(keyW, max(8, w/3))
	valW := max(10, w-keyW-2)
	var b strings.Builder
	b.WriteString(th.Bold("MESSAGE") + "\n")
	for _, l := range strings.Split(ansi.Wrap(cleanMulti(e.Message), max(10, w-2), ""), "\n") {
		b.WriteString(" " + t.levelMsgStyle(e.Priority).Render(l) + "\n")
	}
	b.WriteString("\n" + th.Bold(fmt.Sprintf("FIELDS (%d)", len(names))) + "\n")
	for _, n := range names {
		val := ansi.Wrap(strings.TrimRight(cleanMulti(e.Fields[n]), "\n"), valW, "")
		for i, l := range strings.Split(val, "\n") {
			k := ""
			if i == 0 {
				k = n
			}
			b.WriteString(th.C(th.Accent).Render(ui.PadRight(k, keyW)) + "  " + th.S().Render(l) + "\n")
		}
	}
	return strings.TrimRight(b.String(), "\n")
}

// clean makes s safe for a single list cell: ANSI sequences and control
// characters are removed, line breaks become " ↵ ". At most limit bytes of
// input are considered (long messages are truncated anyway).
func clean(s string, limit int) string {
	if limit > 0 && len(s) > limit {
		for limit > 0 && !utf8.RuneStart(s[limit]) {
			limit--
		}
		s = s[:limit]
	}
	if !needsClean(s) {
		return s
	}
	s = ansi.Strip(s)
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		switch {
		case r == '\n':
			b.WriteString(" ↵ ")
		case r == '\t':
			b.WriteByte(' ')
		case r < 0x20 || r == 0x7f || (r >= 0x80 && r < 0xa0):
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

// cleanMulti is clean for multi-line text: newlines are kept, tabs expand.
func cleanMulti(s string) string {
	if !needsClean(s) {
		return s
	}
	s = ansi.Strip(s)
	var b strings.Builder
	for _, r := range s {
		switch {
		case r == '\n':
			b.WriteByte('\n')
		case r == '\t':
			b.WriteString("    ")
		case r < 0x20 || r == 0x7f || (r >= 0x80 && r < 0xa0):
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

func needsClean(s string) bool {
	for i := 0; i < len(s); i++ {
		if c := s[i]; c < 0x20 || c == 0x7f || c == 0xc2 {
			return true
		}
	}
	return false
}

func oneLine(s string) string { return clean(s, 0) }
