// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 UncleJS

// Package processes is the process table tab: sortable, filterable, with an
// optional tree view and a detail pane. It is read-only (no kill/renice).
package processes

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"

	"github.com/UncleJS/tool_osTUI/internal/collect/proc"
	"github.com/UncleJS/tool_osTUI/internal/core"
	"github.com/UncleJS/tool_osTUI/internal/timefmt"
	"github.com/UncleJS/tool_osTUI/internal/ui"
)

type sortKey int

const (
	sortCPU sortKey = iota
	sortMem
	sortPID
	sortName
)

var sortNames = [...]string{"cpu", "mem", "pid", "name"}

// detailH is the height of the detail pane (box included).
const detailH = 9

// maxDepth caps tree indentation.
const maxDepth = 12

type row struct {
	p     proc.Proc
	depth int
}

// Tab is the Processes tab.
type Tab struct {
	ctx     *core.Ctx
	root    string // procfs root for the detail pane
	table   ui.Table
	filter  textinput.Model
	sortBy  sortKey
	reverse bool
	tree    bool

	rows    []row // visible rows, aligned with table.Rows
	selPID  int
	lastAt  time.Time
	dirty   bool
	have    bool
	snap    proc.Snapshot
	err     error
	detail  *proc.Detail
	detailP proc.Proc // last known values of the detail process
}

// NewTab creates the Processes tab.
func NewTab(c *core.Ctx) core.Tab {
	ti := textinput.New()
	ti.Prompt = "/ "
	ti.Placeholder = "filter: name, command, user or pid"
	ti.CharLimit = 128
	return &Tab{
		ctx:    c,
		root:   proc.DefaultRoot,
		filter: ti,
		table: ui.Table{Cols: []ui.Column{
			{Title: "PID", Width: 7, Right: true},
			{Title: "USER", Width: 10},
			{Title: "CPU%", Width: 6, Right: true},
			{Title: "MEM%", Width: 5, Right: true},
			{Title: "RSS", Width: 9, Right: true},
			{Title: "THR", Width: 4, Right: true},
			{Title: "S", Width: 1},
			{Title: "COMMAND", Width: 0},
		}},
		selPID: -1,
		dirty:  true,
	}
}

func (t *Tab) Title() string   { return "Processes" }
func (t *Tab) Init() tea.Cmd   { return nil }
func (t *Tab) Capturing() bool { return t.filter.Focused() }

func (t *Tab) Help() []core.KeyHelp {
	return []core.KeyHelp{
		{Key: "c/m/p/n", Desc: "sort cpu/mem/pid/name (again: reverse)"},
		{Key: "/", Desc: "filter"},
		{Key: "T", Desc: "tree view"},
		{Key: "enter", Desc: "details"},
		{Key: "esc", Desc: "close details / clear filter"},
	}
}

// Update handles keys (active tab only) and broadcast messages.
func (t *Tab) Update(msg tea.Msg) tea.Cmd {
	wake := proc.WakeCmd(t.ctx)
	switch m := msg.(type) {
	case tea.KeyMsg:
		return tea.Batch(wake, t.key(m))
	case core.ThemeChangedMsg:
		t.dirty = true
	default:
		if t.filter.Focused() {
			var cmd tea.Cmd
			t.filter, cmd = t.filter.Update(msg)
			return tea.Batch(wake, cmd)
		}
	}
	return wake
}

func (t *Tab) key(k tea.KeyMsg) tea.Cmd {
	if t.filter.Focused() {
		switch k.String() {
		case "enter":
			t.filter.Blur()
		case "esc":
			t.filter.Blur()
			t.filter.SetValue("")
		default:
			var cmd tea.Cmd
			t.filter, cmd = t.filter.Update(k)
			t.dirty = true
			t.sync()
			return cmd
		}
		t.dirty = true
		t.sync()
		return nil
	}
	t.sync()
	switch s := k.String(); s {
	case "c", "m", "p", "n":
		key := map[string]sortKey{"c": sortCPU, "m": sortMem, "p": sortPID, "n": sortName}[s]
		if key == t.sortBy {
			t.reverse = !t.reverse
		} else {
			t.sortBy, t.reverse = key, false
		}
		t.dirty = true
	case "/":
		t.dirty = true
		return t.filter.Focus()
	case "T":
		t.tree = !t.tree
		t.dirty = true
	case "enter":
		if t.detail != nil {
			t.detail = nil
		} else {
			t.openDetail()
		}
	case "esc":
		if t.detail != nil {
			t.detail = nil
		} else if t.filter.Value() != "" {
			t.filter.SetValue("")
			t.dirty = true
		}
	default:
		if t.table.HandleKey(s) {
			if i := t.table.Selected(); i >= 0 {
				t.selPID = t.rows[i].p.PID
			}
			if t.detail != nil {
				t.openDetail()
			}
		}
	}
	t.sync()
	return nil
}

func (t *Tab) openDetail() {
	i := t.table.Selected()
	if i < 0 {
		t.detail = nil
		return
	}
	d := proc.ReadDetail(t.root, t.rows[i].p.PID)
	t.detail, t.detailP = &d, t.rows[i].p
}

// sync rebuilds the rows when a new snapshot arrived or settings changed.
func (t *Tab) sync() {
	it, ok := core.Get[proc.Snapshot](t.ctx.Store, proc.Key)
	if !ok {
		return
	}
	if !t.dirty && it.At.Equal(t.lastAt) {
		return
	}
	t.have, t.snap, t.err, t.lastAt, t.dirty = true, it.Value, it.Err, it.At, false
	t.rebuild()
}

func (t *Tab) less() func(a, b *proc.Proc) bool {
	var f func(a, b *proc.Proc) bool
	switch t.sortBy {
	case sortMem:
		f = func(a, b *proc.Proc) bool {
			if a.RSS != b.RSS {
				return a.RSS > b.RSS
			}
			return a.PID < b.PID
		}
	case sortPID:
		f = func(a, b *proc.Proc) bool { return a.PID < b.PID }
	case sortName:
		f = func(a, b *proc.Proc) bool {
			an, bn := strings.ToLower(a.Name), strings.ToLower(b.Name)
			if an != bn {
				return an < bn
			}
			return a.PID < b.PID
		}
	default:
		f = func(a, b *proc.Proc) bool {
			if a.CPU != b.CPU {
				return a.CPU > b.CPU
			}
			return a.PID < b.PID
		}
	}
	if t.reverse {
		return func(a, b *proc.Proc) bool { return f(b, a) }
	}
	return f
}

func matches(p *proc.Proc, q string) bool {
	if q == "" {
		return true
	}
	return strings.Contains(strings.ToLower(p.Name), q) || strings.Contains(strings.ToLower(p.Cmdline), q) ||
		strings.Contains(strings.ToLower(p.User), q) || strings.HasPrefix(strconv.Itoa(p.PID), q)
}

func (t *Tab) rebuild() {
	q := strings.ToLower(strings.TrimSpace(t.filter.Value()))
	list := make([]proc.Proc, 0, len(t.snap.Procs))
	for i := range t.snap.Procs {
		if matches(&t.snap.Procs[i], q) {
			list = append(list, t.snap.Procs[i])
		}
	}
	less := t.less()
	sort.Slice(list, func(i, j int) bool { return less(&list[i], &list[j]) })

	if t.tree {
		t.rows = treeOrder(list)
	} else {
		t.rows = t.rows[:0]
		for _, p := range list {
			t.rows = append(t.rows, row{p: p})
		}
	}

	th := t.ctx.Theme
	cells := make([][]string, len(t.rows))
	for i, r := range t.rows {
		p := r.p
		cpu := fmt.Sprintf("%.1f", p.CPU)
		if p.CPU >= 5 {
			cpu = th.C(th.Level(min(p.CPU, 100))).Render(cpu)
		}
		mem := fmt.Sprintf("%.1f", p.MemPct)
		if p.MemPct >= 5 {
			mem = th.C(th.Level(p.MemPct * 4)).Render(mem)
		}
		cmd := p.Command()
		if r.depth > 0 {
			cmd = strings.Repeat("  ", min(r.depth, maxDepth)-1) + th.Dim("└ ") + cmd
		}
		if p.Cmdline == "" {
			cmd = th.Dim(cmd)
		}
		cells[i] = []string{
			strconv.Itoa(p.PID), p.User, cpu, mem, ui.Bytes(p.RSS), strconv.Itoa(p.Threads), string(rune(p.State)), cmd,
		}
	}
	t.table.SetRows(cells)
	t.restoreSelection()
	if t.detail != nil {
		if r := t.find(t.detail.PID); r != nil {
			t.detailP = *r
		}
	}
}

// restoreSelection puts the cursor back on selPID (or keeps the index when
// that process is gone or filtered out).
func (t *Tab) restoreSelection() {
	for i, r := range t.rows {
		if r.p.PID == t.selPID {
			t.table.Cursor = i
			return
		}
	}
	if i := t.table.Selected(); i >= 0 {
		t.selPID = t.rows[i].p.PID
	}
}

func (t *Tab) find(pid int) *proc.Proc {
	for i := range t.snap.Procs {
		if t.snap.Procs[i].PID == pid {
			return &t.snap.Procs[i]
		}
	}
	return nil
}

// treeOrder lays out sorted procs as a forest by PPID; siblings keep the
// sort order. Processes whose parent is not in the list become roots.
func treeOrder(list []proc.Proc) []row {
	idx := make(map[int]int, len(list))
	for i, p := range list {
		idx[p.PID] = i
	}
	children := make(map[int][]int, len(list))
	var roots []int
	for i, p := range list {
		if _, ok := idx[p.PPID]; ok && p.PPID != p.PID {
			children[p.PPID] = append(children[p.PPID], i)
		} else {
			roots = append(roots, i)
		}
	}
	out := make([]row, 0, len(list))
	seen := make([]bool, len(list))
	var walk func(i, depth int)
	walk = func(i, depth int) {
		if seen[i] {
			return
		}
		seen[i] = true
		out = append(out, row{p: list[i], depth: depth})
		for _, c := range children[list[i].PID] {
			walk(c, depth+1)
		}
	}
	for _, r := range roots {
		walk(r, 0)
	}
	for i := range list { // cycles (should not happen) still get listed
		walk(i, 0)
	}
	return out
}

// View renders exactly w×h.
func (t *Tab) View(w, h int) string {
	proc.MarkViewed(t.ctx)
	t.sync()
	th := t.ctx.Theme
	if !t.have {
		return ui.FitBlock(th.Dim(" sampling processes…"), w, h)
	}
	var parts []string
	parts = append(parts, t.header(w))
	used := 1
	if t.filter.Focused() {
		t.filter.Width = max(1, w-4)
		parts = append(parts, ui.PadRight(" "+t.filter.View(), w))
		used++
	}
	paneH := 0
	if t.detail != nil {
		paneH = min(detailH, h-used-3)
		if paneH < 4 {
			paneH = 0
		}
	}
	tableH := max(0, h-used-paneH)
	if tableH > 0 {
		parts = append(parts, t.table.View(th, w, tableH))
	}
	if paneH > 0 {
		parts = append(parts, t.detailView(w, paneH))
	}
	return ui.FitBlock(strings.Join(parts, "\n"), w, h)
}

func (t *Tab) header(w int) string {
	th := t.ctx.Theme
	s := t.snap
	sep := th.Dim(" · ")
	arrow := "↓"
	if (t.sortBy == sortPID || t.sortBy == sortName) != t.reverse {
		arrow = "↑"
	}
	parts := []string{
		th.S().Render(fmt.Sprintf("%d procs", s.Total)),
		th.S().Render(fmt.Sprintf("%d running", s.Running)),
		th.S().Render(fmt.Sprintf("%d threads", s.Threads)),
		th.Dim("sort ") + th.C(th.Accent).Render(sortNames[t.sortBy]+" "+arrow),
	}
	if t.tree {
		parts = append(parts, th.C(th.Accent).Render("tree"))
	}
	if v := t.filter.Value(); v != "" && !t.filter.Focused() {
		parts = append(parts, th.Dim("filter ")+th.C(th.Warn).Render(v)+th.Dim(fmt.Sprintf(" (%d)", len(t.rows))))
	}
	parts = append(parts, th.Dim(t.table.ScrollStatus()))
	if t.err != nil {
		parts = append(parts, th.C(th.Crit).Render(t.err.Error()))
	}
	return ui.PadRight(" "+strings.Join(parts, sep), w)
}

func (t *Tab) detailView(w, h int) string {
	th := t.ctx.Theme
	d, p := t.detail, t.detailP
	innerW := max(1, w-4)
	title := fmt.Sprintf("PID %d · %s", p.PID, p.Name)
	gone := t.find(p.PID) == nil
	if gone {
		title += " · exited"
	}
	label := func(s string) string { return th.Dim(s + " ") }
	cmd := d.Cmdline
	if cmd == "-" {
		cmd = p.Command() // unreadable or gone: fall back to the snapshot
	}
	var lines []string
	lines = append(lines, wrap(label("cmd")+th.S().Render(cmd), innerW, 2)...)
	lines = append(lines,
		// exe/cwd are paths the process owner chose: never print them raw.
		label("exe")+th.S().Render(ui.Sanitize(d.Exe)),
		label("cwd")+th.S().Render(ui.Sanitize(d.Cwd)),
		label("user")+th.S().Render(p.User)+label("  state")+th.S().Render(fmt.Sprintf("%c (%s)", p.State, proc.StateName(p.State)))+
			label("  ppid")+th.S().Render(strconv.Itoa(p.PPID))+label("  threads")+th.S().Render(strconv.Itoa(p.Threads)),
		label("cpu")+th.S().Render(fmt.Sprintf("%.1f%% (%.1f%% of total)", p.CPU, p.CPUShare))+
			label("  rss")+th.S().Render(fmt.Sprintf("%s (%.1f%%)", ui.Bytes(p.RSS), p.MemPct))+
			label("  started")+th.S().Render(timefmt.Local(p.Start)),
	)
	return ui.Tile(th, title, strings.Join(lines, "\n"), w, h)
}

// wrap splits s (plain or styled) into at most n lines of display width w;
// the last line is truncated.
func wrap(s string, w, n int) []string {
	plain := ansi.Strip(s)
	if w < 1 || ansi.StringWidth(plain) <= w || n <= 1 {
		return []string{s}
	}
	var out []string
	rest := []rune(plain)
	for len(rest) > 0 && len(out) < n-1 {
		k, cells := 0, 0
		for k < len(rest) {
			rw := ansi.StringWidth(string(rest[k]))
			if cells+rw > w && k > 0 {
				break
			}
			cells += rw
			k++
		}
		out = append(out, string(rest[:k]))
		rest = rest[k:]
	}
	if len(rest) > 0 {
		out = append(out, string(rest))
	}
	return out
}
