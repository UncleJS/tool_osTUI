// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 UncleJS

package ui

import (
	"strings"

	"github.com/charmbracelet/x/ansi"
)

// Mouse zones: views wrap clickable text with Mark, which inserts invisible
// zero-width markers ("ESC [ n z"). The root model calls ScanZones on the
// final frame to strip them and learn where each zone ended up on screen.
// Markers are valid CSI sequences, so width measuring, truncation and
// ansi.Strip all ignore them.

// RowZone is a clickable table/list row. Cursor is the selected row at render
// time; FocusKey (optional) is the key that focuses this table in its tab.
type RowZone struct {
	Row, Cursor int
	FocusKey    string
}

// TabZone switches to the tab with this title.
type TabZone struct{ Title string }

// KeyZone sends this key (as typed) when clicked.
type KeyZone struct{ Key string }

// Zone is one marked region on screen: line Y, cells [X0, X1).
type Zone struct {
	Target any
	Y      int
	X0, X1 int
}

const zoneEnd = "\x1b[0z"

// maxTargets bounds the registry when views render without a ScanZones
// (tests); real frames reset it every time.
const maxTargets = 1 << 16

var targets []any

// ResetZones starts a new frame.
func ResetZones() { targets = targets[:0] }

// Mark makes every line of s a zone that resolves to target.
func Mark(target any, s string) string {
	if len(targets) >= maxTargets {
		targets = targets[:0]
	}
	targets = append(targets, target)
	start := "\x1b[" + itoa(len(targets)) + "z"
	if !strings.Contains(s, "\n") {
		return start + s + zoneEnd
	}
	lines := strings.Split(s, "\n")
	for i, l := range lines {
		lines[i] = start + l + zoneEnd
	}
	return strings.Join(lines, "\n")
}

// ScanZones strips the markers from a frame and returns it with the zones.
// A zone without an end marker on its line (cut by truncation) ends at the
// end of the line. Zones may nest.
func ScanZones(frame string) (string, []Zone) {
	lines := strings.Split(frame, "\n")
	var zones []Zone
	type open struct {
		id, x int
	}
	for y, line := range lines {
		if !strings.Contains(line, "\x1b[") {
			continue
		}
		var b strings.Builder
		var stack []open
		rest := line
		for {
			i := strings.Index(rest, "\x1b[")
			if i < 0 {
				b.WriteString(rest)
				break
			}
			id, n, ok := parseMarker(rest[i:])
			if !ok {
				b.WriteString(rest[:i+2])
				rest = rest[i+2:]
				continue
			}
			b.WriteString(rest[:i])
			rest = rest[i+n:]
			x := ansi.StringWidth(b.String())
			if id > 0 {
				stack = append(stack, open{id, x})
				continue
			}
			if len(stack) > 0 {
				o := stack[len(stack)-1]
				stack = stack[:len(stack)-1]
				zones = appendZone(zones, o.id, y, o.x, x)
			}
		}
		out := b.String()
		w := ansi.StringWidth(out)
		for j := len(stack) - 1; j >= 0; j-- {
			zones = appendZone(zones, stack[j].id, y, stack[j].x, w)
		}
		lines[y] = out
	}
	return strings.Join(lines, "\n"), zones
}

func appendZone(zs []Zone, id, y, x0, x1 int) []Zone {
	if id < 1 || id > len(targets) || x1 <= x0 {
		return zs
	}
	return append(zs, Zone{Target: targets[id-1], Y: y, X0: x0, X1: x1})
}

// parseMarker reads "ESC [ digits z" at the start of s.
func parseMarker(s string) (id, n int, ok bool) {
	i := 2
	for i < len(s) && s[i] >= '0' && s[i] <= '9' {
		id = id*10 + int(s[i]-'0')
		i++
	}
	if i == 2 || i >= len(s) || s[i] != 'z' {
		return 0, 0, false
	}
	return id, i + 1, true
}

// ZoneAt returns the innermost zone containing cell (x, y).
func ZoneAt(zs []Zone, x, y int) (Zone, bool) {
	var best Zone
	found := false
	for _, z := range zs {
		if z.Y == y && x >= z.X0 && x < z.X1 && (!found || z.X1-z.X0 < best.X1-best.X0) {
			best, found = z, true
		}
	}
	return best, found
}
