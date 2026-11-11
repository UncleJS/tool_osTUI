// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 UncleJS

package ui

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
)

func TestScanZonesPositions(t *testing.T) {
	ResetZones()
	th := Dark()
	line := "ab " + Mark(TabZone{"One"}, th.Bold("héllo")) + " " + Mark(KeyZone{"q"}, "q quit")
	block := Mark(RowZone{Row: 2, Cursor: 0}, "row1\nrow2")
	out, zs := ScanZones(line + "\n" + block)
	if strings.Contains(out, "z") {
		t.Fatalf("markers leaked: %q", out)
	}
	if got := ansi.Strip(out); got != "ab héllo q quit\nrow1\nrow2" {
		t.Fatalf("stripped = %q", got)
	}
	want := []Zone{
		{TabZone{"One"}, 0, 3, 8},
		{KeyZone{"q"}, 0, 9, 15},
		{RowZone{Row: 2}, 1, 0, 4},
		{RowZone{Row: 2}, 2, 0, 4},
	}
	if len(zs) != len(want) {
		t.Fatalf("zones = %+v", zs)
	}
	for i := range want {
		if zs[i] != want[i] {
			t.Errorf("zone %d = %+v, want %+v", i, zs[i], want[i])
		}
	}
	if z, ok := ZoneAt(zs, 4, 0); !ok || z.Target != (TabZone{"One"}) {
		t.Errorf("ZoneAt(4,0) = %+v %v", z, ok)
	}
	if _, ok := ZoneAt(zs, 8, 0); ok {
		t.Error("gap between zones should not hit")
	}
}

func TestScanZonesNestedAndTruncated(t *testing.T) {
	ResetZones()
	inner := Mark(KeyZone{"c"}, "c")
	outer := Mark(TabZone{"Tile"}, "["+inner+"] tile text")
	cut := ansi.Truncate(outer, 6, "") // drops the outer end marker
	out, zs := ScanZones(cut)
	if ansi.Strip(out) != "[c] ti" {
		t.Fatalf("out = %q", ansi.Strip(out))
	}
	z, ok := ZoneAt(zs, 1, 0)
	if !ok || z.Target != (KeyZone{"c"}) {
		t.Errorf("inner zone = %+v %v", z, ok)
	}
	z, ok = ZoneAt(zs, 5, 0)
	if !ok || z.Target != (TabZone{"Tile"}) || z.X1 != 6 {
		t.Errorf("outer zone = %+v %v", z, ok)
	}
}

func TestScanZonesKeepsOtherEscapes(t *testing.T) {
	ResetZones()
	s := "\x1b[1mbold\x1b[0m \x1b[" // a dangling CSI start stays as is
	out, zs := ScanZones(s)
	if out != s || len(zs) != 0 {
		t.Errorf("out = %q zones = %v", out, zs)
	}
}
