// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 UncleJS

// Package securitytab is the Security tab: SELinux mode and recent AVC
// denials, failed logins, firewalld zones, login history and automatic
// update configuration.
package securitytab

import (
	"fmt"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"

	"github.com/UncleJS/tool_osTUI/internal/collect/security"
	"github.com/UncleJS/tool_osTUI/internal/core"
	"github.com/UncleJS/tool_osTUI/internal/timefmt"
	"github.com/UncleJS/tool_osTUI/internal/ui"
)

// Sections that can take focus.
const (
	secAVC = iota
	secFailed
	secZones
	secLogins
	secCount
)

var focusKeys = map[string]int{"a": secAVC, "f": secFailed, "z": secZones, "w": secLogins}

// secFocusKey is the inverse of focusKeys, for mouse focus.
var secFocusKey = map[int]string{secAVC: "a", secFailed: "f", secZones: "z", secLogins: "w"}

// Tab is the Security tab.
type Tab struct {
	ctx    *core.Ctx
	tables [secCount]ui.Table
	focus  int
	detail bool // detail overlay for the selected row
	now    func() time.Time
}

// NewTab creates the Security tab.
func NewTab(c *core.Ctx) core.Tab {
	t := &Tab{ctx: c, now: time.Now}
	t.tables[secAVC].Cols = []ui.Column{{Title: "TIME", Width: 19}, {Title: "COMM", Width: 12}, {Title: "DENIED", Width: 14},
		{Title: "CLASS", Width: 10}, {Title: "SOURCE", Width: 14}, {Title: "TARGET", Width: 0}}
	t.tables[secFailed].Cols = []ui.Column{{Title: "TIME", Width: 19}, {Title: "SERVICE", Width: 14}, {Title: "USER", Width: 12}, {Title: "FROM", Width: 0}}
	t.tables[secZones].Cols = []ui.Column{{Title: "ZONE", Width: 20}, {Title: "BOUND TO", Width: 0}, {Title: "SERVICES / PORTS", Width: 0}, {Title: "TARGET", Width: 8}}
	t.tables[secLogins].Cols = []ui.Column{{Title: "TIME", Width: 19}, {Title: "USER", Width: 10}, {Title: "TTY", Width: 12}, {Title: "FROM", Width: 0}, {Title: "UNTIL", Width: 19}}
	return t
}

func (t *Tab) Title() string   { return "Security" }
func (t *Tab) Init() tea.Cmd   { return nil }
func (t *Tab) Capturing() bool { return false }

// Help lists the tab's keys.
func (t *Tab) Help() []core.KeyHelp {
	return []core.KeyHelp{
		{Key: "a/f/z/w", Desc: "focus AVC denials / failed logins / zones / last logins"},
		{Key: "↑↓/j/k/pgup/pgdn", Desc: "move in the focused table"},
		{Key: "enter", Desc: "details of the selected row"},
		{Key: "esc", Desc: "close details"},
		{Key: "r", Desc: "re-check now"},
	}
}

// Update handles keys (active tab only).
func (t *Tab) Update(msg tea.Msg) tea.Cmd {
	k, ok := msg.(tea.KeyMsg)
	if !ok {
		return nil
	}
	s := k.String()
	if f, ok := focusKeys[s]; ok {
		t.focus, t.detail = f, false
		return nil
	}
	switch s {
	case "enter":
		t.detail = t.tables[t.focus].Selected() >= 0
		return nil
	case "esc":
		t.detail = false
		return nil
	}
	if !t.detail {
		t.tables[t.focus].HandleKey(s)
	}
	return nil
}

func (t *Tab) snapshot() (core.Item[security.Snapshot], bool) {
	return core.Get[security.Snapshot](t.ctx.Store, security.Key)
}

// View renders the tab at exactly w×h.
func (t *Tab) View(w, h int) string {
	th := t.ctx.Theme
	if w < 1 || h < 1 {
		return ""
	}
	it, ok := t.snapshot()
	s := it.Value
	t.fillTables(s)
	hdr := t.header(it, ok)
	hh := min(len(hdr), h)
	top := ui.FitBlock(strings.Join(hdr[:hh], "\n"), w, hh)
	bh := h - hh
	if bh <= 0 {
		return ui.FitBlock(top, w, h)
	}
	var body string
	switch {
	case t.detail && ok:
		title, lines := t.detailView(s, w-4)
		body = ui.Box(th, title+"  (esc closes)", lines, w, bh, true)
	case w >= 160:
		lw := w * 11 / 20
		lf, rf := -1, -1
		if t.focus <= secFailed {
			lf = t.focus
		} else {
			rf = t.focus - secZones
		}
		body = ui.SideBySide(ui.Stack(th, []ui.Section{t.avcSection(s, ok), t.failedSection(s, ok)}, lf, lw, bh),
			ui.Stack(th, []ui.Section{t.zonesSection(s, ok), t.loginsSection(s, ok)}, rf, w-lw, bh), w, bh)
	default:
		body = ui.Stack(th, []ui.Section{t.avcSection(s, ok), t.failedSection(s, ok), t.zonesSection(s, ok), t.loginsSection(s, ok)}, t.focus, w, bh)
	}
	return ui.FitBlock(top+"\n"+body, w, h)
}

func (t *Tab) header(it core.Item[security.Snapshot], ok bool) []string {
	th := t.ctx.Theme
	sep := th.Dim(" · ")
	first := " " + th.Bold("Security")
	if !ok {
		return []string{first + sep + th.Dim("checking…"), ""}
	}
	s := it.Value
	se := s.SELinux
	l1 := first + sep + th.Dim("SELinux ") + th.C(security.ModeColor(th, se.Mode)).Bold(true).Render(security.ModeText(se.Mode))
	var info []string
	if se.Policy != "" {
		info = append(info, se.Policy)
	}
	if se.PolicyVers != "" {
		info = append(info, "policy "+se.PolicyVers)
	}
	if se.ConfigMode != "" && se.ConfigMode != se.Mode {
		info = append(info, "config says "+se.ConfigMode)
	}
	if len(info) > 0 {
		l1 += th.Dim(" (" + strings.Join(info, ", ") + ")")
	}
	l1 += sep + th.Dim("firewalld ") + security.FirewallLine(th, s.Firewall)
	au := s.AutoUpdates
	col := th.Warn
	if au.Enabled() {
		col = th.Ok
	}
	l2 := " " + th.Dim("checked ") + th.S().Render(timefmt.Local(it.At)) + th.Dim(" ("+timefmt.Ago(t.now(), it.At)+")") +
		sep + th.Dim("automatic updates: ") + th.C(col).Render(au.Summary())
	if it.Err != nil {
		l2 += sep + th.C(th.Crit).Render(it.Err.Error())
	}
	return []string{l1, l2}
}

// ctxType extracts the SELinux type from a context ("system_u:system_r:tuned_t:s0" → "tuned_t").
func ctxType(c string) string {
	parts := strings.Split(c, ":")
	if len(parts) >= 3 {
		return parts[2]
	}
	return c
}

func (t *Tab) fillTables(s security.Snapshot) {
	th := t.ctx.Theme
	rows := make([][]string, 0, len(s.AVCs))
	for _, a := range s.AVCs {
		col := th.Crit
		if a.Permissive {
			col = th.Warn
		}
		rows = append(rows, []string{timefmt.Local(a.Time), a.Comm, th.C(col).Render(a.Perm), a.TClass, ctxType(a.SContext),
			strings.TrimSpace(ctxType(a.TContext) + " " + a.Target)})
	}
	t.tables[secAVC].SetRows(rows)

	rows = rows[:0:0]
	for _, f := range s.Failed {
		rows = append(rows, []string{timefmt.Local(f.Time), f.Service, f.User, f.Source})
	}
	t.tables[secFailed].SetRows(rows)

	rows = nil
	for _, z := range s.Firewall.Zones {
		name := z.Name
		if z.Default {
			name += " " + th.C(th.Accent).Render("(default)")
		}
		bound := strings.Join(append(append([]string(nil), z.Interfaces...), z.Sources...), ", ")
		if bound == "" {
			bound = th.Dim("—")
		}
		svc := strings.Join(append(append([]string(nil), z.Services...), z.Ports...), ", ")
		if z.Masquerade {
			svc = strings.TrimPrefix(svc+", masquerade", ", ")
		}
		rows = append(rows, []string{name, bound, svc, z.Target})
	}
	t.tables[secZones].SetRows(rows)

	rows = nil
	for _, l := range s.Logins {
		until := l.Status
		switch {
		case l.Active():
			until = th.C(th.Ok).Render("still logged in")
		case !l.End.IsZero():
			until = timefmt.Local(l.End)
			if l.Duration != "" {
				until += " (" + l.Duration + ")"
			}
		case l.Status == "crash":
			until = th.C(th.Warn).Render("crash")
		}
		rows = append(rows, []string{timefmt.Local(l.Time), l.User, l.TTY, l.Host, until})
	}
	t.tables[secLogins].SetRows(rows)
}

func (t *Tab) tableSection(id int, title string, errText string, empty string, n int, ok bool) ui.Section {
	th := t.ctx.Theme
	return ui.Section{Title: title, Want: max(2, n+1), Min: 2, Grow: id == secAVC || id == secLogins, Render: func(iw, ih int) []string {
		switch {
		case !ok:
			return []string{th.Dim("checking…")}
		case errText != "":
			return []string{th.Dim(errText)}
		case n == 0:
			return []string{th.C(th.Ok).Render(empty)}
		}
		// A click on an unfocused table focuses it first.
		t.tables[id].FocusKey = ""
		if id != t.focus {
			t.tables[id].FocusKey = secFocusKey[id]
		}
		return strings.Split(t.tables[id].View(th, iw, ih), "\n")
	}}
}

func keyHint(k string) string { return "[" + k + "] " }

func (t *Tab) avcSection(s security.Snapshot, ok bool) ui.Section {
	title := keyHint("a") + "SELinux denials (24h)"
	if ok && s.AVCErr == "" {
		title += fmt.Sprintf(": %d", s.AVCCount)
		if s.AVCCount > len(s.AVCs) {
			title += fmt.Sprintf(", newest %d", len(s.AVCs))
		}
	}
	empty := "no AVC denials in the last 24 hours"
	if s.SELinux.Mode == security.ModeDisabled {
		empty = "SELinux is disabled"
	}
	return t.tableSection(secAVC, title, s.AVCErr, empty, len(s.AVCs), ok)
}

func (t *Tab) failedSection(s security.Snapshot, ok bool) ui.Section {
	title := keyHint("f") + "Failed logins (24h)"
	if ok && s.FailedErr == "" {
		title += fmt.Sprintf(": %d", s.FailedCount)
	}
	return t.tableSection(secFailed, title, s.FailedErr, "no failed logins in the last 24 hours", len(s.Failed), ok)
}

func (t *Tab) zonesSection(s security.Snapshot, ok bool) ui.Section {
	title := keyHint("z") + "Firewall zones"
	if ok && s.Firewall.Version != "" {
		title += " (firewalld " + s.Firewall.Version + ")"
	}
	return t.tableSection(secZones, title, s.Firewall.Err, "no active zones", len(s.Firewall.Zones), ok)
}

func (t *Tab) loginsSection(s security.Snapshot, ok bool) ui.Section {
	return t.tableSection(secLogins, keyHint("w")+"Last logins", s.LoginsErr, "no login history", len(s.Logins), ok)
}

func (t *Tab) detailView(s security.Snapshot, iw int) (string, []string) {
	th := t.ctx.Theme
	i := t.tables[t.focus].Selected()
	kv := func(k, v string) string {
		if v == "" {
			v = "—"
		}
		return ui.PadRight(th.Dim(k), 14) + th.S().Render(v)
	}
	yes := func(b bool) string {
		if b {
			return "yes"
		}
		return "no"
	}
	switch {
	case t.focus == secAVC && i >= 0 && i < len(s.AVCs):
		a := s.AVCs[i]
		mode := "enforced (denied)"
		if a.Permissive {
			mode = "permissive (logged only)"
		}
		return "SELinux denial", []string{
			kv("time", timefmt.Local(a.Time)), kv("command", a.Comm), kv("denied", "{ "+a.Perm+" }"), kv("class", a.TClass),
			kv("target", a.Target), kv("source ctx", a.SContext), kv("target ctx", a.TContext), kv("mode", mode), "",
			th.Dim("message"), wrap(th, a.Message, iw),
		}
	case t.focus == secFailed && i >= 0 && i < len(s.Failed):
		f := s.Failed[i]
		return "Failed login", []string{
			kv("time", timefmt.Local(f.Time)), kv("service", f.Service), kv("user", f.User), kv("from", f.Source), "",
			th.Dim("message"), wrap(th, f.Message, iw),
		}
	case t.focus == secZones && i >= 0 && i < len(s.Firewall.Zones):
		z := s.Firewall.Zones[i]
		return "Firewall zone " + z.Name, []string{
			kv("default", yes(z.Default)), kv("target", z.Target), kv("interfaces", strings.Join(z.Interfaces, ", ")),
			kv("sources", strings.Join(z.Sources, ", ")), kv("services", strings.Join(z.Services, ", ")),
			kv("ports", strings.Join(z.Ports, ", ")), kv("masquerade", yes(z.Masquerade)), kv("description", z.Description),
		}
	case t.focus == secLogins && i >= 0 && i < len(s.Logins):
		l := s.Logins[i]
		until := l.Status
		if !l.End.IsZero() {
			until = timefmt.Local(l.End)
		}
		return "Login", []string{
			kv("user", l.User), kv("terminal", l.TTY), kv("from", l.Host), kv("login", timefmt.Local(l.Time)),
			kv("until", until), kv("duration", l.Duration),
		}
	}
	return "Details", []string{th.Dim("nothing selected")}
}

// wrap breaks a long message into lines of at most iw cells.
func wrap(th *ui.Theme, s string, iw int) string {
	return th.S().Render(ansi.Wrap(s, max(10, iw), " "))
}
