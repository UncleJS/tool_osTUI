// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 UncleJS

package power

import (
	"context"
	"errors"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"
	"github.com/godbus/dbus/v5"

	"github.com/UncleJS/tool_osTUI/internal/core"
	"github.com/UncleJS/tool_osTUI/internal/state"
	"github.com/UncleJS/tool_osTUI/internal/ui"
)

type fakeProfiles struct {
	p   string
	err error
}

func (f fakeProfiles) ActiveProfile(context.Context) (string, error) { return f.p, f.err }

func TestEnergyBattery(t *testing.T) {
	col := &Collector{Root: "testdata/laptop", Profiles: fakeProfiles{p: "balanced"}}
	s, err := col.Collect(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(s.Batteries) != 1 || !s.HaveAC || s.ACOnline || s.Profile != "balanced" {
		t.Fatalf("snapshot = %+v", s)
	}
	b := s.Batteries[0]
	if b.Capacity != 82 || b.Status != "Discharging" || b.Cycles != 312 || b.Unit != "Wh" {
		t.Fatalf("battery = %+v", b)
	}
	if int(b.Health+0.5) != 92 { // 55/60
		t.Fatalf("health = %v", b.Health)
	}
	if b.Watts != 11 {
		t.Fatalf("watts = %v", b.Watts)
	}
	if b.TimeLabel != "to empty" || b.TimeLeft != 4*time.Hour+6*time.Minute { // 45.1/11 h
		t.Fatalf("estimate = %v %s", b.TimeLeft, b.TimeLabel)
	}
}

func TestChargeBattery(t *testing.T) {
	col := &Collector{Root: "testdata/charge", Profiles: fakeProfiles{err: dbus.Error{Name: "org.freedesktop.DBus.Error.ServiceUnknown"}}}
	s, _ := col.Collect(context.Background())
	if !s.ACOnline || s.ProfileErr != NotAvailable {
		t.Fatalf("snapshot = %+v", s)
	}
	b := s.Batteries[0]
	if b.Unit != "Ah" || b.Health != 80 || b.Watts != 12 || b.Cycles != -1 {
		t.Fatalf("battery = %+v", b)
	}
	if b.TimeLabel != "to full" || b.TimeLeft != 2*time.Hour {
		t.Fatalf("estimate = %v %s", b.TimeLeft, b.TimeLabel)
	}
}

func TestNoSupplies(t *testing.T) {
	col := &Collector{Root: t.TempDir(), Profiles: fakeProfiles{p: "performance"}}
	s, err := col.Collect(context.Background())
	if err != nil || len(s.Batteries) != 0 || s.HaveAC {
		t.Fatalf("s=%+v err=%v", s, err)
	}
	col.Root = "testdata/missing"
	if _, err := col.Collect(context.Background()); err != nil {
		t.Fatal(err)
	}
}

func TestDBusErrText(t *testing.T) {
	cases := map[string]error{
		NeedsPriv:    dbus.Error{Name: "org.freedesktop.DBus.Error.AccessDenied"},
		NotAvailable: &dbus.Error{Name: "org.freedesktop.DBus.Error.NameHasNoOwner"},
		"boom":       errors.New("boom"),
	}
	for want, err := range cases {
		if got := DBusErrText(err); got != want {
			t.Errorf("%v: got %q want %q", err, got, want)
		}
	}
}

func TestTileBody(t *testing.T) {
	th := ui.Dark()
	cfg := state.Defaults()
	c := &core.Ctx{Store: core.NewStore(), Theme: &th, Config: &cfg}
	tile := DashTile(c)
	if tile.Title != "Power" {
		t.Fatal(tile.Title)
	}
	check := func(want ...string) {
		t.Helper()
		for _, w := range []int{18, 30, 60} {
			lines := strings.Split(tile.Body(w, 4), "\n")
			if len(lines) != 4 {
				t.Fatalf("w=%d lines=%d", w, len(lines))
			}
			for _, l := range lines {
				if ansi.StringWidth(l) != w {
					t.Fatalf("w=%d: width %d %q", w, ansi.StringWidth(l), l)
				}
			}
		}
		out := ansi.Strip(tile.Body(50, 4))
		for _, s := range want {
			if !strings.Contains(out, s) {
				t.Errorf("missing %q in\n%s", s, out)
			}
		}
	}
	check("reading")

	col := &Collector{Root: "testdata/laptop", Profiles: fakeProfiles{p: "balanced"}}
	s, _ := col.Collect(context.Background())
	core.Put(c.Store, Key, s, nil)
	check("82%", "Discharging · 11.0 W · 4h 6m to empty", "health 92%", "312 cycles", "profile balanced")

	// Unknown level: "?" and a neutral bar, never a 0% bar.
	core.Put(c.Store, Key, Snapshot{Batteries: []Battery{{Name: "BAT0", Status: "Unknown", Capacity: -1, Health: -1, Watts: -1, Cycles: -1}}}, nil)
	check("?")
	if out := ansi.Strip(tile.Body(50, 4)); strings.Contains(out, "0%") {
		t.Errorf("unknown level shown as 0%%:\n%s", out)
	}

	core.Put(c.Store, Key, Snapshot{Profile: "balanced"}, nil)
	check("AC      not reported", "battery none", "profile balanced")
}

func TestEnergyFallsBackToCurrentTimesVoltage(t *testing.T) {
	root := t.TempDir()
	bat := filepath.Join(root, "BAT0")
	if err := os.MkdirAll(bat, 0o755); err != nil {
		t.Fatal(err)
	}
	for f, v := range map[string]string{
		"type": "Battery", "status": "Discharging", "capacity": "50",
		"energy_now": "30000000", "energy_full": "60000000", "energy_full_design": "60000000",
		"current_now": "1000000", "voltage_now": "12000000", // 1 A × 12 V
	} {
		if err := os.WriteFile(filepath.Join(bat, f), []byte(v+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	bats, _, _, err := ReadSupplies(root)
	if err != nil || len(bats) != 1 {
		t.Fatalf("%v %v", bats, err)
	}
	if b := bats[0]; b.Unit != "Wh" || math.Abs(b.Watts-12) > 1e-9 {
		t.Fatalf("battery = %+v", b)
	}
}
