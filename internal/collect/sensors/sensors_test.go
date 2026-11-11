// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 UncleJS

package sensors

import (
	"context"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"

	"github.com/UncleJS/tool_osTUI/internal/core"
	"github.com/UncleJS/tool_osTUI/internal/state"
	"github.com/UncleJS/tool_osTUI/internal/ui"
)

func TestReadHostFixture(t *testing.T) {
	chips, err := Read("testdata/hwmon")
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, c := range chips {
		names = append(names, c.Name)
	}
	want := "acpitz,nvme,amdgpu,k10temp,spd5118,spd5118 #2,iwlwifi_1"
	if got := strings.Join(names, ","); got != want {
		t.Fatalf("chips = %s", got)
	}
	nv := chips[1]
	if len(nv.Temps) != 2 || nv.Temps[0].Label != "Composite" || nv.Temps[0].C != 42.85 ||
		nv.Temps[0].Max != 85.85 || nv.Temps[0].Crit != 87.85 {
		t.Fatalf("nvme = %+v", nv.Temps)
	}
	if nv.Temps[1].Max != 0 {
		t.Fatalf("bogus max not dropped: %+v", nv.Temps[1])
	}
	s := Summarize(chips)
	if s.CPU == nil || s.CPU.Chip != "k10temp" || s.CPU.Label != "Tctl" || s.CPU.C != 62.5 {
		t.Fatalf("cpu = %+v", s.CPU)
	}
	if s.GPU == nil || s.GPU.Label != "edge" || s.GPU.C != 54 {
		t.Fatalf("gpu = %+v", s.GPU)
	}
	if s.NVMe == nil || s.NVMe.Label != "Composite" {
		t.Fatalf("nvme = %+v", s.NVMe)
	}
	if s.Hottest == nil || s.Hottest.Chip != "k10temp" {
		t.Fatalf("hottest = %+v", s.Hottest)
	}
	if len(s.Fans) != 0 {
		t.Fatalf("fans = %+v", s.Fans)
	}
}

func TestReadFansAndThresholds(t *testing.T) {
	sm := &Sampler{Root: "testdata/hwmon_fans"}
	var s Snapshot
	for i := 0; i < 3; i++ {
		var err error
		if s, err = sm.Sample(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	if len(s.Fans) != 2 || s.Fans[0].RPM != 2400 || s.Fans[1].RPM != 0 || s.Fans[0].Chip != "thinkpad" {
		t.Fatalf("fans = %+v", s.Fans)
	}
	if s.CPU == nil || s.CPU.Chip != "coretemp" || s.CPU.C != 93 {
		t.Fatalf("cpu = %+v", s.CPU)
	}
	if len(s.CPUHistory) != 3 {
		t.Fatalf("history = %v", s.CPUHistory)
	}
	th := ui.Dark()
	if Color(&th, *s.CPU, true) != th.Crit {
		t.Fatal("93°C CPU should be critical")
	}
	if Color(&th, Reading{Temp: Temp{C: 81}}, true) != th.Warn {
		t.Fatal("81°C CPU should warn")
	}
	if Color(&th, Reading{Temp: Temp{C: 86, Max: 85.85, Crit: 87.85}}, false) != th.Warn {
		t.Fatal("NVMe above max should warn")
	}
	if Color(&th, Reading{Temp: Temp{C: 75, Crit: 70}}, true) != th.Crit {
		t.Fatal("CPU at chip crit should be critical")
	}
	if FanSummary(s.Fans) != "2400 rpm, 0 rpm" {
		t.Fatal(FanSummary(s.Fans))
	}
}

func TestMissingRoot(t *testing.T) {
	chips, err := Read("testdata/does-not-exist")
	if err != nil || len(chips) != 0 {
		t.Fatalf("chips=%v err=%v", chips, err)
	}
}

func TestTileBody(t *testing.T) {
	th := ui.Dark()
	cfg := state.Defaults()
	c := &core.Ctx{Store: core.NewStore(), Theme: &th, Config: &cfg}
	if out := ansi.Strip(TileBody(c, 30, 4)); !strings.Contains(out, "reading") {
		t.Fatal(out)
	}
	sm := &Sampler{Root: "testdata/hwmon"}
	s, _ := sm.Sample(context.Background())
	s, _ = sm.Sample(context.Background())
	core.Put(c.Store, Key, s, nil)
	tile := DashTile(c)
	if tile.Title != "Sensors" {
		t.Fatal(tile.Title)
	}
	for _, w := range []int{20, 30, 60} {
		out := tile.Body(w, 4)
		lines := strings.Split(out, "\n")
		if len(lines) != 4 {
			t.Fatalf("w=%d lines=%d", w, len(lines))
		}
		for _, l := range lines {
			if ansi.StringWidth(l) != w {
				t.Fatalf("w=%d width %d: %q", w, ansi.StringWidth(l), l)
			}
		}
	}
	out := ansi.Strip(tile.Body(40, 4))
	for _, want := range []string{"CPU  62.5°C", "GPU  54.0°C", "NVMe 42.", "fans none"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in\n%s", want, out)
		}
	}
}
