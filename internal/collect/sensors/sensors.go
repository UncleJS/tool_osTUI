// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 UncleJS

// Package sensors reads hwmon temperatures and fan speeds from sysfs.
package sensors

import (
	"context"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"github.com/charmbracelet/lipgloss"

	"github.com/UncleJS/tool_osTUI/internal/core"
	"github.com/UncleJS/tool_osTUI/internal/ui"
)

// Key is the store key.
const Key = "sensors"

// DefaultRoot is the sysfs hwmon class directory.
const DefaultRoot = "/sys/class/hwmon"

// HistoryLen is how many CPU temperature samples are kept.
const HistoryLen = 120

// Temp is one temperature input in °C. Max/Crit are 0 when unknown.
type Temp struct {
	Label string
	C     float64
	Max   float64
	Crit  float64
}

// Fan is one fan input.
type Fan struct {
	Chip  string
	Label string
	RPM   int
}

// Chip is one hwmon device.
type Chip struct {
	Name  string // driver name; duplicates get " #2", " #3"…
	Dev   string // hwmonN
	Temps []Temp
	Fans  []Fan
}

// Reading is a temperature with its chip, used for summaries.
type Reading struct {
	Chip string
	Temp
}

// Snapshot is one sensors sample.
type Snapshot struct {
	Chips      []Chip
	CPU        *Reading // nil when no CPU sensor was found
	GPU        *Reading
	NVMe       *Reading
	Hottest    *Reading
	Fans       []Fan
	CPUHistory []float64 // oldest first
}

// Read scans a hwmon class directory. A missing directory yields no chips.
func Read(root string) ([]Chip, error) {
	ents, err := os.ReadDir(root)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	var names []string
	for _, e := range ents {
		if strings.HasPrefix(e.Name(), "hwmon") {
			names = append(names, e.Name())
		}
	}
	sort.Slice(names, func(i, j int) bool { return hwmonIndex(names[i]) < hwmonIndex(names[j]) })
	seen := map[string]int{}
	var chips []Chip
	for _, n := range names {
		dir := filepath.Join(root, n)
		name := readStr(filepath.Join(dir, "name"))
		if name == "" {
			name = n
		}
		seen[name]++
		c := Chip{Name: name, Dev: n}
		if seen[name] > 1 {
			c.Name = fmt.Sprintf("%s #%d", name, seen[name])
		}
		c.Temps, c.Fans = readInputs(dir, c.Name)
		if len(c.Temps) > 0 || len(c.Fans) > 0 {
			chips = append(chips, c)
		}
	}
	return chips, nil
}

func hwmonIndex(s string) int {
	n, err := strconv.Atoi(strings.TrimPrefix(s, "hwmon"))
	if err != nil {
		return math.MaxInt32
	}
	return n
}

func readInputs(dir, chip string) ([]Temp, []Fan) {
	ents, err := os.ReadDir(dir)
	if err != nil {
		return nil, nil
	}
	type idx struct {
		kind string
		n    int
	}
	var inputs []idx
	for _, e := range ents {
		name := e.Name()
		for _, kind := range []string{"temp", "fan"} {
			if strings.HasPrefix(name, kind) && strings.HasSuffix(name, "_input") {
				n, err := strconv.Atoi(strings.TrimSuffix(strings.TrimPrefix(name, kind), "_input"))
				if err == nil {
					inputs = append(inputs, idx{kind, n})
				}
			}
		}
	}
	sort.Slice(inputs, func(i, j int) bool {
		if inputs[i].kind != inputs[j].kind {
			return inputs[i].kind > inputs[j].kind // temp before fan
		}
		return inputs[i].n < inputs[j].n
	})
	var temps []Temp
	var fans []Fan
	for _, in := range inputs {
		base := filepath.Join(dir, fmt.Sprintf("%s%d", in.kind, in.n))
		label := readStr(base + "_label")
		if label == "" {
			label = fmt.Sprintf("%s%d", in.kind, in.n)
		}
		v, ok := readInt(base + "_input")
		if !ok {
			continue
		}
		if in.kind == "fan" {
			fans = append(fans, Fan{Chip: chip, Label: label, RPM: int(v)})
			continue
		}
		t := Temp{Label: label, C: milli(v)}
		if t.C < -60 || t.C > 200 {
			continue // disconnected/bogus input
		}
		if m, ok := readInt(base + "_max"); ok {
			t.Max = sane(milli(m))
		}
		if c, ok := readInt(base + "_crit"); ok {
			t.Crit = sane(milli(c))
		}
		temps = append(temps, t)
	}
	return temps, fans
}

func milli(v int64) float64 { return float64(v) / 1000 }

// sane drops thresholds that are clearly placeholders (e.g. 65261.85°C).
func sane(v float64) float64 {
	if v <= 0 || v > 200 {
		return 0
	}
	return v
}

func readStr(p string) string {
	b, err := os.ReadFile(p)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

func readInt(p string) (int64, bool) {
	s := readStr(p)
	if s == "" {
		return 0, false
	}
	v, err := strconv.ParseInt(s, 10, 64)
	return v, err == nil
}

var (
	cpuChips  = []string{"k10temp", "zenpower", "coretemp", "cpu_thermal", "cpu-thermal", "soc_thermal"}
	cpuLabels = []string{"Tctl", "Tdie", "Package id 0", "CPU", ""}
	gpuChips  = []string{"amdgpu", "nouveau", "radeon", "i915", "xe", "nvidia"}
	gpuLabels = []string{"edge", "junction", "GPU", ""}
)

// Summarize derives CPU/GPU/NVMe/hottest readings and the flat fan list.
func Summarize(chips []Chip) Snapshot {
	s := Snapshot{Chips: chips}
	s.CPU = pick(chips, cpuChips, cpuLabels)
	if s.CPU == nil { // fall back to a thinkpad/acpitz CPU-labelled sensor
		s.CPU = pickLabel(chips, "CPU")
	}
	if s.CPU == nil {
		s.CPU = pick(chips, []string{"acpitz"}, []string{""})
	}
	s.GPU = pick(chips, gpuChips, gpuLabels)
	s.NVMe = pick(chips, []string{"nvme"}, []string{"Composite", ""})
	for _, c := range chips {
		for _, t := range c.Temps {
			if s.Hottest == nil || t.C > s.Hottest.C {
				s.Hottest = &Reading{Chip: c.Name, Temp: t}
			}
		}
		s.Fans = append(s.Fans, c.Fans...)
	}
	return s
}

func baseName(n string) string {
	if i := strings.Index(n, " #"); i >= 0 {
		return n[:i]
	}
	return n
}

// pick returns the first temp on a chip from names whose label matches the
// preferred labels in order ("" = first input).
func pick(chips []Chip, names, labels []string) *Reading {
	for _, want := range names {
		for _, c := range chips {
			if baseName(c.Name) != want || len(c.Temps) == 0 {
				continue
			}
			for _, l := range labels {
				for _, t := range c.Temps {
					if l == "" || strings.EqualFold(t.Label, l) {
						return &Reading{Chip: c.Name, Temp: t}
					}
				}
			}
		}
	}
	return nil
}

func pickLabel(chips []Chip, label string) *Reading {
	for _, c := range chips {
		for _, t := range c.Temps {
			if strings.EqualFold(t.Label, label) {
				return &Reading{Chip: c.Name, Temp: t}
			}
		}
	}
	return nil
}

// Sampler keeps the CPU temperature history between samples.
type Sampler struct {
	Root string
	hist []float64
}

// Sample reads every chip and appends the CPU temperature to the history.
func (s *Sampler) Sample(context.Context) (Snapshot, error) {
	root := s.Root
	if root == "" {
		root = DefaultRoot
	}
	chips, err := Read(root)
	if err != nil {
		return Snapshot{}, err
	}
	snap := Summarize(chips)
	if snap.CPU != nil {
		s.hist = append(s.hist, snap.CPU.C)
		if len(s.hist) > HistoryLen {
			s.hist = s.hist[len(s.hist)-HistoryLen:]
		}
	}
	snap.CPUHistory = append([]float64(nil), s.hist...)
	return snap, nil
}

// NewModule polls sensors on the medium interval.
func NewModule(c *core.Ctx) core.Component {
	s := &Sampler{}
	return &core.Poller[Snapshot]{Key: Key, Every: core.Seconds(c.Config.Refresh.Medium), Store: c.Store, Fn: s.Sample}
}

// Thresholds returns the warn and crit temperatures for a reading. CPU
// sensors warn at 80°C and are critical at 90°C or the chip's crit, if lower.
// Other sensors use the chip's max/crit when known, else 80/90.
func Thresholds(r Reading, isCPU bool) (warn, crit float64) {
	warn, crit = 80, 90
	if isCPU {
		if r.Crit > 0 && r.Crit < crit {
			crit = r.Crit
		}
		return min(warn, crit), crit
	}
	if r.Crit > 0 {
		crit = r.Crit
	}
	if r.Max > 0 {
		warn = r.Max
	}
	return min(warn, crit), crit
}

// Color picks ok/warn/crit for a reading.
func Color(th *ui.Theme, r Reading, isCPU bool) lipgloss.Color {
	warn, crit := Thresholds(r, isCPU)
	switch {
	case r.C >= crit:
		return th.Crit
	case r.C >= warn:
		return th.Warn
	default:
		return th.Ok
	}
}

// IsCPUChip reports whether a chip name is a CPU sensor driver.
func IsCPUChip(name string) bool {
	for _, n := range cpuChips {
		if baseName(name) == n {
			return true
		}
	}
	return false
}

// FormatC renders a temperature like "62.5°C".
func FormatC(c float64) string { return fmt.Sprintf("%.1f°C", c) }

// FanSummary renders fans compactly: "2400 rpm, 0 rpm" or "none".
func FanSummary(fans []Fan) string {
	if len(fans) == 0 {
		return "none"
	}
	parts := make([]string, 0, len(fans))
	for _, f := range fans {
		parts = append(parts, fmt.Sprintf("%d rpm", f.RPM))
	}
	return strings.Join(parts, ", ")
}

// DashTile shows CPU temp with history, GPU/NVMe temps and fans.
func DashTile(c *core.Ctx) core.DashTile {
	return core.DashTile{Title: "Sensors", Body: func(w, h int) string { return TileBody(c, w, h) }}
}

// TileBody renders the dashboard tile body (also used by the storage tab).
func TileBody(c *core.Ctx, w, h int) string {
	th := c.Theme
	it, ok := core.Get[Snapshot](c.Store, Key)
	if !ok {
		return ui.FitBlock(th.Dim("reading…"), w, h)
	}
	s := it.Value
	if len(s.Chips) == 0 {
		msg := th.Dim("not available (no hwmon sensors)")
		if it.Err != nil {
			msg = th.C(th.Crit).Render(it.Err.Error())
		}
		return ui.FitBlock(msg, w, h)
	}
	val := func(r *Reading, cpu bool) string {
		if r == nil {
			return th.Dim("n/a")
		}
		return th.C(Color(th, *r, cpu)).Render(FormatC(r.C))
	}
	var lines []string
	cpuLine := th.Dim("CPU  ") + val(s.CPU, true)
	if s.CPU != nil && len(s.CPUHistory) > 1 {
		used := 5 + len(FormatC(s.CPU.C)) + 1
		if sw := w - used; sw >= 4 {
			cpuLine += " " + ui.Sparkline(th, s.CPUHistory, sw, 100, th.Accent)
		}
	}
	lines = append(lines, cpuLine)
	lines = append(lines, th.Dim("GPU  ")+val(s.GPU, false)+th.Dim("  NVMe ")+val(s.NVMe, false))
	if s.Hottest != nil {
		lines = append(lines, th.Dim("max  ")+th.C(Color(th, *s.Hottest, IsCPUChip(s.Hottest.Chip))).Render(FormatC(s.Hottest.C))+
			th.Dim(" "+s.Hottest.Chip+" "+s.Hottest.Label))
	}
	lines = append(lines, th.Dim("fans ")+th.S().Render(FanSummary(s.Fans)))
	return ui.FitBlock(strings.Join(lines, "\n"), w, h)
}
