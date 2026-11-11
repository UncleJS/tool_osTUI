// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 UncleJS

package security

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"

	"github.com/godbus/dbus/v5"
)

// Degraded states.
const (
	NotAvailable = "not available"
	NeedsPriv    = "n/a (needs privilege)"
)

// Zone is one active firewalld zone.
type Zone struct {
	Name        string
	Default     bool
	Target      string
	Description string
	Interfaces  []string
	Sources     []string
	Services    []string
	Ports       []string // "8080/tcp"
	Masquerade  bool
}

// Firewall is the firewalld state.
type Firewall struct {
	State       string // RUNNING, …
	Version     string
	DefaultZone string
	Panic       bool
	Zones       []Zone // active zones, default first
	Err         string // NotAvailable / NeedsPriv / text
}

// FirewallReader reads firewalld state.
type FirewallReader interface {
	ReadFirewall(ctx context.Context) (Firewall, error)
}

// DBusFirewall reads firewalld over the system bus with read-only calls
// (no interactive authorization).
type DBusFirewall struct{}

const (
	fwDest  = "org.fedoraproject.FirewallD1"
	fwPath  = "/org/fedoraproject/FirewallD1"
	fwIface = "org.fedoraproject.FirewallD1"
)

// ReadFirewall implements FirewallReader.
func (DBusFirewall) ReadFirewall(ctx context.Context) (Firewall, error) {
	var fw Firewall
	conn, err := dbus.SystemBus()
	if err != nil {
		return fw, err
	}
	obj := conn.Object(fwDest, dbus.ObjectPath(fwPath))
	var v dbus.Variant
	if err := obj.CallWithContext(ctx, "org.freedesktop.DBus.Properties.Get", 0, fwIface, "state").Store(&v); err != nil {
		return fw, err
	}
	fw.State, _ = v.Value().(string)
	if obj.CallWithContext(ctx, "org.freedesktop.DBus.Properties.Get", 0, fwIface, "version").Store(&v) == nil {
		fw.Version, _ = v.Value().(string)
	}
	if err := obj.CallWithContext(ctx, fwIface+".getDefaultZone", 0).Store(&fw.DefaultZone); err != nil {
		return fw, err
	}
	_ = obj.CallWithContext(ctx, fwIface+".queryPanicMode", 0).Store(&fw.Panic)
	var active map[string]map[string][]string
	if err := obj.CallWithContext(ctx, fwIface+".zone.getActiveZones", 0).Store(&active); err != nil {
		return fw, err
	}
	names := make([]string, 0, len(active)+1)
	for n := range active {
		names = append(names, n)
	}
	if _, ok := active[fw.DefaultZone]; !ok && fw.DefaultZone != "" {
		names = append(names, fw.DefaultZone) // default zone even without bindings
	}
	for _, n := range names {
		var settings map[string]dbus.Variant
		z := Zone{Name: n}
		if err := obj.CallWithContext(ctx, fwIface+".zone.getZoneSettings2", 0, n).Store(&settings); err == nil {
			z = ParseZoneSettings(n, settings)
		} else if a, ok := active[n]; ok {
			z.Interfaces, z.Sources = a["interfaces"], a["sources"]
		}
		fw.Zones = append(fw.Zones, z)
	}
	SortZones(fw.Zones, fw.DefaultZone)
	return fw, nil
}

// SortZones puts the default zone first, then sorts by name, and marks it.
func SortZones(zs []Zone, def string) {
	for i := range zs {
		zs[i].Default = zs[i].Name == def
	}
	sort.SliceStable(zs, func(i, j int) bool {
		if zs[i].Default != zs[j].Default {
			return zs[i].Default
		}
		return zs[i].Name < zs[j].Name
	})
}

// ParseZoneSettings converts a getZoneSettings2 a{sv} reply.
func ParseZoneSettings(name string, m map[string]dbus.Variant) Zone {
	z := Zone{Name: name}
	str := func(k string) string {
		if v, ok := m[k]; ok {
			s, _ := v.Value().(string)
			return s
		}
		return ""
	}
	strs := func(k string) []string {
		if v, ok := m[k]; ok {
			if ss, ok := v.Value().([]string); ok {
				return append([]string(nil), ss...)
			}
		}
		return nil
	}
	z.Target = str("target")
	z.Description = str("description")
	z.Interfaces = strs("interfaces")
	z.Sources = strs("sources")
	z.Services = strs("services")
	if v, ok := m["masquerade"]; ok {
		z.Masquerade, _ = v.Value().(bool)
	}
	if v, ok := m["ports"]; ok {
		z.Ports = portList(v.Value())
	}
	sort.Strings(z.Services)
	return z
}

// portList accepts a(ss) as [][]any, [][]string or []struct-like values.
func portList(v any) []string {
	var out []string
	switch ps := v.(type) {
	case [][]any:
		for _, p := range ps {
			if len(p) == 2 {
				out = append(out, fmt.Sprintf("%v/%v", p[0], p[1]))
			}
		}
	case [][]string:
		for _, p := range ps {
			if len(p) == 2 {
				out = append(out, p[0]+"/"+p[1])
			}
		}
	case []any:
		for _, p := range ps {
			if q, ok := p.([]any); ok && len(q) == 2 {
				out = append(out, fmt.Sprintf("%v/%v", q[0], q[1]))
			}
		}
	}
	return out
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
