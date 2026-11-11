// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 UncleJS

// Package storagetab is the Storage tab: disk I/O, drive health, btrfs
// allocation, sensors, power and an on-demand "biggest in $HOME" scan.
package storagetab

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"

	"github.com/UncleJS/tool_osTUI/internal/collect/power"
	"github.com/UncleJS/tool_osTUI/internal/collect/sensors"
	"github.com/UncleJS/tool_osTUI/internal/collect/storage"
	"github.com/UncleJS/tool_osTUI/internal/core"
	"github.com/UncleJS/tool_osTUI/internal/timefmt"
	"github.com/UncleJS/tool_osTUI/internal/ui"
)

// Tab is the Storage tab.
type Tab struct {
	ctx     *core.Ctx
	home    string
	homeErr error
	now     func() time.Time

	nextID   int
	scan     *storage.Scan // running scan, nil when idle
	progress storage.ScanProgress
	result   *storage.ScanResult
	offset   int // scroll offset into result.Top
	listH    int // rows shown last render (for paging)
}

// NewTab creates the Storage tab.
func NewTab(c *core.Ctx) core.Tab {
	home, err := os.UserHomeDir()
	return &Tab{ctx: c, home: home, homeErr: err, now: time.Now}
}

func (t *Tab) Title() string   { return "Storage" }
func (t *Tab) Init() tea.Cmd   { return nil }
func (t *Tab) Capturing() bool { return false }

// Help lists the tab's keys.
func (t *Tab) Help() []core.KeyHelp {
	return []core.KeyHelp{
		{Key: "s", Desc: "scan $HOME for the biggest directories (again)"},
		{Key: "esc", Desc: "cancel the running scan"},
		{Key: "↑↓/j/k/pgup/pgdn", Desc: "scroll the scan results"},
		{Key: "r", Desc: "refresh (also re-reads drive health)"},
	}
}

// Scanning reports whether a scan is running.
func (t *Tab) Scanning() bool { return t.scan != nil }

func (t *Tab) startScan() tea.Cmd {
	if t.homeErr != nil || t.home == "" {
		return nil
	}
	if t.scan != nil {
		t.scan.Cancel()
	}
	t.nextID++
	t.scan = storage.NewScan(t.nextID, t.home)
	t.progress = storage.ScanProgress{}
	t.offset = 0
	return t.scan.Start()
}

// Update handles keys (active tab only) and scan messages.
func (t *Tab) Update(msg tea.Msg) tea.Cmd {
	switch m := msg.(type) {
	case storage.ScanProgressMsg:
		if t.scan == nil || m.ID != t.scan.ID {
			return nil // stale scan: let its chain end
		}
		t.progress = m.Progress
		return t.scan.Wait()
	case storage.ScanDoneMsg:
		if t.scan == nil || m.ID != t.scan.ID {
			return nil
		}
		r := m.Result
		t.result, t.scan, t.offset = &r, nil, 0
		return nil
	case tea.KeyMsg:
		return t.key(m.String())
	}
	return nil
}

func (t *Tab) key(k string) tea.Cmd {
	switch k {
	case "s":
		return t.startScan()
	case "esc":
		if t.scan != nil {
			t.scan.Cancel()
		}
		return nil
	}
	if t.result == nil {
		return nil
	}
	page := max(1, t.listH)
	switch k {
	case "down", "j":
		t.offset++
	case "up", "k":
		t.offset--
	case "pgdown", " ":
		t.offset += page
	case "pgup":
		t.offset -= page
	case "home", "g":
		t.offset = 0
	case "end", "G":
		t.offset = len(t.result.Top)
	}
	t.clampOffset()
	return nil
}

func (t *Tab) clampOffset() {
	if t.result == nil {
		t.offset = 0
		return
	}
	t.offset = max(0, min(t.offset, len(t.result.Top)-max(1, t.listH)))
}

// View renders the tab at exactly w×h.
func (t *Tab) View(w, h int) string {
	th := t.ctx.Theme
	if w < 1 || h < 1 {
		return ""
	}
	left := []section{t.ioSection(), t.healthSection(), t.btrfsSection()}
	right := []section{t.sensorsSection(), t.powerSection(), t.scanSection()}
	if w < 70 { // one column, most useful first
		return column(th, []section{left[0], left[1], right[2], left[2], right[0], right[1]}, -1, w, h)
	}
	lw := w * 11 / 20
	return columns(column(th, left, -1, lw, h), column(th, right, -1, w-lw, h), w, h)
}

func (t *Tab) storage() (storage.Snapshot, bool) {
	it, ok := core.Get[storage.Snapshot](t.ctx.Store, storage.Key)
	return it.Value, ok
}

func (t *Tab) ioSection() section {
	th := t.ctx.Theme
	s, ok := t.storage()
	n := len(s.Disks)
	return section{title: "Disk I/O", want: 1 + 2*n, min: 1 + n, render: func(iw, ih int) []string {
		switch {
		case !ok:
			return []string{th.Dim("sampling…")}
		case s.IOErr != "":
			return []string{th.C(th.Crit).Render(s.IOErr)}
		}
		lines := []string{th.Dim("total  R ") + th.C(th.Info).Render(ui.Rate(s.TotalRead)) + th.Dim("  W ") + th.C(th.Accent).Render(ui.Rate(s.TotalWrite))}
		spark := ih >= 1+2*n
		for _, d := range s.Disks {
			line := ui.PadRight(th.S().Render(d.Name), 9) +
				th.Dim("R ") + th.C(th.Info).Render(ui.PadLeft(ui.Rate(d.ReadBps), 11)) +
				th.Dim("  W ") + th.C(th.Accent).Render(ui.PadLeft(ui.Rate(d.WriteBps), 11))
			if iw >= 60 {
				line += th.Dim(fmt.Sprintf("  %5.0f IOPS", d.ReadIOPS+d.WriteIOPS))
			}
			lines = append(lines, line+th.Dim("  util ")+th.C(th.Level(d.Util)).Render(ui.Pct(d.Util)))
			if spark {
				lines = append(lines, ui.PadRight("", 9)+ui.Sparkline(th, sumHist(d.ReadHistory, d.WriteHistory), max(1, iw-9), 0, th.Info))
			}
		}
		if n == 0 {
			lines = append(lines, th.Dim("no disks"))
		}
		return lines
	}}
}

func sumHist(a, b []float64) []float64 {
	out := make([]float64, max(len(a), len(b)))
	for i := range out {
		if i < len(a) {
			out[i] += a[i]
		}
		if i < len(b) {
			out[i] += b[i]
		}
	}
	return out
}

func (t *Tab) healthSection() section {
	th := t.ctx.Theme
	s, ok := t.storage()
	hl := s.Health
	want := 1
	if len(hl.Drives) > 0 {
		want = 5*len(hl.Drives) + 1
	}
	return section{title: "Drive health (UDisks2)", want: want, min: max(1, len(hl.Drives)), render: func(iw, ih int) []string {
		switch {
		case !ok || hl.At.IsZero():
			return []string{th.Dim("reading…")}
		case hl.Err != "":
			return []string{th.Dim(hl.Err)}
		case len(hl.Drives) == 0:
			return []string{th.Dim("no drives reported")}
		}
		detail := ih >= want-1
		var lines []string
		for _, d := range hl.Drives {
			lines = append(lines, storage.DriveSummary(th, d))
			if !detail {
				continue
			}
			lines = append(lines, driveDetails(th, d)...)
		}
		if ih > len(lines) {
			lines = append(lines, th.Dim("checked "+timefmt.Local(hl.At)+" · every "+timefmt.Duration(storage.HealthEvery)))
		}
		return lines
	}}
}

func driveDetails(th *ui.Theme, d storage.Drive) []string {
	sep := th.Dim(" · ")
	kv := func(k, v string) string { return th.Dim(k+" ") + th.S().Render(v) }
	var l1 []string
	if d.Model != "" {
		l1 = append(l1, th.S().Render(d.Model))
	}
	if d.Kind != "" {
		l1 = append(l1, th.Dim(d.Kind))
	}
	if d.Size > 0 {
		l1 = append(l1, th.S().Render(ui.Bytes(d.Size)))
	}
	if d.Revision != "" {
		l1 = append(l1, kv("fw", d.Revision))
	}
	var l2 []string
	if d.Serial != "" {
		l2 = append(l2, kv("serial", d.Serial))
	}
	if d.HavePOH {
		l2 = append(l2, th.S().Render(fmt.Sprintf("%d h", d.PowerOnHours))+th.Dim(" on"))
	}
	if d.PowerCycles >= 0 {
		l2 = append(l2, th.S().Render(fmt.Sprint(d.PowerCycles))+th.Dim(" cycles"))
	}
	var l3 []string
	if d.AvailSpare >= 0 {
		col := th.Ok
		if d.SpareThresh >= 0 && d.AvailSpare <= d.SpareThresh {
			col = th.Crit
		}
		l3 = append(l3, th.Dim("spare ")+th.C(col).Render(fmt.Sprintf("%d%%", d.AvailSpare))+th.Dim(fmt.Sprintf(" (min %d%%)", d.SpareThresh)))
	}
	if d.MediaErrors >= 0 {
		col := th.Ok
		if d.MediaErrors > 0 {
			col = th.Crit
		}
		l3 = append(l3, th.Dim("media errors ")+th.C(col).Render(fmt.Sprint(d.MediaErrors)))
	}
	if d.UnsafeShutdowns >= 0 {
		l3 = append(l3, kv("unsafe", fmt.Sprint(d.UnsafeShutdowns)))
	}
	var l4 []string
	if d.DataRead > 0 || d.DataWritten > 0 {
		l4 = append(l4, kv("read", ui.Bytes(d.DataRead)), kv("written", ui.Bytes(d.DataWritten)))
	}
	if d.AttrErr != "" {
		l4 = append(l4, th.Dim("SMART attributes: "+d.AttrErr))
	}
	var out []string
	for _, l := range [][]string{l1, l2, l3, l4} {
		if len(l) > 0 {
			out = append(out, "  "+strings.Join(l, sep))
		}
	}
	return out
}

func (t *Tab) btrfsSection() section {
	th := t.ctx.Theme
	s, ok := t.storage()
	want := 1
	for _, fs := range s.Btrfs {
		want += 2 + len(fs.Allocs) + 1
	}
	return section{title: "Btrfs allocation", want: want, min: 1, grow: true, render: func(iw, ih int) []string {
		switch {
		case !ok:
			return []string{th.Dim("reading…")}
		case s.BtrfsErr != "":
			return []string{th.Dim(s.BtrfsErr)}
		case len(s.Btrfs) == 0:
			return []string{th.Dim("no btrfs filesystems mounted")}
		}
		var lines []string
		for _, fs := range s.Btrfs {
			lines = append(lines, btrfsLines(th, fs, iw)...)
		}
		return lines
	}}
}

// btrfsLines renders one filesystem: header, overall usage, one row per
// block-group type and the unallocated (unreserved) space. Chunk bars take
// the colour of the unreserved space: full chunks are normal on btrfs and
// only matter once no room is left to allocate new ones.
func btrfsLines(th *ui.Theme, fs storage.BtrfsFS, iw int) []string {
	name := fs.Label
	if name == "" {
		name = fs.UUID[:min(8, len(fs.UUID))]
	}
	devs := fs.DeviceLabels
	if len(devs) != len(fs.Devices) {
		devs = fs.Devices
	}
	hdr := th.S().Bold(true).Render(name) + th.Dim(" on "+strings.Join(devs, ", "))
	if fs.DeviceSize > 0 {
		hdr += th.Dim(" · ") + th.S().Render(ui.Bytes(fs.DeviceSize))
	}
	lines := []string{hdr}

	row := func(label string, pct float64, col lipgloss.Color, val, suffix string) string {
		bw := max(4, iw-16-ansi.StringWidth(val)-ansi.StringWidth(suffix))
		return label + ui.BarColor(th, pct, bw, col) + th.S().Render(val) + th.Dim(suffix)
	}

	unPct, col := 0.0, th.Ok
	if fs.DeviceSize > 0 {
		unPct = 100 * float64(fs.Unallocated) / float64(fs.DeviceSize)
		switch {
		case unPct < 5:
			col = th.Crit
		case unPct < 10:
			col = th.Warn
		}
		usedPct := 100 * float64(fs.Used) / float64(fs.DeviceSize)
		val := fmt.Sprintf(" %10s / %-10s %s", ui.Bytes(fs.Used), ui.Bytes(fs.DeviceSize), ui.Pct(usedPct))
		lines = append(lines, row(ui.PadRight(th.Dim("disk used"), 16), usedPct, th.Level(usedPct), val,
			" · ~"+ui.Bytes(fs.FreeEst)+" free"))
	}
	for _, a := range fs.Allocs {
		label := ui.PadRight(th.Dim(a.Type), 9) + ui.PadRight(th.Dim(a.Profile), 7)
		val := fmt.Sprintf(" %10s / %-10s %s", ui.Bytes(a.Used), ui.Bytes(a.Total), ui.Pct(a.UsedPct()))
		suffix := ""
		if a.RawRatio() > 1 {
			suffix = " (" + ui.Bytes(a.DiskTotal) + " raw)"
		}
		lines = append(lines, row(label, a.UsedPct(), col, val, suffix))
	}
	if fs.DeviceSize > 0 {
		lines = append(lines, th.Dim("unreserved ")+th.C(col).Render(ui.Bytes(fs.Unallocated))+
			th.Dim(fmt.Sprintf(" (%.0f%% of disk, free for new chunks)", unPct)))
	}
	return lines
}

func (t *Tab) sensorsSection() section {
	th := t.ctx.Theme
	it, ok := core.Get[sensors.Snapshot](t.ctx.Store, sensors.Key)
	s := it.Value
	want := 1
	for _, c := range s.Chips {
		want += len(c.Temps)
	}
	want += max(1, len(s.Fans))
	return section{title: "Sensors", want: want, min: 2, render: func(iw, ih int) []string {
		if !ok || len(s.Chips) == 0 || ih < want {
			return strings.Split(sensors.TileBody(t.ctx, iw, ih), "\n")
		}
		var lines []string
		lines = append(lines, strings.Split(sensors.TileBody(t.ctx, iw, 1), "\n")[0]) // CPU + sparkline
		for _, c := range s.Chips {
			cpu := sensors.IsCPUChip(c.Name)
			for _, tp := range c.Temps {
				r := sensors.Reading{Chip: c.Name, Temp: tp}
				extra := ""
				if tp.Crit > 0 {
					extra = " crit " + sensors.FormatC(tp.Crit)
				} else if tp.Max > 0 {
					extra = " max " + sensors.FormatC(tp.Max)
				}
				lines = append(lines, ui.PadRight(th.Dim(c.Name), 12)+ui.PadRight(th.S().Render(tp.Label), 12)+
					th.C(sensors.Color(th, r, cpu)).Render(ui.PadLeft(sensors.FormatC(tp.C), 8))+th.Dim(extra))
			}
		}
		if len(s.Fans) == 0 {
			lines = append(lines, th.Dim("fans: none reported"))
		}
		for _, f := range s.Fans {
			lines = append(lines, ui.PadRight(th.Dim(f.Chip), 12)+ui.PadRight(th.S().Render(f.Label), 12)+th.S().Render(ui.PadLeft(fmt.Sprintf("%d rpm", f.RPM), 8)))
		}
		return lines
	}}
}

func (t *Tab) powerSection() section {
	it, _ := core.Get[power.Snapshot](t.ctx.Store, power.Key)
	want := 3
	if len(it.Value.Batteries) > 0 {
		want = 4
	}
	return section{title: "Power", want: want, min: 1, render: func(iw, ih int) []string {
		return strings.Split(power.TileBody(t.ctx, iw, ih), "\n")
	}}
}

func (t *Tab) homeLabel() string {
	if t.home == "" {
		return "$HOME"
	}
	return "~ (" + t.home + ")"
}

func (t *Tab) scanSection() section {
	th := t.ctx.Theme
	return section{title: "Biggest in " + t.homeLabel(), want: 6, min: 2, grow: true, render: func(iw, ih int) []string {
		var lines []string
		if t.homeErr != nil {
			return []string{th.Dim("home directory unknown: " + t.homeErr.Error())}
		}
		if t.scan != nil {
			p := t.progress
			lines = append(lines, th.C(th.Accent).Render("scanning…")+th.Dim(fmt.Sprintf(" %d/%d · ", p.Done, p.Total))+
				th.S().Render(ui.Bytes(p.Bytes))+th.Dim(fmt.Sprintf(" · %d files · %s", p.Files, timefmt.Duration(p.Elapsed))))
			if p.Current != "" {
				lines = append(lines, th.Dim("in "+p.Current+" · esc cancels"))
			}
		}
		r := t.result
		if r == nil {
			if t.scan == nil {
				lines = append(lines, th.Dim("press ")+th.C(th.Accent).Render("s")+th.Dim(" to scan for the biggest entries"),
					th.Dim("(background, one filesystem, no symlinks)"))
			}
			return lines
		}
		if r.Err != nil {
			return append(lines, th.C(th.Crit).Render(r.Err.Error()))
		}
		sum := th.S().Render(ui.Bytes(r.Total)) + th.Dim(fmt.Sprintf(" in %d files · %s · %s", r.Files, timefmt.Duration(r.Duration), timefmt.Local(r.Started)))
		if r.Canceled {
			sum += th.C(th.Warn).Render(" · canceled (partial)")
		}
		if r.Skipped > 0 {
			sum += th.Dim(fmt.Sprintf(" · %d unreadable", r.Skipped))
		}
		lines = append(lines, sum)
		t.listH = max(0, ih-len(lines))
		t.clampOffset()
		var top uint64
		if len(r.Top) > 0 {
			top = r.Top[0].Size
		}
		for i := t.offset; i < len(r.Top) && len(lines) < ih; i++ {
			d := r.Top[i]
			name := d.Name
			if d.IsDir {
				name += string(filepath.Separator)
			}
			pct := 0.0
			if top > 0 {
				pct = 100 * float64(d.Size) / float64(top)
			}
			size := ui.PadLeft(ui.Bytes(d.Size), 10)
			nameW := max(8, iw/3)
			bw := max(3, iw-nameW-len(size)-2)
			lines = append(lines, ui.PadRight(th.S().Render(name), nameW)+" "+barNeutral(th, pct, bw)+" "+th.S().Render(size))
		}
		if len(r.Top) == 0 {
			lines = append(lines, th.Dim("(empty)"))
		}
		return lines
	}}
}

// barNeutral is a relative-size bar in the accent colour (size is not bad).
func barNeutral(th *ui.Theme, pct float64, w int) string {
	f := int(pct/100*float64(w) + 0.5)
	f = max(0, min(w, f))
	return th.C(th.Accent).Render(strings.Repeat("█", f)) + th.C(th.Border).Render(strings.Repeat("░", w-f))
}
