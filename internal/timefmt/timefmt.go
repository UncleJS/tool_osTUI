// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 UncleJS

// Package timefmt holds the project-wide date/time formats.
//
// The UI always shows local time as "yyyy-MM-dd HH:mm:ss"; log output uses
// the same layout in UTC; persisted and machine-readable values are UTC
// ISO 8601 with a trailing Z.
package timefmt

import (
	"fmt"
	"time"
)

const (
	// Display is the human-facing layout (24-hour, ISO-like).
	Display = "2006-01-02 15:04:05"
	// DateOnly is the human-facing date layout.
	DateOnly = "2006-01-02"
	// Machine is the persisted/API layout (always UTC).
	Machine = "2006-01-02T15:04:05Z"
)

// Local formats t in the viewer's local zone for display. Zero time is "never".
func Local(t time.Time) string {
	if t.IsZero() {
		return "never"
	}
	return t.Local().Format(Display)
}

// Log formats t for log and backend output: UTC in the Display layout.
func Log(t time.Time) string {
	return t.UTC().Format(Display)
}

// UTC formats t as machine-readable UTC ISO 8601.
func UTC(t time.Time) string {
	return t.UTC().Format(Machine)
}

// ParseUTC parses a Machine-formatted (or RFC 3339) timestamp.
func ParseUTC(s string) (time.Time, error) {
	if t, err := time.Parse(Machine, s); err == nil {
		return t.UTC(), nil
	}
	t, err := time.Parse(time.RFC3339Nano, s)
	if err != nil {
		return time.Time{}, err
	}
	return t.UTC(), nil
}

// Ago renders a compact relative duration such as "5m ago" or "3h 12m ago".
func Ago(now, t time.Time) string {
	if t.IsZero() {
		return "never"
	}
	d := now.Sub(t)
	if d < 0 {
		d = 0
	}
	return Duration(d) + " ago"
}

// Duration renders d compactly: "42s", "5m", "3h 12m", "4d 2h".
func Duration(d time.Duration) string {
	switch {
	case d < time.Minute:
		return fmt.Sprintf("%ds", int(d.Seconds()))
	case d < time.Hour:
		return fmt.Sprintf("%dm", int(d.Minutes()))
	case d < 24*time.Hour:
		h := int(d.Hours())
		return fmt.Sprintf("%dh %dm", h, int(d.Minutes())-h*60)
	default:
		days := int(d.Hours()) / 24
		return fmt.Sprintf("%dd %dh", days, int(d.Hours())-days*24)
	}
}
