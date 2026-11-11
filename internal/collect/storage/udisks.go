// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 UncleJS

package storage

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/godbus/dbus/v5"
)

// D-Bus names used for drive health.
const (
	udisksDest    = "org.freedesktop.UDisks2"
	udisksRoot    = "/org/freedesktop/UDisks2"
	ifaceDrive    = "org.freedesktop.UDisks2.Drive"
	ifaceAta      = "org.freedesktop.UDisks2.Drive.Ata"
	ifaceNVMe     = "org.freedesktop.UDisks2.NVMe.Controller"
	ifaceBlock    = "org.freedesktop.UDisks2.Block"
	ifacePart     = "org.freedesktop.UDisks2.Partition"
	NotAvailable  = "not available"
	NeedsPriv     = "n/a (needs privilege)"
	HealthOK      = "OK"
	HealthWarn    = "WARNING"
	HealthFailing = "FAILING"
	HealthUnknown = "unknown"
)

// Objects is the GetManagedObjects reply.
type Objects = map[dbus.ObjectPath]map[string]map[string]dbus.Variant

// UDisks is the subset of UDisks2 used here, so tests can fake it.
type UDisks interface {
	ManagedObjects(ctx context.Context) (Objects, error)
	NVMeAttributes(ctx context.Context, drive dbus.ObjectPath) (map[string]dbus.Variant, error)
}

// DBusUDisks talks to udisksd on the system bus. It never sets the
// allow-interactive-authorization flag, so nothing can prompt.
type DBusUDisks struct{}

// ManagedObjects implements UDisks.
func (DBusUDisks) ManagedObjects(ctx context.Context) (Objects, error) {
	conn, err := dbus.SystemBus()
	if err != nil {
		return nil, err
	}
	var objs Objects
	err = conn.Object(udisksDest, udisksRoot).
		CallWithContext(ctx, "org.freedesktop.DBus.ObjectManager.GetManagedObjects", 0).Store(&objs)
	return objs, err
}

// NVMeAttributes implements UDisks (SmartGetAttributes).
func (DBusUDisks) NVMeAttributes(ctx context.Context, drive dbus.ObjectPath) (map[string]dbus.Variant, error) {
	conn, err := dbus.SystemBus()
	if err != nil {
		return nil, err
	}
	var attrs map[string]dbus.Variant
	err = conn.Object(udisksDest, drive).
		CallWithContext(ctx, ifaceNVMe+".SmartGetAttributes", 0, map[string]dbus.Variant{}).Store(&attrs)
	return attrs, err
}

// Drive is one physical drive with its SMART summary.
type Drive struct {
	Path      string
	Kind      string // NVMe, ATA or ""
	Model     string
	Serial    string // masked except the last 4 characters
	Revision  string
	Device    string // /dev/nvme0n1
	Size      uint64
	Removable bool

	Health   string   // OK, WARNING, FAILING, unknown
	Warnings []string // human-readable reasons

	TempC        float64 // 0 = unknown
	PowerOnHours uint64
	HavePOH      bool
	SmartUpdated time.Time

	// NVMe SmartGetAttributes; -1 = unknown.
	PercentUsed     int
	AvailSpare      int
	SpareThresh     int
	MediaErrors     int64
	UnsafeShutdowns int64
	PowerCycles     int64
	DataRead        uint64 // bytes
	DataWritten     uint64
	AttrErr         string // why attributes are missing (NeedsPriv…)
}

// Health is the drive health snapshot.
type Health struct {
	Drives []Drive
	Err    string // NotAvailable / NeedsPriv / error text
	At     time.Time
}

// MaskSerial keeps only the last 4 characters.
func MaskSerial(s string) string {
	r := []rune(s)
	if len(r) <= 4 {
		return s
	}
	return strings.Repeat("*", len(r)-4) + string(r[len(r)-4:])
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
		name = de.Name + " " + name
	} else if errors.As(err, &dp) && dp != nil {
		name = dp.Name + " " + name
	}
	switch {
	case strings.Contains(name, "AccessDenied"), strings.Contains(name, "NotAuthorized"),
		strings.Contains(name, "InteractiveAuthorizationRequired"), strings.Contains(name, "AuthFailed"):
		return NeedsPriv
	case strings.Contains(name, "ServiceUnknown"), strings.Contains(name, "NameHasNoOwner"),
		strings.Contains(name, "UnknownObject"), strings.Contains(name, "UnknownMethod"),
		strings.Contains(name, "UnknownInterface"), strings.Contains(name, "no such file"),
		strings.Contains(name, "connection refused"), strings.Contains(name, "DBUS_SYSTEM_BUS_ADDRESS"):
		return NotAvailable
	}
	return err.Error()
}

// ReadHealth lists drives and their SMART data. SmartGetAttributes is tried
// per NVMe drive; a refusal is recorded on the drive, not fatal.
func ReadHealth(ctx context.Context, u UDisks) Health {
	h := Health{At: time.Now()}
	objs, err := u.ManagedObjects(ctx)
	if err != nil {
		h.Err = DBusErrText(err)
		return h
	}
	attrs := map[dbus.ObjectPath]map[string]dbus.Variant{}
	attrErr := map[dbus.ObjectPath]error{}
	for p, ifs := range objs {
		if _, ok := ifs[ifaceNVMe]; ok {
			a, err := u.NVMeAttributes(ctx, p)
			if err != nil {
				attrErr[p] = err
			} else {
				attrs[p] = a
			}
		}
	}
	h.Drives = ParseDrives(objs, attrs, attrErr)
	return h
}

// ParseDrives builds Drive values from UDisks objects and NVMe attributes.
func ParseDrives(objs Objects, attrs map[dbus.ObjectPath]map[string]dbus.Variant, attrErr map[dbus.ObjectPath]error) []Drive {
	type blk struct {
		dev  string
		size uint64
	}
	blocks := map[dbus.ObjectPath]blk{}
	for _, ifs := range objs {
		b, ok := ifs[ifaceBlock]
		if !ok {
			continue
		}
		if _, isPart := ifs[ifacePart]; isPart {
			continue
		}
		drive, _ := b["Drive"].Value().(dbus.ObjectPath)
		if drive == "" || drive == "/" {
			continue
		}
		dev := vBytes(b["PreferredDevice"])
		if dev == "" {
			dev = vBytes(b["Device"])
		}
		blocks[drive] = blk{dev: dev, size: vU64(b["Size"])}
	}

	var out []Drive
	sortKey := map[string]string{}
	for p, ifs := range objs {
		dp, ok := ifs[ifaceDrive]
		if !ok {
			continue
		}
		d := Drive{
			Path: string(p), Model: strings.TrimSpace(vStr(dp["Vendor"]) + " " + vStr(dp["Model"])),
			Serial: MaskSerial(vStr(dp["Serial"])), Revision: vStr(dp["Revision"]),
			Size: vU64(dp["Size"]), Removable: vBool(dp["Removable"]),
			Health: HealthUnknown, PercentUsed: -1, AvailSpare: -1, SpareThresh: -1,
			MediaErrors: -1, UnsafeShutdowns: -1, PowerCycles: -1,
		}
		if b, ok := blocks[p]; ok {
			d.Device = b.dev
			if d.Size == 0 {
				d.Size = b.size
			}
		}
		if nv, ok := ifs[ifaceNVMe]; ok {
			parseNVMe(&d, nv, attrs[p], attrErr[p])
		} else if ata, ok := ifs[ifaceAta]; ok {
			parseAta(&d, ata)
		}
		sortKey[d.Path] = vStr(dp["SortKey"])
		out = append(out, d)
	}
	sort.Slice(out, func(i, j int) bool {
		a, b := sortKey[out[i].Path], sortKey[out[j].Path]
		if a != b {
			return a < b
		}
		return out[i].Path < out[j].Path
	})
	return out
}

func parseNVMe(d *Drive, nv, attrs map[string]dbus.Variant, attrErr error) {
	d.Kind = "NVMe"
	if k := vU64(nv["SmartTemperature"]); k > 0 {
		d.TempC = float64(k) - 273.15
	}
	if _, ok := nv["SmartPowerOnHours"]; ok {
		d.PowerOnHours, d.HavePOH = vU64(nv["SmartPowerOnHours"]), true
	}
	if t := vU64(nv["SmartUpdated"]); t > 0 {
		d.SmartUpdated = time.Unix(int64(t), 0)
	}
	failing := false
	for _, w := range vStrs(nv["SmartCriticalWarning"]) {
		d.Warnings = append(d.Warnings, "critical warning: "+w)
		if w == "degraded" || w == "readonly" || w == "pmr_readonly" {
			failing = true
		}
	}
	if attrErr != nil {
		d.AttrErr = DBusErrText(attrErr)
	}
	if attrs != nil {
		if v, ok := attrs["percent_used"]; ok {
			d.PercentUsed = int(vU64(v))
		}
		if v, ok := attrs["avail_spare"]; ok {
			d.AvailSpare = int(vU64(v))
		}
		if v, ok := attrs["spare_thresh"]; ok {
			d.SpareThresh = int(vU64(v))
		}
		if v, ok := attrs["media_errors"]; ok {
			d.MediaErrors = int64(vU64(v))
		}
		if v, ok := attrs["unsafe_shutdowns"]; ok {
			d.UnsafeShutdowns = int64(vU64(v))
		}
		if v, ok := attrs["power_cycles"]; ok {
			d.PowerCycles = int64(vU64(v))
		}
		d.DataRead = vU64(attrs["total_data_read"])
		d.DataWritten = vU64(attrs["total_data_written"])
		if d.AvailSpare >= 0 && d.SpareThresh > 0 && d.AvailSpare < d.SpareThresh {
			d.Warnings = append(d.Warnings, fmt.Sprintf("spare %d%% below threshold %d%%", d.AvailSpare, d.SpareThresh))
		}
		if d.PercentUsed >= 100 {
			d.Warnings = append(d.Warnings, fmt.Sprintf("endurance used %d%%", d.PercentUsed))
		}
		if d.MediaErrors > 0 {
			d.Warnings = append(d.Warnings, fmt.Sprintf("%d media errors", d.MediaErrors))
		}
	}
	d.Health = classify(failing, d.Warnings)
}

func parseAta(d *Drive, ata map[string]dbus.Variant) {
	d.Kind = "ATA"
	if !vBool(ata["SmartSupported"]) {
		d.Warnings = append(d.Warnings, "SMART not supported")
		return
	}
	if !vBool(ata["SmartEnabled"]) {
		d.Warnings = append(d.Warnings, "SMART disabled")
		return
	}
	if k := vF64(ata["SmartTemperature"]); k > 0 {
		d.TempC = k - 273.15
	}
	if s, ok := ata["SmartPowerOnSeconds"]; ok {
		d.PowerOnHours, d.HavePOH = vU64(s)/3600, true
	}
	if t := vU64(ata["SmartUpdated"]); t > 0 {
		d.SmartUpdated = time.Unix(int64(t), 0)
	}
	failing := vBool(ata["SmartFailing"])
	if failing {
		d.Warnings = append(d.Warnings, "SMART reports failing")
	}
	if n := vI64(ata["SmartNumAttributesFailing"]); n > 0 {
		d.Warnings = append(d.Warnings, fmt.Sprintf("%d attributes failing", n))
	}
	if n := vI64(ata["SmartNumBadSectors"]); n > 0 {
		d.Warnings = append(d.Warnings, fmt.Sprintf("%d bad sectors", n))
	}
	d.Health = classify(failing, d.Warnings)
}

func classify(failing bool, warnings []string) string {
	switch {
	case failing:
		return HealthFailing
	case len(warnings) > 0:
		return HealthWarn
	}
	return HealthOK
}

func vStr(v dbus.Variant) string {
	s, _ := v.Value().(string)
	return s
}

func vBool(v dbus.Variant) bool {
	b, _ := v.Value().(bool)
	return b
}

func vStrs(v dbus.Variant) []string {
	s, _ := v.Value().([]string)
	return s
}

func vBytes(v dbus.Variant) string {
	b, _ := v.Value().([]byte)
	return strings.TrimRight(string(b), "\x00")
}

func vU64(v dbus.Variant) uint64 {
	switch n := v.Value().(type) {
	case byte:
		return uint64(n)
	case uint16:
		return uint64(n)
	case uint32:
		return uint64(n)
	case uint64:
		return n
	case int16:
		return uint64(max(0, n))
	case int32:
		return uint64(max(0, n))
	case int64:
		return uint64(max(0, n))
	case float64:
		return uint64(max(0, n))
	}
	return 0
}

func vI64(v dbus.Variant) int64 {
	switch n := v.Value().(type) {
	case int16:
		return int64(n)
	case int32:
		return int64(n)
	case int64:
		return n
	}
	return int64(vU64(v))
}

func vF64(v dbus.Variant) float64 {
	if f, ok := v.Value().(float64); ok {
		return f
	}
	return float64(vU64(v))
}
