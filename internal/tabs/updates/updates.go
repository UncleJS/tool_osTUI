// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 UncleJS

// Package updatestab is the Updates tab: a per-source summary and a table of
// every pending update (dnf, flatpak, firmware, container images).
package updatestab

import (
	"fmt"
	"strings"
	"time"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"

	"github.com/UncleJS/tool_osTUI/internal/collect/updates"
	"github.com/UncleJS/tool_osTUI/internal/core"
	"github.com/UncleJS/tool_osTUI/internal/timefmt"
	"github.com/UncleJS/tool_osTUI/internal/ui"
)

// sourceKeys maps filter keys to source names ("" = all).
var sourceKeys = map[string]string{
	"a": "",
	"d": updates.SrcDNF,
	"f": updates.SrcFlatpak,
	"w": updates.SrcFirmware,
	"c": updates.SrcContainers,
}

// Tab is the Updates tab.
type Tab struct {
	ctx    *core.Ctx
	table  ui.Table
	filter textinput.Model
	source string // "" = all sources
	now    func() time.Time
}

// NewTab creates the Updates tab.
func NewTab(c *core.Ctx) core.Tab {
	ti := textinput.New()
	ti.Prompt = "/ "
	ti.Placeholder = "filter: name, version, repo or type"
	ti.CharLimit = 128
	return &Tab{
		ctx:    c,
		filter: ti,
		now:    time.Now,
		table: ui.Table{Cols: []ui.Column{
			{Title: "SOURCE", Width: 10},
			{Title: "NAME", Width: 0},
			{Title: "FROM → TO", Width: 0},
			{Title: "REPO/ORIGIN", Width: 16},
			{Title: "TYPE", Width: 20},
		}},
	}
}

func (t *Tab) Title() string   { return "Updates" }
func (t *Tab) Init() tea.Cmd   { return nil }
func (t *Tab) Capturing() bool { return t.filter.Focused() }

// Help lists the tab's keys.
func (t *Tab) Help() []core.KeyHelp {
	return []core.KeyHelp{
		{Key: "↑↓/pgup/pgdn", Desc: "scroll"},
		{Key: "a/d/f/w/c", Desc: "all/dnf/flatpak/firmware/containers"},
		{Key: "/", Desc: "filter"},
		{Key: "esc", Desc: "clear filter"},
		{Key: "u", Desc: "check for updates now"},
	}
}

// Update handles keys (active tab only) and broadcast messages.
func (t *Tab) Update(msg tea.Msg) tea.Cmd {
	k, isKey := msg.(tea.KeyMsg)
	if !isKey {
		if t.filter.Focused() {
			var cmd tea.Cmd
			t.filter, cmd = t.filter.Update(msg)
			return cmd
		}
		return nil
	}
	if t.filter.Focused() {
		switch k.String() {
		case "esc", "enter":
			t.filter.Blur()
			return nil
		}
		before := t.filter.Value()
		var cmd tea.Cmd
		t.filter, cmd = t.filter.Update(k)
		if t.filter.Value() != before {
			t.table.Cursor = 0
		}
		return cmd
	}
	s := k.String()
	if src, ok := sourceKeys[s]; ok {
		if t.source != src {
			t.source = src
			t.table.Cursor = 0
		}
		return nil
	}
	switch s {
	case "/":
		return t.filter.Focus()
	case "esc":
		if t.filter.Value() != "" {
			t.filter.SetValue("")
		} else {
			t.source = ""
		}
		t.table.Cursor = 0
		return nil
	}
	t.table.HandleKey(s)
	return nil
}

// visible returns the items passing the source and text filters.
func (t *Tab) visible(s updates.Snapshot) []updates.Item {
	q := strings.ToLower(strings.TrimSpace(t.filter.Value()))
	var out []updates.Item
	for _, it := range s.Items() {
		if t.source != "" && it.Source != t.source {
			continue
		}
		if q != "" {
			hay := strings.ToLower(strings.Join([]string{it.Source, it.Name, it.From, it.To, it.Repo, it.Type}, " "))
			if !strings.Contains(hay, q) {
				continue
			}
		}
		out = append(out, it)
	}
	return out
}

// View renders the tab at exactly w×h.
func (t *Tab) View(w, h int) string {
	th := t.ctx.Theme
	it, ok := core.Get[updates.Snapshot](t.ctx.Store, updates.Key)
	s := it.Value
	now := t.now()

	items := t.visible(s)
	rows := make([][]string, 0, len(items))
	for _, i := range items {
		ver := i.To
		switch {
		case i.From != "" && i.From == i.To:
			// Flatpak updates are often a new commit of the same version.
			ver = i.To + th.Dim(" · new build")
		case i.From != "":
			ver = i.From + " → " + i.To
		}
		typ := i.Type
		if i.Security {
			typ = th.C(th.Crit).Render(typ)
		}
		rows = append(rows, []string{th.C(th.Accent).Render(i.Source), i.Name, ver, i.Repo, typ})
	}
	t.table.SetRows(rows)

	var lines []string
	lines = append(lines, t.header(s, ok, now))
	for _, name := range updates.SourceNames() {
		lines = append(lines, t.sourceRow(s, name, now))
	}
	lines = append(lines, t.filterBar(w))

	top := ui.FitBlock(strings.Join(lines, "\n"), w, min(len(lines), h))
	tableH := h - min(len(lines), h)
	if tableH <= 0 {
		return ui.FitBlock(top, w, h)
	}
	return ui.FitBlock(top+"\n"+t.table.View(th, w, tableH), w, h)
}

func (t *Tab) header(s updates.Snapshot, ok bool, now time.Time) string {
	th := t.ctx.Theme
	sep := th.Dim(" · ")
	parts := []string{" " + th.Bold("Updates")}
	if !ok {
		return parts[0] + sep + th.Dim("loading…")
	}
	total, sec := s.Total(), s.SecurityTotal()
	col := th.Ok
	if total > 0 {
		col = th.Warn
	}
	parts = append(parts, th.C(col).Bold(true).Render(fmt.Sprintf("%d pending", total)))
	if sec > 0 {
		parts = append(parts, th.C(th.Crit).Bold(true).Render(fmt.Sprintf("%d security", sec)))
	}
	if s.LastChecked.IsZero() {
		parts = append(parts, th.Dim("never checked"))
	} else {
		parts = append(parts, th.Dim("last checked: ")+th.S().Render(timefmt.Local(s.LastChecked))+th.Dim(" ("+timefmt.Ago(now, s.LastChecked)+")"))
	}
	if s.Running {
		parts = append(parts, th.C(th.Info).Bold(true).Render("⟳ checking…"))
	} else {
		parts = append(parts, th.Dim("press u to check now"))
	}
	if s.LoadErr != "" {
		parts = append(parts, th.C(th.Crit).Render("✗ "+s.LoadErr))
	}
	return strings.Join(parts, sep)
}

func (t *Tab) sourceRow(s updates.Snapshot, name string, now time.Time) string {
	th := t.ctx.Theme
	label := ui.PadRight(name, 11)
	if t.source == name {
		label = th.C(th.Accent).Bold(true).Render(label)
	} else {
		label = th.S().Render(label)
	}
	r, ok := s.Source(name)
	row := "  " + label
	switch {
	case !ok:
		row += th.Dim("not checked yet")
	case r.Skipped != "":
		row += th.Dim(ui.PadRight("–", 22)) + th.Dim("skipped: "+r.Skipped)
	default:
		col := th.Ok
		if r.Count > 0 {
			col = th.Warn
		}
		cnt := th.C(col).Render(ui.PadLeft(fmt.Sprint(r.Count), 5)) + th.Dim(" pending ")
		secTxt := ui.PadRight("", 11)
		if r.Security > 0 {
			secTxt = th.C(th.Crit).Bold(true).Render(ui.PadRight(fmt.Sprintf("%d security", r.Security), 11))
		} else if name == updates.SrcDNF || name == updates.SrcFirmware {
			secTxt = th.Dim(ui.PadRight("0 security", 11))
		}
		row += cnt + secTxt + "  "
		if r.Checked.IsZero() {
			row += th.Dim("never checked")
		} else {
			row += th.Dim("checked ") + th.S().Render(timefmt.Local(r.Checked)) + th.Dim(" ("+timefmt.Ago(now, r.Checked)+")")
		}
		if r.Failed() {
			row += "  " + th.C(th.Crit).Render("✗ "+r.Err)
		} else if r.Note != "" {
			row += "  " + th.Dim(r.Note)
		}
	}
	if name == updates.SrcContainers && (!ok || r.Note == "") {
		row += th.Dim("  (only containers labelled io.containers.autoupdate)")
	}
	return row
}

func (t *Tab) filterBar(w int) string {
	th := t.ctx.Theme
	var opts []string
	for _, o := range []struct{ key, src, label string }{
		{"a", "", "all"}, {"d", updates.SrcDNF, "dnf"}, {"f", updates.SrcFlatpak, "flatpak"},
		{"w", updates.SrcFirmware, "firmware"}, {"c", updates.SrcContainers, "containers"},
	} {
		txt := o.key + " " + o.label
		if t.source == o.src {
			opts = append(opts, th.Selected().Render(" "+txt+" "))
		} else {
			opts = append(opts, th.Dim(" "+txt+" "))
		}
	}
	left := " " + th.Dim("source:") + strings.Join(opts, "")
	right := th.Dim(t.table.ScrollStatus()) + " "
	var mid string
	switch {
	case t.filter.Focused():
		t.filter.Width = max(10, w/3)
		mid = "  " + t.filter.View()
	case t.filter.Value() != "":
		mid = "  " + th.C(th.Accent).Render("/ "+t.filter.Value()) + th.Dim(" (esc clears)")
	default:
		mid = "  " + th.Dim("/ filter")
	}
	l := left + mid
	space := w - ansi.StringWidth(right)
	return ui.PadRight(l, max(0, space)) + right
}
