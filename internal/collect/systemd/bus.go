// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 UncleJS

package systemd

import (
	"context"
	"fmt"
	"math"
	"regexp"
	"sort"
	"time"

	sd "github.com/coreos/go-systemd/v22/dbus"
)

// Scope is the systemd manager a unit belongs to.
type Scope string

// The two managers.
const (
	System Scope = "system"
	User   Scope = "user"
)

// Conn is the subset of go-systemd's *dbus.Conn used here, so tests can
// fake the bus. Every call is a read; none asks polkit for interactive auth.
type Conn interface {
	ListUnitsFilteredContext(ctx context.Context, states []string) ([]sd.UnitStatus, error)
	ListUnitsByPatternsContext(ctx context.Context, states []string, patterns []string) ([]sd.UnitStatus, error)
	GetUnitTypePropertiesContext(ctx context.Context, unit string, unitType string) (map[string]interface{}, error)
	GetUnitPropertyContext(ctx context.Context, unit string, propertyName string) (*sd.Property, error)
	Close()
}

// Dialer connects to the manager of one scope. The context it is given
// becomes the connection's lifetime (godbus closes the connection when it is
// done), so the Collector passes one that lasts as long as the Collector and
// bounds the dial itself.
type Dialer func(ctx context.Context, s Scope) (Conn, error)

// DialDBus connects with go-systemd: the system bus for System, the user's
// session bus for User. ctx must outlive the connection: go-systemd hands it
// to godbus, which closes the connection once ctx is done.
func DialDBus(ctx context.Context, s Scope) (Conn, error) {
	var c *sd.Conn
	var err error
	if s == User {
		c, err = sd.NewUserConnectionContext(ctx)
	} else {
		c, err = sd.NewSystemConnectionContext(ctx)
	}
	if err != nil {
		return nil, fmt.Errorf("%s bus: %w", s, err)
	}
	return c, nil
}

// Unit is one failed unit.
type Unit struct {
	Scope       Scope
	Name        string
	Description string
	Load        string
	Active      string
	Sub         string
	Since       time.Time // StateChangeTimestamp
}

// Timer is one timer unit.
type Timer struct {
	Scope     Scope
	Unit      string
	Activates string
	Next      time.Time // zero: not scheduled
	Last      time.Time // zero: never triggered
	Active    string
	// Healthcheck marks podman's transient healthcheck timers
	// (<64-hex container id>-<hex>.timer).
	Healthcheck bool
}

var healthcheckRE = regexp.MustCompile(`^[0-9a-f]{64}-[0-9a-f]+\.timer$`)

// IsHealthcheckTimer reports a podman healthcheck timer name.
func IsHealthcheckTimer(name string) bool { return healthcheckRE.MatchString(name) }

func usecTime(v uint64) time.Time {
	if v == 0 || v == math.MaxUint64 {
		return time.Time{}
	}
	return time.UnixMicro(int64(v))
}

func propUint(m map[string]interface{}, k string) uint64 {
	switch v := m[k].(type) {
	case uint64:
		return v
	case int64:
		if v > 0 {
			return uint64(v)
		}
	case uint32:
		return uint64(v)
	}
	return 0
}

// nextElapse mirrors systemctl list-timers: monotonic deadlines are
// converted to wall-clock time with the current clocks and the earlier of
// the two deadlines wins.
func nextElapse(realUsec, monoUsec uint64, nowReal time.Time, nowMono time.Duration) time.Time {
	next := usecTime(realUsec)
	if monoUsec != 0 && monoUsec != math.MaxUint64 && nowMono > 0 {
		conv := nowReal.Add(time.Duration(monoUsec)*time.Microsecond - nowMono)
		if next.IsZero() || conv.Before(next) {
			next = conv
		}
	}
	return next
}

// failedUnits lists failed units of one manager.
func failedUnits(ctx context.Context, c Conn, s Scope) ([]Unit, error) {
	st, err := c.ListUnitsFilteredContext(ctx, []string{"failed"})
	if err != nil {
		return nil, err
	}
	out := make([]Unit, 0, len(st))
	for _, u := range st {
		x := Unit{Scope: s, Name: u.Name, Description: u.Description, Load: u.LoadState, Active: u.ActiveState, Sub: u.SubState}
		if p, err := c.GetUnitPropertyContext(ctx, u.Name, "StateChangeTimestamp"); err == nil && p != nil {
			if v, ok := p.Value.Value().(uint64); ok {
				x.Since = usecTime(v)
			}
		}
		out = append(out, x)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

// timers lists every loaded timer of one manager with its schedule.
func timers(ctx context.Context, c Conn, s Scope, nowReal time.Time, nowMono time.Duration) ([]Timer, error) {
	st, err := c.ListUnitsByPatternsContext(ctx, nil, []string{"*.timer"})
	if err != nil {
		return nil, err
	}
	out := make([]Timer, 0, len(st))
	for _, u := range st {
		if u.LoadState != "" && u.LoadState != "loaded" {
			continue
		}
		t := Timer{Scope: s, Unit: u.Name, Active: u.ActiveState, Healthcheck: IsHealthcheckTimer(u.Name)}
		props, err := c.GetUnitTypePropertiesContext(ctx, u.Name, "Timer")
		if err == nil {
			t.Next = nextElapse(propUint(props, "NextElapseUSecRealtime"), propUint(props, "NextElapseUSecMonotonic"), nowReal, nowMono)
			t.Last = usecTime(propUint(props, "LastTriggerUSec"))
			if a, ok := props["Unit"].(string); ok {
				t.Activates = a
			}
		}
		out = append(out, t)
	}
	return out, nil
}

// SortTimers orders timers by next elapse; unscheduled timers go last.
func SortTimers(ts []Timer) {
	sort.SliceStable(ts, func(i, j int) bool {
		a, b := ts[i], ts[j]
		if a.Next.IsZero() != b.Next.IsZero() {
			return !a.Next.IsZero()
		}
		if !a.Next.Equal(b.Next) {
			return a.Next.Before(b.Next)
		}
		return a.Unit < b.Unit
	})
}
