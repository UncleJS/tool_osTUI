// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 UncleJS

package storagetab

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"

	"github.com/UncleJS/tool_osTUI/internal/collect/power"
	"github.com/UncleJS/tool_osTUI/internal/collect/sensors"
	"github.com/UncleJS/tool_osTUI/internal/collect/storage"
	"github.com/UncleJS/tool_osTUI/internal/core"
	"github.com/UncleJS/tool_osTUI/internal/state"
	"github.com/UncleJS/tool_osTUI/internal/ui"
)

func emptyCtx() *core.Ctx {
	th := ui.Dark()
	cfg := state.Defaults()
	return &core.Ctx{Store: core.NewStore(), Theme: &th, Config: &cfg}
}

func fullCtx() *core.Ctx {
	c := emptyCtx()
	hist := []float64{0, 1e6, 3e6, 2e5, 9e6, 4e6}
	core.Put(c.Store, storage.Key, storage.Snapshot{
		Disks: []storage.DiskIO{
			{Name: "nvme0n1", ReadBps: 2.5e6, WriteBps: 4e5, ReadIOPS: 120, WriteIOPS: 30, Util: 12, ReadHistory: hist, WriteHistory: hist},
			{Name: "sda", ReadBps: 0, WriteBps: 1e3, Util: 95, ReadHistory: hist[:3], WriteHistory: hist[:2]},
		},
		TotalRead: 2.5e6, TotalWrite: 4.01e5,
		Btrfs: []storage.BtrfsFS{{UUID: "cab92bb6-7fc5", Label: "fedora", Devices: []string{"dm-0"},
			DeviceLabels: []string{"nvme0n1p3 (LUKS)"}, DeviceSize: 997409685504,
			Unallocated: 520e9, Used: 350e9, FreeEst: 623e9, Allocs: []storage.BtrfsAlloc{
				{Type: "data", Profile: "single", Total: 450e9, Used: 347e9, DiskTotal: 450e9},
				{Type: "metadata", Profile: "dup", Total: 6e9, Used: 3e9, DiskTotal: 12e9},
				{Type: "system", Profile: "dup", Total: 32e6, Used: 1e5, DiskTotal: 64e6},
			}}},
		Health: storage.Health{At: time.Now(), Drives: []storage.Drive{{
			Kind: "NVMe", Model: "CT1000P3PSSD8", Serial: "********8627", Device: "/dev/nvme0n1", Size: 1000204886016,
			Health: storage.HealthOK, TempC: 41, PowerOnHours: 9075, HavePOH: true, PercentUsed: 10, AvailSpare: 100,
			SpareThresh: 5, MediaErrors: 0, UnsafeShutdowns: 61, PowerCycles: 807, DataRead: 12e12, DataWritten: 30e12,
		}}},
	}, nil)
	cpu := sensors.Reading{Chip: "k10temp", Temp: sensors.Temp{Label: "Tctl", C: 62.5}}
	core.Put(c.Store, sensors.Key, sensors.Snapshot{
		Chips: []sensors.Chip{
			{Name: "k10temp", Temps: []sensors.Temp{{Label: "Tctl", C: 62.5}}},
			{Name: "nvme", Temps: []sensors.Temp{{Label: "Composite", C: 42.85, Max: 85.85, Crit: 87.85}}},
			{Name: "amdgpu", Temps: []sensors.Temp{{Label: "edge", C: 54}}},
		},
		CPU: &cpu, Hottest: &cpu, CPUHistory: []float64{50, 55, 62.5},
	}, nil)
	core.Put(c.Store, power.Key, power.Snapshot{Profile: "balanced"}, nil)
	return c
}

func checkSize(t *testing.T, out string, w, h int) {
	t.Helper()
	lines := strings.Split(out, "\n")
	if len(lines) != h {
		t.Fatalf("%dx%d: got %d lines", w, h, len(lines))
	}
	for i, l := range lines {
		if got := ansi.StringWidth(l); got != w {
			t.Fatalf("%dx%d: line %d width %d: %q", w, h, i, got, ansi.Strip(l))
		}
	}
}

func TestViewSizes(t *testing.T) {
	for _, c := range []*core.Ctx{emptyCtx(), fullCtx()} {
		tab := NewTab(c).(*Tab)
		for _, sz := range [][2]int{{100, 30}, {160, 45}, {220, 60}, {69, 24}, {60, 20}, {40, 10}, {20, 5}, {8, 2}} {
			checkSize(t, tab.View(sz[0], sz[1]), sz[0], sz[1])
		}
	}
}

func TestViewContent(t *testing.T) {
	tab := NewTab(fullCtx()).(*Tab)
	out := ansi.Strip(tab.View(160, 45))
	for _, want := range []string{"Disk I/O", "nvme0n1", "CT1000P3PSSD8", "********8627", "9075 h", "fedora", "nvme0n1p3 (LUKS)", "disk used", "free", "raw)", "unreserved",
		"Tctl", "Composite", "balanced", "press s"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in\n%s", want, out)
		}
	}
	if strings.Contains(out, "25054DEC8627") {
		t.Error("serial not masked")
	}
}

func key(s string) tea.KeyMsg {
	if s == "esc" {
		return tea.KeyMsg{Type: tea.KeyEsc}
	}
	return tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(s)}
}

func write(t *testing.T, p string, n int) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(strings.Repeat("x", n)), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestScanFlow(t *testing.T) {
	dir := t.TempDir()
	write(t, filepath.Join(dir, "big", "a.bin"), 300_000)
	write(t, filepath.Join(dir, "big", "sub", "b.bin"), 200_000)
	write(t, filepath.Join(dir, "small.txt"), 10)
	for i := 0; i < 20; i++ {
		write(t, filepath.Join(dir, "many", string(rune('a'+i))+".txt"), 5000)
	}
	tab := NewTab(fullCtx()).(*Tab)
	tab.home = dir
	cmd := tab.Update(key("s"))
	if cmd == nil || !(tab.scan != nil) {
		t.Fatal("scan did not start")
	}
	for i := 0; cmd != nil && i < 1000; i++ {
		cmd = tab.Update(cmd())
	}
	if (tab.scan != nil) || tab.result == nil {
		t.Fatal("scan did not finish")
	}
	if len(tab.result.Top) != 3 || tab.result.Top[0].Name != "big" {
		t.Fatalf("top = %+v", tab.result.Top)
	}
	out := ansi.Strip(tab.View(100, 30))
	if !strings.Contains(out, "big/") || !strings.Contains(out, "small.txt") {
		t.Errorf("scan results missing:\n%s", out)
	}
	tab.Update(key("j"))
	tab.Update(key("G"))
	if tab.offset != 0 { // all three rows fit, nothing to scroll
		t.Errorf("offset %d", tab.offset)
	}
	checkSize(t, tab.View(100, 30), 100, 30)

	// Stale messages from an old scan are ignored.
	if c := tab.Update(storage.ScanDoneMsg{ID: 99}); c != nil || tab.result.Top[0].Name != "big" {
		t.Error("stale done message applied")
	}
	if c := tab.Update(storage.ScanProgressMsg{ID: 99}); c != nil {
		t.Error("stale progress continued")
	}
}

func TestScanCancel(t *testing.T) {
	dir := t.TempDir()
	for i := 0; i < 30; i++ {
		write(t, filepath.Join(dir, "d"+string(rune('a'+i%26))+string(rune('a'+i/26)), "f"), 100)
	}
	tab := NewTab(emptyCtx()).(*Tab)
	tab.home = dir
	cmd := tab.Update(key("s"))
	tab.Update(key("esc"))
	for i := 0; cmd != nil && i < 1000; i++ {
		cmd = tab.Update(cmd())
	}
	if (tab.scan != nil) || tab.result == nil {
		t.Fatal("scan did not end after cancel")
	}
	checkSize(t, tab.View(100, 30), 100, 30)
}

func TestHeights(t *testing.T) {
	secs := []ui.Section{{Want: 3}, {Want: 5, Min: 1}, {Want: 2, Grow: true}}
	sum := func(hs []int) (n int) {
		for _, h := range hs {
			n += h
		}
		return n
	}
	for _, h := range []int{40, 19, 12, 9, 5, 2} {
		hs := ui.Heights(secs, h)
		if sum(hs) != h && h >= 3 {
			t.Errorf("h=%d: %v sums to %d", h, hs, sum(hs))
		}
		for _, x := range hs {
			if x != 0 && x < 3 {
				t.Errorf("h=%d: box of %d rows", h, x)
			}
		}
	}
	if hs := ui.Heights(secs, 40); hs[2] != 40-6-8 {
		t.Errorf("grow box got %v", hs)
	}
}
