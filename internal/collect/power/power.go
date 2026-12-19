// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 UncleJS

// Package power reads batteries and AC adapters from sysfs and the active
// power profile from power-profiles-daemon over D-Bus.
package power

import (
	"context"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/charmbracelet/lipgloss"
	"github.com/godbus/dbus/v5"

	"github.com/UncleJS/tool_osTUI/internal/core"
	"github.com/UncleJS/tool_osTUI/internal/timefmt"
	"github.com/UncleJS/tool_osTUI/internal/ui"
)

// Key is the store key.
const Key = "power"

// DefaultRoot is the sysfs power_supply class directory.
const DefaultRoot = "/sys/class/power_supply"

// Status strings shown when something cannot be read.
const (
	NotAvailable = "not available"
	NeedsPriv    = "n/a (needs privilege)"
)

// Battery is one BAT* power supply.
type Battery struct {
	Name     string
	Status   string  // Charging, Discharging, Full, Not charging, Unknown
	Capacity float64 // percent; -1 unknown
	// Now/Full/Design are in µWh (energy_*) or µAh (charge_*), see Unit.
	Now, Full, Design float64
	Unit              string  // "Wh" or "Ah"
	Health            float64 // full/design percent; -1 unknown
	Watts             float64 // -1 unknown
	Cycles            int     // -1 unknown
	TimeLeft          time.Duration
	TimeLabel         string // "to empty" or "to full" ("" = no estimate)
	Model, Tech       string
}

// Snapshot is the power state.
type Snapshot struct {
	Batteries  []Battery
	HaveAC     bool // a Mains supply exists
	ACOnline   bool
	Profile    string // active power profile, "" if unknown
	ProfileErr string // NotAvailable / NeedsPriv / error text
}

// ReadSupplies scans a power_supply class directory. A missing directory is
// not an error (desktops and containers).
func ReadSupplies(root string) (bats []Battery, haveAC, acOnline bool, err error) {
	ents, err := os.ReadDir(root)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, false, false, nil
		}
		return nil, false, false, err
	}
	names := make([]string, 0, len(ents))
	for _, e := range ents {
		names = append(names, e.Name())
	}
	sort.Strings(names)
	for _, n := range names {
		dir := filepath.Join(root, n)
		switch readStr(filepath.Join(dir, "type")) {
		case "Battery":
			if readStr(filepath.Join(dir, "scope")) == "Device" {
				continue // mice, headsets…
			}
			bats = append(bats, readBattery(dir, n))
		case "Mains":
			haveAC = true
			if v, ok := readNum(filepath.Join(dir, "online")); ok && v == 1 {
				acOnline = true
			}
		}
	}
	return bats, haveAC, acOnline, nil
}

func readBattery(dir, name string) Battery {
	b := Battery{Name: name, Capacity: -1, Health: -1, Watts: -1, Cycles: -1}
	b.Status = readStr(filepath.Join(dir, "status"))
	if b.Status == "" {
		b.Status = "Unknown"
	}
	b.Model = readStr(filepath.Join(dir, "model_name"))
	b.Tech = readStr(filepath.Join(dir, "technology"))
	if v, ok := readNum(filepath.Join(dir, "capacity")); ok {
		b.Capacity = v
	}
	if v, ok := readNum(filepath.Join(dir, "cycle_count")); ok && v > 0 {
		b.Cycles = int(v)
	}
	get := func(f string) float64 {
		v, _ := readNum(filepath.Join(dir, f))
		return v
	}
	voltage := get("voltage_now") // µV
	var rate float64              // per hour, same unit as Now
	if _, ok := readNum(filepath.Join(dir, "energy_now")); ok {
		b.Unit = "Wh"
		b.Now, b.Full, b.Design = get("energy_now"), get("energy_full"), get("energy_full_design")
		if p, ok := readNum(filepath.Join(dir, "power_now")); ok {
			rate = math.Abs(p)
			b.Watts = rate / 1e6
		} else if cur, ok := readNum(filepath.Join(dir, "current_now")); ok && voltage > 0 {
			// No power_now: µA × µV / 1e6 = µW.
			rate = math.Abs(cur) * voltage / 1e6
			b.Watts = rate / 1e6
		}
	} else if _, ok := readNum(filepath.Join(dir, "charge_now")); ok {
		b.Unit = "Ah"
		b.Now, b.Full, b.Design = get("charge_now"), get("charge_full"), get("charge_full_design")
		if cur, ok := readNum(filepath.Join(dir, "current_now")); ok {
			rate = math.Abs(cur)
			if voltage > 0 {
				b.Watts = rate * voltage / 1e12
			}
		}
	}
	if b.Design > 0 && b.Full > 0 {
		b.Health = 100 * b.Full / b.Design
	}
	if b.Capacity < 0 && b.Full > 0 {
		b.Capacity = 100 * b.Now / b.Full
	}
	b.TimeLeft, b.TimeLabel = estimate(b.Status, b.Now, b.Full, rate)
	return b
}

// estimate returns the time to empty (discharging) or full (charging).
func estimate(status string, now, full, rate float64) (time.Duration, string) {
	if rate <= 0 || now <= 0 {
		return 0, ""
	}
	var hours float64
	var label string
	switch status {
	case "Discharging":
		hours, label = now/rate, "to empty"
	case "Charging":
		if full <= now {
			return 0, ""
		}
		hours, label = (full-now)/rate, "to full"
	default:
		return 0, ""
	}
	if hours <= 0 || hours > 100 {
		return 0, ""
	}
	return time.Duration(hours * float64(time.Hour)).Round(time.Minute), label
}

func readStr(p string) string {
	b, err := os.ReadFile(p)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

func readNum(p string) (float64, bool) {
	s := readStr(p)
	if s == "" {
		return 0, false
	}
	v, err := strconv.ParseFloat(s, 64)
	return v, err == nil
}

// ProfileReader returns the active power profile.
type ProfileReader interface {
	ActiveProfile(ctx context.Context) (string, error)
}

// DBusProfiles reads ActiveProfile from power-profiles-daemon on the system
// bus, trying the current and the legacy bus names. Calls never request
// interactive authorization.
type DBusProfiles struct{}

var profileNames = []struct{ dest, path, iface string }{
	{"org.freedesktop.UPower.PowerProfiles", "/org/freedesktop/UPower/PowerProfiles", "org.freedesktop.UPower.PowerProfiles"},
	{"net.hadess.PowerProfiles", "/net/hadess/PowerProfiles", "net.hadess.PowerProfiles"},
}

// ActiveProfile implements ProfileReader.
func (DBusProfiles) ActiveProfile(ctx context.Context) (string, error) {
	conn, err := dbus.SystemBus()
	if err != nil {
		return "", err
	}
	var firstErr error
	for _, n := range profileNames {
		var v dbus.Variant
		err := conn.Object(n.dest, dbus.ObjectPath(n.path)).
			CallWithContext(ctx, "org.freedesktop.DBus.Properties.Get", 0, n.iface, "ActiveProfile").Store(&v)
		if err == nil {
			if s, ok := v.Value().(string); ok {
				return s, nil
			}
			return "", fmt.Errorf("unexpected ActiveProfile type %T", v.Value())
		}
		if firstErr == nil {
			firstErr = err
		}
	}
	return "", firstErr
}

// DBusErrText maps a D-Bus error to NotAvailable / NeedsPriv / its text.
func DBusErrText(err error) string {
	if err == nil {
		return ""
	}
	name := err.Error()
	var de dbus.Error
	var dp *dbus.Error
	if errors.As(err, &de) {
		name = de.Name
	} else if errors.As(err, &dp) && dp != nil {
		name = dp.Name
	}
	switch {
	case strings.Contains(name, "AccessDenied"), strings.Contains(name, "NotAuthorized"),
		strings.Contains(name, "InteractiveAuthorizationRequired"), strings.Contains(name, "AuthFailed"):
		return NeedsPriv
	case strings.Contains(name, "ServiceUnknown"), strings.Contains(name, "NameHasNoOwner"),
		strings.Contains(name, "UnknownObject"), strings.Contains(name, "UnknownMethod"),
		strings.Contains(name, "UnknownInterface"), strings.Contains(name, "UnknownProperty"),
		strings.Contains(name, "no such file"), strings.Contains(name, "connection refused"),
		strings.Contains(name, "DBUS_SYSTEM_BUS_ADDRESS"):
		return NotAvailable
	}
	return err.Error()
}

// Collector gathers the power snapshot.
type Collector struct {
	Root     string
	Profiles ProfileReader
}

// Collect reads supplies and the profile. It never fails as a whole; missing
// pieces are reported inside the snapshot.
func (c *Collector) Collect(ctx context.Context) (Snapshot, error) {
	root := c.Root
	if root == "" {
		root = DefaultRoot
	}
	var s Snapshot
	var err error
	s.Batteries, s.HaveAC, s.ACOnline, err = ReadSupplies(root)
	if c.Profiles == nil {
		s.ProfileErr = NotAvailable
	} else if p, perr := c.Profiles.ActiveProfile(ctx); perr != nil {
		s.ProfileErr = DBusErrText(perr)
	} else {
		s.Profile = p
	}
	return s, err
}

// NewModule polls power on the medium interval.
func NewModule(c *core.Ctx) core.Component {
	col := &Collector{Profiles: DBusProfiles{}}
	return &core.Poller[Snapshot]{Key: Key, Every: core.Seconds(c.Config.Refresh.Medium), Store: c.Store, Fn: col.Collect}
}

// ProfileText renders the profile or why it is unknown.
func ProfileText(s Snapshot) string {
	if s.Profile != "" {
		return s.Profile
	}
	if s.ProfileErr != "" {
		return s.ProfileErr
	}
	return NotAvailable
}

// ACText renders the AC state.
func ACText(s Snapshot) string {
	switch {
	case !s.HaveAC:
		return "not reported"
	case s.ACOnline:
		return "online"
	default:
		return "offline"
	}
}

// DashTile shows battery, charging state, watts, health and the profile.
func DashTile(c *core.Ctx) core.DashTile {
	return core.DashTile{Title: "Power", Body: func(w, h int) string { return TileBody(c, w, h) }}
}

// TileBody renders the dashboard tile body (also used by the storage tab).
func TileBody(c *core.Ctx, w, h int) string {
	th := c.Theme
	it, ok := core.Get[Snapshot](c.Store, Key)
	if !ok {
		return ui.FitBlock(th.Dim("reading…"), w, h)
	}
	s := it.Value
	var lines []string
	if len(s.Batteries) == 0 {
		lines = append(lines,
			th.Dim("AC      ")+th.S().Render(ACText(s)),
			th.Dim("battery ")+th.S().Render("none"),
		)
	} else {
		b := s.Batteries[0]
		pct := math.Max(0, b.Capacity)
		col := th.Ok
		switch {
		case pct <= 10:
			col = th.Crit
		case pct <= 25:
			col = th.Warn
		}
		label := fmt.Sprintf("%3.0f%%", pct)
		var bar string
		barW := max(1, w-len(label)-1)
		if b.Capacity < 0 { // level unknown: neutral bar, not a red 0%
			label = "  ?"
			barW = max(1, w-len(label)-1)
			bar = th.C(th.Border).Render(strings.Repeat("░", barW))
			col = th.Border
		} else {
			bar = BatteryBar(th, pct, barW)
		}
		lines = append(lines, bar+" "+th.C(col).Render(label))
		state := b.Status
		if b.Watts >= 0 {
			state += fmt.Sprintf(" · %.1f W", b.Watts)
		}
		if b.TimeLabel != "" {
			state += " · " + timefmt.Duration(b.TimeLeft) + " " + b.TimeLabel
		}
		lines = append(lines, th.S().Render(state))
		var hl []string
		if b.Health >= 0 {
			hl = append(hl, th.Dim("health ")+th.C(HealthColor(th, b.Health)).Render(fmt.Sprintf("%.0f%%", b.Health)))
		}
		if b.Cycles >= 0 {
			hl = append(hl, th.Dim(fmt.Sprintf("%d cycles", b.Cycles)))
		}
		hl = append(hl, th.Dim("AC ")+th.S().Render(ACText(s)))
		lines = append(lines, strings.Join(hl, th.Dim(" · ")))
	}
	pcol := th.S()
	if s.Profile == "" {
		pcol = th.C(th.Muted)
	} else if s.Profile == "power-saver" {
		pcol = th.C(th.Info)
	}
	lines = append(lines, th.Dim("profile ")+pcol.Render(ProfileText(s)))
	if it.Err != nil {
		lines = append(lines, th.C(th.Crit).Render(it.Err.Error()))
	}
	return ui.FitBlock(strings.Join(lines, "\n"), w, h)
}

// BatteryBar is a bar coloured by charge (low = bad), unlike ui.Bar.
func BatteryBar(th *ui.Theme, pct float64, width int) string {
	// ui.Bar colours by utilisation (high = bad), so invert the level.
	inv := 100 - pct
	lvl := 0.0
	switch {
	case inv >= 90:
		lvl = 95
	case inv >= 75:
		lvl = 75
	}
	filled := int(math.Round(math.Max(0, math.Min(100, pct)) / 100 * float64(width)))
	return th.C(th.Level(lvl)).Render(strings.Repeat("█", filled)) + th.C(th.Border).Render(strings.Repeat("░", width-filled))
}

// HealthColor colours a battery health percentage (100 = new).
func HealthColor(th *ui.Theme, h float64) lipgloss.Color {
	switch {
	case h < 50:
		return th.Crit
	case h < 80:
		return th.Warn
	}
	return th.Ok
}
