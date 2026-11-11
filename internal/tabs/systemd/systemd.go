// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 UncleJS

// Package systemdtab is the systemd tab: boot time and reboot status,
// failed units and timers of the system and user managers, the slowest
// units at boot, and a journal pane for the selected unit.
package systemdtab

import (
	"context"
	"fmt"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/UncleJS/tool_osTUI/internal/collect/systemd"
	"github.com/UncleJS/tool_osTUI/internal/core"
	"github.com/UncleJS/tool_osTUI/internal/timefmt"
	"github.com/UncleJS/tool_osTUI/internal/ui"
)

// JournalLines is how many journal lines the detail pane loads.
const JournalLines = 30

type section int

const (
	secFailed section = iota
	secTimers
	secBlame
)

var sectionNames = [...]string{"Failed", "Timers", "Blame"}
var sectionKeys = [...]string{"f", "t", "b"}

// scopeFilter cycles all → system → user.
type scopeFilter int

const (
	scopeAll scopeFilter = iota
	scopeSystem
	scopeUser
)

func (s scopeFilter) String() string { return [...]string{"all", "system", "user"}[s] }

func (s scopeFilter) allows(sc systemd.Scope) bool {
	switch s {
	case scopeSystem:
		return sc == systemd.System
	case scopeUser:
		return sc == systemd.User
	}
	return true
}

type unitRef struct {
	Scope systemd.Scope
	Unit  string
}

type journalResult struct {
	lines   []string
	err     error
	loading bool
}

type journalMsg struct {
	ref   unitRef
	lines []string
	err   error
}

// Tab is the systemd tab.
type Tab struct {
	ctx      *core.Ctx
	now      func() time.Time
	focus    section
	focusSet bool
	scope    scopeFilter
	showHC   bool // show podman healthcheck timers

	tables [3]*ui.Table
	failed []systemd.Unit
	timers []systemd.Timer
	blame  []systemd.BlameEntry
	hidden int // healthcheck timers hidden

	detail   bool
	detailOf unitRef
	jOffset  int // first journal line shown; -1 = follow the end
	jPage    int
	journals map[unitRef]journalResult
}

// NewTab creates the systemd tab.
func NewTab(c *core.Ctx) core.Tab {
	t := &Tab{ctx: c, now: time.Now, journals: map[unitRef]journalResult{}, jOffset: -1}
	for i := range t.tables {
		t.tables[i] = &ui.Table{}
	}
	return t
}

func (t *Tab) Title() string   { return "systemd" }
func (t *Tab) Init() tea.Cmd   { return nil }
func (t *Tab) Capturing() bool { return false }

// Help lists the tab keys.
func (t *Tab) Help() []core.KeyHelp {
	return []core.KeyHelp{
		{Key: "f/t/b", Desc: "failed/timers/blame"},
		{Key: "s", Desc: "scope all/system/user"},
		{Key: "a", Desc: "show/hide healthcheck timers"},
		{Key: "enter", Desc: "journal of unit"},
		{Key: "esc", Desc: "close journal"},
		{Key: "↑↓", Desc: "move/scroll"},
	}
}

// Update handles keys (only when active) and journal results.
func (t *Tab) Update(msg tea.Msg) tea.Cmd {
	switch m := msg.(type) {
	case journalMsg:
		t.journals[m.ref] = journalResult{lines: m.lines, err: m.err}
		return nil
	case tea.KeyMsg:
		return t.key(m.String())
	}
	return nil
}

func (t *Tab) key(k string) tea.Cmd {
	t.rebuild()
	if t.detail {
		return t.journalKey(k)
	}
	switch k {
	case "f", "t", "b":
		for i, s := range sectionKeys {
			if s == k {
				t.focus = section(i)
			}
		}
		t.focusSet = true
		return nil
	case "s":
		t.scope = (t.scope + 1) % 3
		t.rebuild()
		return nil
	case "a":
		t.showHC = !t.showHC
		t.rebuild()
		return nil
	case "enter":
		if ref, ok := t.selectedUnit(); ok {
			return t.openJournal(ref)
		}
		return nil
	}
	t.tables[t.focus].HandleKey(k)
	return nil
}

func (t *Tab) journalKey(k string) tea.Cmd {
	r := t.journals[t.detailOf]
	n := len(r.lines)
	page := max(1, t.jPage-1)
	maxOff := max(0, n-t.jPage)
	off := t.jOffset
	if off < 0 {
		off = maxOff
	}
	switch k {
	case "esc", "enter":
		t.detail = false
		return nil
	case "up", "k":
		off--
	case "down", "j":
		off++
	case "pgup", "ctrl+u":
		off -= page
	case "pgdown", "ctrl+d", " ":
		off += page
	case "home", "g":
		off = 0
	case "end", "G":
		off = maxOff
	case "f", "t", "b":
		t.detail = false
		return t.key(k)
	}
	off = min(max(0, off), maxOff)
	if off == maxOff {
		t.jOffset = -1
	} else {
		t.jOffset = off
	}
	return nil
}

// selectedUnit is the unit whose journal enter opens: the failed unit, the
// unit a timer activates (falling back to the timer), or a blame entry
// (blame is the system manager's boot).
func (t *Tab) selectedUnit() (unitRef, bool) {
	i := t.tables[t.focus].Selected()
	switch t.focus {
	case secFailed:
		if i >= 0 && i < len(t.failed) {
			return unitRef{t.failed[i].Scope, t.failed[i].Name}, true
		}
	case secTimers:
		if i >= 0 && i < len(t.timers) {
			u := t.timers[i].Activates
			if u == "" {
				u = t.timers[i].Unit
			}
			return unitRef{t.timers[i].Scope, u}, true
		}
	case secBlame:
		if i >= 0 && i < len(t.blame) {
			return unitRef{systemd.System, t.blame[i].Unit}, true
		}
	}
	return unitRef{}, false
}

func (t *Tab) openJournal(ref unitRef) tea.Cmd {
	t.detail, t.detailOf, t.jOffset = true, ref, -1
	if r, ok := t.journals[ref]; ok && r.loading {
		return nil
	}
	old := t.journals[ref]
	t.journals[ref] = journalResult{lines: old.lines, err: old.err, loading: true}
	run := t.ctx.Run
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		lines, err := systemd.Journal(ctx, run, ref.Scope, ref.Unit, JournalLines)
		return journalMsg{ref: ref, lines: lines, err: err}
	}
}

func (t *Tab) snapshot() (core.Item[systemd.Snapshot], bool) {
	return core.Get[systemd.Snapshot](t.ctx.Store, systemd.Key)
}

// rebuild refreshes the displayed lists from the store, keeping each
// table's selection on the same unit.
func (t *Tab) rebuild() {
	it, ok := t.snapshot()
	if !ok {
		return
	}
	s := it.Value
	if !t.focusSet {
		// Open on failures when there are any, otherwise on the timers.
		t.focus = secTimers
		if len(s.Failed) > 0 {
			t.focus = secFailed
		}
		t.focusSet = true
	}

	old := failedIDs(t.failed)
	t.failed = nil
	for _, u := range s.Failed {
		if t.scope.allows(u.Scope) {
			t.failed = append(t.failed, u)
		}
	}
	keep(t.tables[secFailed], old, failedIDs(t.failed))

	old = timerIDs(t.timers)
	t.timers, t.hidden = nil, 0
	for _, tm := range s.Timers {
		if !t.scope.allows(tm.Scope) {
			continue
		}
		if tm.Healthcheck && !t.showHC {
			t.hidden++
			continue
		}
		t.timers = append(t.timers, tm)
	}
	keep(t.tables[secTimers], old, timerIDs(t.timers))

	old = blameIDs(t.blame)
	t.blame = nil
	if t.scope != scopeUser {
		t.blame = s.Blame
	}
	keep(t.tables[secBlame], old, blameIDs(t.blame))
}

func failedIDs(us []systemd.Unit) []string {
	out := make([]string, len(us))
	for i, u := range us {
		out[i] = string(u.Scope) + "/" + u.Name
	}
	return out
}

func timerIDs(ts []systemd.Timer) []string {
	out := make([]string, len(ts))
	for i, tm := range ts {
		out[i] = string(tm.Scope) + "/" + tm.Unit
	}
	return out
}

func blameIDs(bs []systemd.BlameEntry) []string {
	out := make([]string, len(bs))
	for i, b := range bs {
		out[i] = b.Unit
	}
	return out
}

// keep resizes tb to len(newIDs) rows and keeps the cursor on the same item
// (or the same index when that item is gone).
func keep(tb *ui.Table, oldIDs, newIDs []string) {
	prev := ""
	if i := tb.Selected(); i >= 0 && i < len(oldIDs) {
		prev = oldIDs[i]
	}
	cur := tb.Cursor
	if len(tb.Rows) != len(newIDs) {
		tb.Rows = make([][]string, len(newIDs))
	}
	tb.Cursor = cur
	for i, id := range newIDs {
		if id == prev {
			tb.Cursor = i
			break
		}
	}
	tb.Move(0)
}

// localTime is local "yyyy-MM-dd HH:mm:ss", or "-" for an unset time.
func localTime(at time.Time) string {
	if at.IsZero() {
		return "-"
	}
	return timefmt.Local(at)
}

// View renders the tab at exactly w×h.
func (t *Tab) View(w, h int) string {
	th := t.ctx.Theme
	it, ok := t.snapshot()
	if !ok {
		return ui.FitBlock(" "+th.Dim("collecting systemd state…"), w, h)
	}
	t.rebuild()
	s := it.Value
	now := t.now()

	head := []string{
		" " + t.bootLine(s.Boot),
		" " + t.rebootLine(s.Reboot, now),
		t.sectionBar(w),
	}
	var errs []string
	if it.Err != nil {
		errs = append(errs, it.Err.Error())
	}
	if s.SystemErr != "" {
		errs = append(errs, "system: "+s.SystemErr)
	}
	if s.UserErr != "" {
		errs = append(errs, "user: "+s.UserErr)
	}
	if s.BlameErr != "" && t.focus == secBlame {
		errs = append(errs, "blame: "+s.BlameErr)
	}
	if len(errs) > 0 {
		head = append(head, " "+th.C(th.Crit).Render(strings.Join(errs, "; ")))
	}
	bodyH := h - len(head)
	if bodyH < 2 {
		return ui.FitBlock(strings.Join(head, "\n"), w, h)
	}
	var body string
	if t.detail {
		body = t.journalView(w, bodyH)
	} else {
		t.fill(w, now)
		body = t.tables[t.focus].View(th, w, bodyH)
	}
	return ui.FitBlock(strings.Join(head, "\n")+"\n"+body, w, h)
}

func (t *Tab) bootLine(b systemd.Boot) string {
	th := t.ctx.Theme
	line := th.Bold("boot ")
	if !b.Finished {
		return line + th.C(th.Warn).Render(systemd.BootString(b))
	}
	line += th.S().Render(systemd.FormatDur(b.Total))
	if len(b.Parts) > 0 {
		parts := make([]string, 0, len(b.Parts))
		for _, p := range b.Parts {
			parts = append(parts, th.S().Render(systemd.FormatDur(p.Dur))+th.Dim(" "+p.Name))
		}
		line += th.Dim(" = ") + strings.Join(parts, th.Dim(" + "))
	}
	return line
}

func (t *Tab) rebootLine(r systemd.Reboot, now time.Time) string {
	th := t.ctx.Theme
	line := th.Bold("reboot ")
	switch {
	case r.Needed:
		line += th.C(th.Warn).Bold(true).Render("needed") + th.Dim(" · ") + th.C(th.Warn).Render(r.Reason)
	case r.Source != "":
		line += th.C(th.Ok).Render("not needed")
		if r.Running != "" {
			line += th.Dim(" · running " + r.Running)
		}
	default:
		line += th.Dim("unknown")
	}
	if r.Source != "" {
		line += th.Dim(" · via " + r.Source)
	}
	if !r.Checked.IsZero() {
		line += th.Dim(" · checked " + timefmt.Ago(now, r.Checked))
	}
	if r.Err != "" {
		line += th.Dim(" · ") + th.C(th.Warn).Render(r.Err)
	}
	return line
}

func (t *Tab) sectionBar(w int) string {
	th := t.ctx.Theme
	counts := []string{fmt.Sprint(len(t.failed)), fmt.Sprint(len(t.timers)), fmt.Sprint(len(t.blame))}
	var parts []string
	for i, name := range sectionNames {
		label := fmt.Sprintf("[%s] %s %s", sectionKeys[i], name, counts[i])
		switch {
		case section(i) == t.focus:
			parts = append(parts, th.Selected().Render(" "+label+" "))
		case section(i) == secFailed && len(t.failed) > 0:
			parts = append(parts, th.C(th.Crit).Bold(true).Render(" "+label+" "))
		default:
			parts = append(parts, th.Dim(" "+label+" "))
		}
	}
	extra := th.Dim("  [s] scope ") + th.C(th.Accent).Render(t.scope.String())
	switch {
	case t.hidden > 0:
		extra += th.Dim(fmt.Sprintf("  [a] %d healthcheck timers hidden", t.hidden))
	case t.showHC:
		extra += th.Dim("  [a] hide healthcheck timers")
	}
	return ui.PadRight(" "+strings.Join(parts, " ")+extra, w)
}

func scopeCell(th *ui.Theme, s systemd.Scope) string {
	if s == systemd.User {
		return th.C(th.Info).Render(string(s))
	}
	return th.C(th.Accent).Render(string(s))
}

// fill sets the rows of the focused table for width w.
func (t *Tab) fill(w int, now time.Time) {
	th := t.ctx.Theme
	tb := t.tables[t.focus]
	cur := tb.Cursor
	mid, wide := w >= 80, w >= 120
	var rows [][]string
	switch t.focus {
	case secFailed:
		tb.Cols = []ui.Column{{Title: "SCOPE", Width: 6}, {Title: "UNIT"}}
		if mid {
			tb.Cols = append(tb.Cols, ui.Column{Title: "DESCRIPTION"})
		}
		tb.Cols = append(tb.Cols, ui.Column{Title: "STATE", Width: 14})
		if mid {
			tb.Cols = append(tb.Cols, ui.Column{Title: "SINCE", Width: 19})
		}
		tb.Cols = append(tb.Cols, ui.Column{Title: "AGO", Width: 10})
		for _, u := range t.failed {
			row := []string{scopeCell(th, u.Scope), th.S().Render(u.Name)}
			if mid {
				row = append(row, th.Dim(u.Description))
			}
			row = append(row, th.C(th.Crit).Bold(true).Render(u.Active+"/"+u.Sub))
			if mid {
				row = append(row, th.S().Render(localTime(u.Since)))
			}
			row = append(row, th.Dim(systemd.Relative(now, u.Since)))
			rows = append(rows, row)
		}
	case secTimers:
		tb.Cols = []ui.Column{{Title: "SCOPE", Width: 6}, {Title: "TIMER"}}
		if mid {
			tb.Cols = append(tb.Cols, ui.Column{Title: "NEXT", Width: 19})
		}
		tb.Cols = append(tb.Cols, ui.Column{Title: "LEFT", Width: 10})
		if wide {
			tb.Cols = append(tb.Cols, ui.Column{Title: "LAST", Width: 19})
		}
		if mid {
			tb.Cols = append(tb.Cols, ui.Column{Title: "PASSED", Width: 10})
		}
		if wide {
			tb.Cols = append(tb.Cols, ui.Column{Title: "ACTIVATES"})
		}
		for _, tm := range t.timers {
			left := th.Dim("-")
			if !tm.Next.IsZero() {
				left = th.C(th.Info).Render(systemd.Relative(now, tm.Next))
			}
			name := th.S().Render(tm.Unit)
			if tm.Active != "" && tm.Active != "active" {
				name += th.C(th.Warn).Render(" (" + tm.Active + ")")
			}
			row := []string{scopeCell(th, tm.Scope), name}
			if mid {
				row = append(row, th.S().Render(localTime(tm.Next)))
			}
			row = append(row, left)
			if wide {
				row = append(row, th.Dim(localTime(tm.Last)))
			}
			if mid {
				row = append(row, th.Dim(systemd.Relative(now, tm.Last)))
			}
			if wide {
				row = append(row, th.Dim(tm.Activates))
			}
			rows = append(rows, row)
		}
	case secBlame:
		tb.Cols = []ui.Column{{Title: "TIME", Width: 9, Right: true}, {Title: "UNIT (system boot, slowest first)"}}
		var top time.Duration
		if len(t.blame) > 0 {
			top = t.blame[0].Dur
		}
		for _, b := range t.blame {
			d := th.S().Render(systemd.FormatDur(b.Dur))
			if top > 0 && b.Dur*2 >= top {
				d = th.C(th.Warn).Render(systemd.FormatDur(b.Dur))
			}
			rows = append(rows, []string{d, th.S().Render(b.Unit)})
		}
	}
	tb.SetRows(rows)
	tb.Cursor = cur
	tb.Move(0)
}

// journalLine shows the short-iso timestamp in local yyyy-MM-dd HH:mm:ss.
func journalLine(l string) string {
	ts, rest, ok := strings.Cut(l, " ")
	if !ok {
		return l
	}
	at, err := time.Parse("2006-01-02T15:04:05-07:00", ts)
	if err != nil {
		if at, err = time.Parse("2006-01-02T15:04:05-0700", ts); err != nil {
			return l
		}
	}
	return timefmt.Local(at) + " " + rest
}

func (t *Tab) journalView(w, h int) string {
	th := t.ctx.Theme
	ref := t.detailOf
	r := t.journals[ref]
	title := " " + th.Bold("journal ") + scopeCell(th, ref.Scope) + " " + th.S().Render(ref.Unit)
	status := ""
	switch {
	case r.loading:
		status = th.Dim("loading…")
	case r.err != nil:
		status = th.C(th.Crit).Render(r.err.Error())
	case len(r.lines) == 0:
		status = th.Dim("no entries")
	default:
		status = th.Dim(fmt.Sprintf("last %d lines", len(r.lines)))
	}
	lines := []string{title + th.Dim("  ·  ") + status + th.Dim("  ·  esc closes")}
	t.jPage = max(1, h-1)
	off := t.jOffset
	maxOff := max(0, len(r.lines)-t.jPage)
	if off < 0 || off > maxOff {
		off = maxOff
	}
	for i := off; i < len(r.lines) && len(lines) < h; i++ {
		lines = append(lines, " "+th.S().Render(journalLine(r.lines[i])))
	}
	return ui.FitBlock(strings.Join(lines, "\n"), w, h)
}
