// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 UncleJS

// Package podmantab is the Podman tab: containers, pods and images of the
// user's rootless podman, a disk-usage summary, a filter and a container
// detail pane.
package podmantab

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"

	"github.com/UncleJS/tool_osTUI/internal/collect/podman"
	"github.com/UncleJS/tool_osTUI/internal/core"
	"github.com/UncleJS/tool_osTUI/internal/timefmt"
	"github.com/UncleJS/tool_osTUI/internal/ui"
)

type section int

const (
	secContainers section = iota
	secPods
	secImages
)

var sectionNames = [...]string{"Containers", "Pods", "Images"}
var sectionKeys = [...]string{"c", "p", "i"}

type detailResult struct {
	d       podman.Detail
	err     error
	loading bool
}

type inspectMsg struct {
	id  string
	d   podman.Detail
	err error
}

// Tab is the Podman tab.
type Tab struct {
	ctx   *core.Ctx
	now   func() time.Time
	focus section

	tables [3]*ui.Table
	// Displayed (filtered, ordered) items behind each table.
	ctrs []podman.Container
	pods []podman.Pod
	// podPorts maps a pod ID to its infra container's port mappings.
	podPorts map[string]string
	images   []podman.Image
	infra    int

	filter    textinput.Model
	filtering bool

	detail   bool
	detailID string
	details  map[string]detailResult
}

// NewTab creates the Podman tab.
func NewTab(c *core.Ctx) core.Tab {
	ti := textinput.New()
	ti.Prompt = "/ "
	ti.Placeholder = "filter name, image, pod…"
	ti.CharLimit = 64
	t := &Tab{ctx: c, now: time.Now, filter: ti, details: map[string]detailResult{}}
	for i := range t.tables {
		t.tables[i] = &ui.Table{}
	}
	return t
}

func (t *Tab) Title() string   { return "Podman" }
func (t *Tab) Init() tea.Cmd   { return nil }
func (t *Tab) Capturing() bool { return t.filtering }

// Help lists the tab keys.
func (t *Tab) Help() []core.KeyHelp {
	return []core.KeyHelp{
		{Key: "c/p/i", Desc: "containers/pods/images"},
		{Key: "/", Desc: "filter"},
		{Key: "enter", Desc: "container details"},
		{Key: "esc", Desc: "close/clear"},
		{Key: "↑↓", Desc: "move"},
	}
}

// Update handles keys (only when active) and inspect results.
func (t *Tab) Update(msg tea.Msg) tea.Cmd {
	switch m := msg.(type) {
	case inspectMsg:
		t.details[m.id] = detailResult{d: m.d, err: m.err}
		return nil
	case tea.KeyMsg:
		return t.key(m)
	default:
		// Cursor blink and other textinput messages while the filter is open.
		if t.filter.Focused() {
			var cmd tea.Cmd
			t.filter, cmd = t.filter.Update(msg)
			return cmd
		}
	}
	return nil
}

func (t *Tab) key(k tea.KeyMsg) tea.Cmd {
	t.rebuild()
	if t.filtering {
		switch k.String() {
		case "enter":
			t.filtering = false
			t.filter.Blur()
			return nil
		case "esc":
			t.filtering = false
			t.filter.Blur()
			t.filter.SetValue("")
			return nil
		}
		var cmd tea.Cmd
		t.filter, cmd = t.filter.Update(k)
		t.rebuild()
		return cmd
	}
	switch s := k.String(); s {
	case "c", "p", "i":
		for i, key := range sectionKeys {
			if key == s {
				t.focus = section(i)
			}
		}
		if t.focus != secContainers {
			t.detail = false
		}
		return nil
	case "/":
		t.filtering = true
		t.detail = false
		return t.filter.Focus()
	case "esc":
		if t.detail {
			t.detail = false
		} else if t.filter.Value() != "" {
			t.filter.SetValue("")
			t.rebuild()
		}
		return nil
	case "enter":
		if t.detail {
			t.detail = false
			return nil
		}
		if t.focus != secContainers {
			return nil
		}
		i := t.tables[secContainers].Selected()
		if i < 0 || i >= len(t.ctrs) {
			return nil
		}
		return t.openDetail(t.ctrs[i].ID)
	}
	t.tables[t.focus].HandleKey(k.String())
	if t.detail && t.focus == secContainers {
		// Follow the cursor with the detail pane.
		if i := t.tables[secContainers].Selected(); i >= 0 && i < len(t.ctrs) && t.ctrs[i].ID != t.detailID {
			return t.openDetail(t.ctrs[i].ID)
		}
	}
	return nil
}

func (t *Tab) openDetail(id string) tea.Cmd {
	t.detail, t.detailID = true, id
	if r, ok := t.details[id]; ok && r.loading {
		return nil
	}
	old := t.details[id]
	t.details[id] = detailResult{d: old.d, err: old.err, loading: true}
	run := t.ctx.Run
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		d, err := podman.Inspect(ctx, run, id)
		return inspectMsg{id: id, d: d, err: err}
	}
}

func (t *Tab) snapshot() (core.Item[podman.Snapshot], bool) {
	return core.Get[podman.Snapshot](t.ctx.Store, podman.Key)
}

func match(q string, fields ...string) bool {
	if q == "" {
		return true
	}
	for _, f := range fields {
		if strings.Contains(strings.ToLower(f), q) {
			return true
		}
	}
	return false
}

// rebuild refreshes the displayed items from the store, keeping each
// table's selection on the same item when rows move. Rows are rendered by
// fill at view time; here only their count is set so keys move correctly.
func (t *Tab) rebuild() {
	it, ok := t.snapshot()
	if !ok {
		return
	}
	s := it.Value
	q := strings.ToLower(strings.TrimSpace(t.filter.Value()))

	oldC := ctrIDs(t.ctrs)
	t.ctrs, t.infra = nil, 0
	t.podPorts = map[string]string{}
	for _, c := range podman.SortedContainers(s.Containers) {
		if c.Infra {
			t.infra++
			if c.PodID != "" {
				t.podPorts[c.PodID] = c.PortsString()
			}
			continue
		}
		if match(q, c.Name, c.Image, c.PodName, c.State, c.Health) {
			t.ctrs = append(t.ctrs, c)
		}
	}
	keep(t.tables[secContainers], oldC, ctrIDs(t.ctrs))

	oldP := podIDs(t.pods)
	t.pods = nil
	for _, p := range s.Pods {
		if match(q, p.Name, p.Status, p.ID) {
			t.pods = append(t.pods, p)
		}
	}
	keep(t.tables[secPods], oldP, podIDs(t.pods))

	oldI := imgIDs(t.images)
	t.images = nil
	for _, im := range s.Images {
		if match(q, append([]string{im.ID}, im.Names...)...) {
			t.images = append(t.images, im)
		}
	}
	keep(t.tables[secImages], oldI, imgIDs(t.images))
}

// keep resizes tb to len(newIDs) rows and moves the cursor to the item it
// was on (or keeps the index when that item is gone).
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

func ctrIDs(cs []podman.Container) []string {
	out := make([]string, len(cs))
	for i, c := range cs {
		out[i] = c.ID
	}
	return out
}

func podIDs(ps []podman.Pod) []string {
	out := make([]string, len(ps))
	for i, p := range ps {
		out[i] = p.ID
	}
	return out
}

func imgIDs(is []podman.Image) []string {
	out := make([]string, len(is))
	for i, im := range is {
		out[i] = im.ID
	}
	return out
}

func shortID(id string) string {
	id = strings.TrimPrefix(id, "sha256:")
	if len(id) > 12 {
		return id[:12]
	}
	return id
}

func when(now, t time.Time) string {
	if t.IsZero() {
		return "-"
	}
	return timefmt.Local(t) + " (" + timefmt.Ago(now, t) + ")"
}

// View renders the tab at exactly w×h.
func (t *Tab) View(w, h int) string {
	th := t.ctx.Theme
	it, ok := t.snapshot()
	if !ok {
		return ui.FitBlock(" "+th.Dim("collecting podman state…"), w, h)
	}
	t.rebuild()
	s := it.Value
	now := t.now()

	var head []string
	head = append(head, t.sectionBar(w))
	head = append(head, " "+t.diskLine(s, now))
	if t.filtering || t.filter.Value() != "" {
		t.filter.Width = max(10, w-4)
		head = append(head, " "+t.filter.View())
	}
	var errs []string
	if it.Err != nil {
		errs = append(errs, it.Err.Error()+" (showing last data)")
	}
	for _, e := range []string{s.PodsErr, s.StatsErr, s.ImagesErr, s.DiskErr} {
		if e != "" {
			errs = append(errs, e)
		}
	}
	if len(errs) > 0 {
		head = append(head, " "+th.C(th.Crit).Render(strings.Join(errs, "; ")))
	}
	bodyH := h - len(head)
	if bodyH < 2 {
		return ui.FitBlock(strings.Join(head, "\n"), w, h)
	}
	body := t.body(w, bodyH, now)
	return ui.FitBlock(strings.Join(head, "\n")+"\n"+body, w, h)
}

func (t *Tab) sectionBar(w int) string {
	th := t.ctx.Theme
	counts := []string{fmt.Sprint(len(t.ctrs)), fmt.Sprint(len(t.pods)), fmt.Sprint(len(t.images))}
	var parts []string
	for i, name := range sectionNames {
		label := fmt.Sprintf("[%s] %s %s", sectionKeys[i], name, counts[i])
		if section(i) == t.focus {
			parts = append(parts, th.Selected().Render(" "+label+" "))
		} else {
			parts = append(parts, th.Dim(" "+label+" "))
		}
	}
	extra := ""
	if t.infra > 0 {
		extra = th.Dim(fmt.Sprintf("  %d infra hidden", t.infra))
	}
	return ui.PadRight(" "+strings.Join(parts, " ")+extra, w)
}

func (t *Tab) diskLine(s podman.Snapshot, now time.Time) string {
	th := t.ctx.Theme
	if len(s.Disk) == 0 {
		return th.Dim("disk usage: n/a")
	}
	var parts []string
	for _, d := range s.Disk {
		name := strings.ToLower(strings.TrimPrefix(d.Type, "Local "))
		p := th.Dim(name+" ") + th.S().Render(ui.Bytes(d.Size)) + th.Dim(fmt.Sprintf(" (%d)", d.Total))
		if d.Reclaimable > 0 {
			p += th.Dim(" · ") + th.C(th.Warn).Render(ui.Bytes(d.Reclaimable)) + th.Dim(" reclaimable")
		}
		parts = append(parts, p)
	}
	n, sz := s.Dangling()
	if n > 0 {
		parts = append(parts, th.C(th.Warn).Render(fmt.Sprintf("%d dangling", n))+th.Dim(" ("+ui.Bytes(sz)+")"))
	}
	line := th.Bold("disk ") + strings.Join(parts, th.Dim("  │  "))
	if !s.DiskAt.IsZero() {
		line += th.Dim("  · " + timefmt.Ago(now, s.DiskAt))
	}
	return line
}

func (t *Tab) body(w, h int, now time.Time) string {
	th := t.ctx.Theme
	tb := t.tables[t.focus]
	t.fill(t.focus, w, now)
	if t.detail && t.focus == secContainers {
		topH := max(3, h*2/5)
		if h-topH < 4 {
			topH = max(2, h-4)
		}
		detail := t.detailView(w, h-topH-1, now)
		return tb.View(th, w, topH) + "\n" + th.C(th.Border).Render(strings.Repeat("─", w)) + "\n" + detail
	}
	return tb.View(th, w, h)
}

// fill sets the rows of a section's table for width w.
func (t *Tab) fill(sec section, w int, now time.Time) {
	tb := t.tables[sec]
	cur := tb.Cursor
	switch sec {
	case secContainers:
		cols, rows := containerRows(t.ctx.Theme, t.ctrs, t.podPorts, w, now)
		tb.Cols = cols
		tb.SetRows(rows)
	case secPods:
		cols, rows := podRows(t.ctx.Theme, t.pods, t.podPorts, w, now)
		tb.Cols = cols
		tb.SetRows(rows)
	case secImages:
		cols, rows := imageRows(t.ctx.Theme, t.images, w, now)
		tb.Cols = cols
		tb.SetRows(rows)
	}
	tb.Cursor = cur
	tb.Move(0)
}

func (t *Tab) detailView(w, h int, now time.Time) string {
	th := t.ctx.Theme
	var c *podman.Container
	for i := range t.ctrs {
		if t.ctrs[i].ID == t.detailID {
			c = &t.ctrs[i]
		}
	}
	if c == nil {
		return ui.FitBlock(" "+th.Dim("container is gone"), w, h)
	}
	r := t.details[c.ID]
	d := r.d
	label := func(k string) string { return " " + th.C(th.Accent).Render(ui.PadRight(k, 9)) }
	lines := []string{" " + th.Bold(c.Name) + th.Dim("  "+shortID(c.ID)+"  esc closes")}
	image := c.Image
	if d.ImageName != "" {
		image = d.ImageName
	}
	if c.ImageID != "" {
		image += th.Dim("  " + shortID(c.ImageID))
	}
	lines = append(lines, label("image")+th.S().Render(image))
	cmd := strings.Join(c.Command, " ")
	if d.Path != "" {
		cmd = d.CommandLine()
	}
	lines = append(lines, label("command")+th.S().Render(orDash(cmd)))
	pod := c.PodName
	if pod == "" {
		pod = "-"
	}
	stateLine := stateCell(th, *c) + th.Dim(" · pod ") + th.S().Render(pod) + th.Dim(fmt.Sprintf(" · restarts %d", c.Restarts))
	if c.Health != "" {
		stateLine += th.Dim(" · health ") + healthCell(th, c.Health)
		if d.FailingStreak > 0 {
			stateLine += th.C(th.Crit).Render(fmt.Sprintf(" (failing %d)", d.FailingStreak))
		}
	}
	lines = append(lines, label("state")+stateLine)
	if d.StateError != "" {
		lines = append(lines, label("error")+th.C(th.Crit).Render(d.StateError))
	}
	lines = append(lines, label("created")+th.S().Render(when(now, c.Created)))
	started := c.Started
	if !d.Started.IsZero() {
		started = d.Started
	}
	lines = append(lines, label("started")+th.S().Render(when(now, started)))
	if !c.Running() && !c.Exited.IsZero() {
		lines = append(lines, label("exited")+th.S().Render(when(now, c.Exited))+th.Dim(fmt.Sprintf(" · code %d", c.ExitCode)))
	}
	lines = append(lines, label("ports")+th.S().Render(orDash(c.PortsString())))
	nLabels := len(c.Labels)
	if r.d.ID != "" {
		nLabels = d.Labels
	}
	lines = append(lines, label("labels")+th.S().Render(fmt.Sprint(nLabels)))
	switch {
	case len(d.Mounts) > 0:
		lines = append(lines, label("mounts"))
		for _, m := range d.Mounts {
			lines = append(lines, "   "+th.S().Render(m.String()))
		}
	case len(c.Mounts) > 0:
		lines = append(lines, label("mounts")+th.S().Render(strings.Join(c.Mounts, ", ")))
	default:
		lines = append(lines, label("mounts")+th.Dim("none"))
	}
	switch {
	case r.loading:
		lines = append(lines, " "+th.Dim("loading inspect data…"))
	case r.err != nil:
		lines = append(lines, " "+th.C(th.Crit).Render(r.err.Error()))
	}
	return ui.FitBlock(strings.Join(lines, "\n"), w, h)
}

func orDash(s string) string {
	if strings.TrimSpace(s) == "" {
		return "-"
	}
	return s
}
