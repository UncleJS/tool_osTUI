// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 UncleJS

package dashboard

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"

	"github.com/UncleJS/tool_osTUI/internal/collect/cpu"
	"github.com/UncleJS/tool_osTUI/internal/collect/disk"
	"github.com/UncleJS/tool_osTUI/internal/collect/mem"
	"github.com/UncleJS/tool_osTUI/internal/collect/sysinfo"
	"github.com/UncleJS/tool_osTUI/internal/core"
	"github.com/UncleJS/tool_osTUI/internal/state"
	"github.com/UncleJS/tool_osTUI/internal/ui"
)

func testCtx() *core.Ctx {
	th := ui.Dark()
	cfg := state.Defaults()
	c := &core.Ctx{Store: core.NewStore(), Theme: &th, Config: &cfg}
	core.Put(c.Store, sysinfo.Key, sysinfo.Snapshot{Hostname: "box", OS: "Fedora Linux 44", Kernel: "7.3.3"}, nil)
	core.Put(c.Store, cpu.Key, cpu.Snapshot{Model: "Test CPU", Total: 42, PerCore: make([]float64, 16), History: []float64{1, 50, 99}}, nil)
	core.Put(c.Store, mem.Key, mem.Snapshot{Total: 16 << 30, Used: 8 << 30, UsedPct: 50}, nil)
	core.Put(c.Store, disk.Key, disk.Snapshot{Mounts: []disk.Mount{{Mountpoints: []string{"/", "/home"}, Fstype: "btrfs", Total: 1 << 40, Used: 1 << 39, UsedPct: 50}}}, nil)
	return c
}

func TestViewExactSize(t *testing.T) {
	c := testCtx()
	tiles := []core.DashTile{{Title: "Updates", Body: func(w, h int) string { return "3 pending" }}}
	tab := New(c, tiles, []HeaderBadge{func() string { return "reboot needed" }})
	for _, sz := range [][2]int{{80, 24}, {120, 40}, {200, 60}, {40, 10}} {
		out := tab.View(sz[0], sz[1])
		lines := strings.Split(out, "\n")
		if len(lines) != sz[1] {
			t.Fatalf("%v: height %d", sz, len(lines))
		}
		for i, l := range lines {
			if w := ansi.StringWidth(l); w != sz[0] {
				t.Fatalf("%v: line %d width %d", sz, i, w)
			}
		}
	}
	out := ansi.Strip(tab.View(120, 40))
	for _, want := range []string{"box", "CPU · Test CPU", "Memory", "Disks", "/ +1", "Updates", "3 pending", "reboot needed"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q", want)
		}
	}
}

func TestViewEmptyStore(t *testing.T) {
	th := ui.Dark()
	cfg := state.Defaults()
	c := &core.Ctx{Store: core.NewStore(), Theme: &th, Config: &cfg}
	out := ansi.Strip(New(c, nil, nil).View(100, 30))
	if !strings.Contains(out, "sampling") {
		t.Fatal("expected sampling placeholder")
	}
}
