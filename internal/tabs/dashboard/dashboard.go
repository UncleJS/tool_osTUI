// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 UncleJS

// Package dashboard is the overview tab: a system header strip, the core
// CPU/RAM/disk tiles and a grid of small tiles contributed by feature packages.
package dashboard

import (
	"fmt"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/UncleJS/tool_osTUI/internal/collect/cpu"
	"github.com/UncleJS/tool_osTUI/internal/collect/disk"
	"github.com/UncleJS/tool_osTUI/internal/collect/mem"
	"github.com/UncleJS/tool_osTUI/internal/collect/sysinfo"
	"github.com/UncleJS/tool_osTUI/internal/core"
	"github.com/UncleJS/tool_osTUI/internal/timefmt"
	"github.com/UncleJS/tool_osTUI/internal/ui"
)

// HeaderBadge returns an optional badge for the header strip ("" = none),
// e.g. "reboot needed".
type HeaderBadge func() string

// Tab is the dashboard.
type Tab struct {
	ctx    *core.Ctx
	tiles  []core.DashTile
	badges []HeaderBadge
}

// New creates the dashboard with extra tiles and header badges.
func New(c *core.Ctx, tiles []core.DashTile, badges []HeaderBadge) *Tab {
	return &Tab{ctx: c, tiles: tiles, badges: badges}
}

func (t *Tab) Title() string          { return "Dashboard" }
func (t *Tab) Init() tea.Cmd          { return nil }
func (t *Tab) Update(tea.Msg) tea.Cmd { return nil }
func (t *Tab) Capturing() bool        { return false }
func (t *Tab) Help() []core.KeyHelp   { return nil }

// View renders the dashboard at exactly w×h. The grid shows as many full
// rows of tiles as fit above a minimum top section; the top tiles take the
// rest and fill spare height with multi-row history charts.
func (t *Tab) View(w, h int) string {
	header := t.header(w)
	bodyH := h - lipgloss.Height(header)
	leftW := w * 55 / 100
	rightW := w - leftW

	gridH := 0
	if len(t.tiles) > 0 {
		cols := gridCols(w, len(t.tiles))
		rows := (len(t.tiles) + cols - 1) / cols
		gridH = min(rows, max(0, bodyH-minTopH)/rowH) * rowH
	}
	topH := bodyH - gridH

	diskH := t.diskNeed()
	memH := min(7, topH/2)
	if topH-diskH > memH {
		memH = topH - diskH
	}
	// Clicks: CPU and memory open Processes, disks open Storage.
	cpuTile := ui.Mark(ui.TabZone{Title: "Processes"}, t.cpuTile(leftW, topH))
	right := lipgloss.JoinVertical(lipgloss.Left,
		ui.Mark(ui.TabZone{Title: "Processes"}, t.memTile(rightW, memH)),
		ui.Mark(ui.TabZone{Title: "Storage"}, t.diskTile(rightW, topH-memH)))
	top := lipgloss.JoinHorizontal(lipgloss.Top, cpuTile, right)

	parts := []string{header, top}
	if gridH > 0 {
		parts = append(parts, t.grid(w, gridH))
	}
	return ui.FitBlock(lipgloss.JoinVertical(lipgloss.Left, parts...), w, h)
}

const (
	minTopH = 12 // smallest top section
	rowH    = 7  // grid tile: border + title + 4 body lines
)

// diskNeed is the disk tile height that shows every filesystem.
func (t *Tab) diskNeed() int {
	n := 1
	if it, ok := core.Get[disk.Snapshot](t.ctx.Store, disk.Key); ok {
		n = max(1, len(it.Value.Mounts))
		if it.Err != nil {
			n++
		}
	}
	return 3 + n
}

// coreCols picks how many per-core columns to use: enough to fit the rows
// available, then wider while each cell stays at least 36 cells wide.
func coreCols(innerW, n, startCols int) int {
	cols := max(startCols, 1)
	for cols < n && innerW/cols >= 36 {
		cols++
	}
	return max(1, min(cols, max(1, innerW/14)))
}

func gridCols(w, n int) int {
	cols := max(1, w/30)
	return max(1, min(cols, n))
}

func (t *Tab) header(w int) string {
	th := t.ctx.Theme
	it, ok := core.Get[sysinfo.Snapshot](t.ctx.Store, sysinfo.Key)
	if !ok {
		return ui.PadRight(th.Dim(" collecting system info…"), w)
	}
	s := it.Value
	sep := th.Dim(" · ")
	parts := []string{
		th.C(th.Accent).Bold(true).Render(s.Hostname),
		th.S().Render(s.OS),
		th.Dim("kernel ") + th.S().Render(s.Kernel),
		th.Dim("up ") + th.S().Render(timefmt.Duration(s.Uptime)),
		th.Dim("load ") + th.S().Render(fmt.Sprintf("%.2f %.2f %.2f", s.Load1, s.Load5, s.Load15)),
		th.Dim("procs ") + th.S().Render(fmt.Sprint(s.Procs)),
	}
	for _, b := range t.badges {
		if txt := b(); txt != "" {
			parts = append(parts, th.C(th.Warn).Bold(true).Render("⚠ "+txt))
		}
	}
	return ui.PadRight(" "+strings.Join(parts, sep), w)
}

func (t *Tab) cpuTile(w, h int) string {
	th := t.ctx.Theme
	it, ok := core.Get[cpu.Snapshot](t.ctx.Store, cpu.Key)
	if !ok {
		return ui.Tile(th, "CPU", th.Dim("sampling…"), w, h)
	}
	s := it.Value
	innerW, innerH := w-4, h-3
	var lines []string
	barW := max(4, innerW-12)
	lines = append(lines, fmt.Sprintf("%s %s %s", th.S().Render("total"), ui.Bar(th, s.Total, barW), th.C(th.Level(s.Total)).Render(ui.Pct(s.Total))))

	n := len(s.PerCore)
	var cores []string
	if n > 0 && innerH > 2 {
		cols := coreCols(innerW, n, (n+innerH-3)/(innerH-2))
		cellW := innerW / cols
		rows := (n + cols - 1) / cols
		for r := 0; r < rows; r++ {
			var cells []string
			for c := 0; c < cols; c++ {
				i := c*rows + r
				if i >= n {
					break
				}
				p := s.PerCore[i]
				bw := max(1, cellW-10)
				cell := fmt.Sprintf("%s %s %s", th.Dim(fmt.Sprintf("%2d", i)), ui.Bar(th, p, bw), th.C(th.Level(p)).Render(ui.Pct(p)))
				cells = append(cells, ui.PadRight(cell, cellW))
			}
			cores = append(cores, strings.Join(cells, ""))
		}
	}
	if spare := innerH - 1 - len(cores); spare >= 3 {
		lines = append(lines, chartBlock(th, s.History, innerW, spare-1, th.Accent), "")
	} else {
		lines = append(lines, th.Dim("hist  ")+ui.Sparkline(th, s.History, max(1, innerW-6), 100, th.Accent))
	}
	lines = append(lines, cores...)
	title := "CPU"
	if s.Model != "" {
		title = fmt.Sprintf("CPU · %s · %d threads", s.Model, n)
	}
	return ui.Tile(th, title, strings.Join(lines, "\n"), w, h)
}

func (t *Tab) memTile(w, h int) string {
	th := t.ctx.Theme
	it, ok := core.Get[mem.Snapshot](t.ctx.Store, mem.Key)
	if !ok {
		return ui.Tile(th, "Memory", th.Dim("sampling…"), w, h)
	}
	s := it.Value
	innerW := w - 4
	barW := max(4, innerW-30)
	row := func(label string, pct float64, used, total uint64) string {
		return fmt.Sprintf("%s %s %s %s", th.S().Render(ui.PadRight(label, 4)), ui.Bar(th, pct, barW),
			th.C(th.Level(pct)).Render(ui.Pct(pct)), th.Dim(ui.Bytes(used)+" / "+ui.Bytes(total)))
	}
	lines := []string{row("RAM", s.UsedPct, s.Used, s.Total)}
	if s.SwapTotal > 0 {
		lines = append(lines, row("Swap", s.SwapPct, s.SwapUsed, s.SwapTotal))
	} else {
		lines = append(lines, th.Dim("Swap none"))
	}
	lines = append(lines,
		th.Dim("avail ")+th.S().Render(ui.Bytes(s.Available))+th.Dim("  cache ")+th.S().Render(ui.Bytes(s.Cached))+th.Dim("  buffers ")+th.S().Render(ui.Bytes(s.Buffers)))
	if spare := h - 3 - len(lines); spare >= 3 {
		lines = append(lines, chartBlock(th, s.History, innerW, spare, th.Info))
	} else {
		lines = append(lines, th.Dim("hist  ")+ui.Sparkline(th, s.History, max(1, innerW-6), 100, th.Info))
	}
	return ui.Tile(th, "Memory", strings.Join(lines, "\n"), w, h)
}

func (t *Tab) diskTile(w, h int) string {
	th := t.ctx.Theme
	it, ok := core.Get[disk.Snapshot](t.ctx.Store, disk.Key)
	if !ok {
		return ui.Tile(th, "Disks", th.Dim("reading…"), w, h)
	}
	innerW := w - 4
	labelW := min(14, max(6, innerW/4))
	mounts := it.Value.Mounts
	suffixes := make([]string, len(mounts))
	suffixW := 0
	for i, m := range mounts {
		suffixes[i] = ui.Bytes(m.Used) + "/" + ui.Bytes(m.Total) + " " + m.Fstype
		suffixW = max(suffixW, len(suffixes[i]))
	}
	if innerW-labelW-suffixW-7 < 6 { // narrow: drop the fstype
		suffixW = 0
		for i, m := range mounts {
			suffixes[i] = ui.Bytes(m.Used) + "/" + ui.Bytes(m.Total)
			suffixW = max(suffixW, len(suffixes[i]))
		}
	}
	barW := max(4, innerW-labelW-suffixW-7)
	var lines []string
	for i, m := range mounts {
		label := m.Mountpoints[0]
		if len(m.Mountpoints) > 1 {
			label += fmt.Sprintf(" +%d", len(m.Mountpoints)-1)
		}
		lines = append(lines, fmt.Sprintf("%s %s %s %s", th.S().Render(ui.PadRight(label, labelW)), ui.Bar(th, m.UsedPct, barW),
			th.C(th.Level(m.UsedPct)).Render(ui.Pct(m.UsedPct)), th.Dim(suffixes[i])))
	}
	if len(lines) == 0 {
		lines = append(lines, th.Dim("no block filesystems found"))
	}
	if it.Err != nil {
		lines = append(lines, th.C(th.Crit).Render(it.Err.Error()))
	}
	return ui.Tile(th, "Disks", strings.Join(lines, "\n"), w, h)
}

// chartBlock is a history chart (0–100 %) with a dim axis label column.
func chartBlock(th *ui.Theme, hist []float64, w, h int, color lipgloss.Color) string {
	labels := make([]string, h)
	for i := range labels {
		labels[i] = "     "
	}
	labels[0] = th.Dim(" 100%")
	labels[h-1] = th.Dim("   0%")
	chart := strings.Split(ui.Chart(th, hist, max(1, w-6), h, 100, color), "\n")
	for i := range chart {
		chart[i] = labels[i] + " " + chart[i]
	}
	return strings.Join(chart, "\n")
}

func (t *Tab) grid(w, h int) string {
	th := t.ctx.Theme
	cols := gridCols(w, len(t.tiles))
	rows := h / rowH
	var out []string
	for r := 0; r < rows; r++ {
		var cells []string
		for c := 0; c < cols; c++ {
			i := r*cols + c
			if i >= len(t.tiles) {
				break
			}
			cw := w / cols
			if c == cols-1 {
				cw = w - cw*(cols-1)
			}
			tile := t.tiles[i]
			cell := ui.Tile(th, tile.Title, tile.Body(cw-4, rowH-3), cw, rowH)
			if tile.Tab != "" {
				cell = ui.Mark(ui.TabZone{Title: tile.Tab}, cell)
			}
			cells = append(cells, cell)
		}
		if len(cells) > 0 {
			out = append(out, lipgloss.JoinHorizontal(lipgloss.Top, cells...))
		}
	}
	return strings.Join(out, "\n")
}
