// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 UncleJS

package journal

import (
	"bytes"
	"context"
	"fmt"
	"strconv"
	"strings"

	"github.com/UncleJS/tool_osTUI/internal/execx"
)

// DefaultLimit is the number of entries fetched when Query.Limit is 0.
const DefaultLimit = 2000

// Scope selects the system journal or the caller's user journal.
type Scope int

const (
	// System reads the system journal (plus user journals if permitted).
	System Scope = iota
	// User reads only the caller's user journal (--user).
	User
)

func (s Scope) String() string {
	if s == User {
		return "user"
	}
	return "system"
}

// Range is the time window of a query.
type Range int

const (
	Last15m Range = iota
	Last1h
	Last24h
	ThisBoot
	AllTime
	rangeCount
)

func (r Range) String() string {
	switch r {
	case Last15m:
		return "15m"
	case Last1h:
		return "1h"
	case Last24h:
		return "24h"
	case ThisBoot:
		return "this boot"
	default:
		return "all"
	}
}

// Next cycles 15m → 1h → 24h → this boot → all → 15m.
func (r Range) Next() Range { return (r + 1) % rangeCount }

func (r Range) args() []string {
	switch r {
	case Last15m:
		return []string{"--since=-15m"}
	case Last1h:
		return []string{"--since=-1h"}
	case Last24h:
		return []string{"--since=-24h"}
	case ThisBoot:
		return []string{"-b"}
	}
	return nil
}

// Levels is a set of priorities: bit p set means priority p is selected.
// The zero value means "all levels".
type Levels uint8

// AllLevels selects every priority.
const AllLevels Levels = 0xFF

// UpTo selects priorities 0..p.
func UpTo(p int) Levels {
	if p >= 7 {
		return AllLevels
	}
	if p < 0 {
		return 0
	}
	return Levels(1<<(p+1) - 1)
}

// Norm maps the zero value to AllLevels.
func (l Levels) Norm() Levels {
	if l == 0 {
		return AllLevels
	}
	return l
}

// Has reports whether priority p is selected.
func (l Levels) Has(p int) bool { return p >= 0 && p <= 7 && l.Norm()&(1<<p) != 0 }

// Toggle flips priority p.
func (l Levels) Toggle(p int) Levels {
	if p < 0 || p > 7 {
		return l
	}
	return l.Norm() ^ (1 << p)
}

// Max returns the highest selected priority.
func (l Levels) Max() int {
	l = l.Norm()
	for p := 7; p >= 0; p-- {
		if l&(1<<p) != 0 {
			return p
		}
	}
	return 7
}

// Contiguous reports whether the set is exactly 0..Max.
func (l Levels) Contiguous() bool { return l.Norm() == UpTo(l.Max()) }

// String renders the set compactly: "all", "≤err", or "0,3,6".
func (l Levels) String() string {
	l = l.Norm()
	if l == AllLevels {
		return "all"
	}
	if l.Contiguous() {
		return "≤" + LevelName(l.Max())
	}
	var parts []string
	for p := 0; p <= 7; p++ {
		if l.Has(p) {
			parts = append(parts, LevelName(p))
		}
	}
	return strings.Join(parts, ",")
}

// Query describes one journalctl read.
type Query struct {
	Scope  Scope
	Levels Levels // zero = all
	Unit   string // "" = any
	Since  Range
	// Grep is a case-insensitive substring matched on the client against
	// the message, identifier and unit (journalctl --grep only sees MESSAGE).
	Grep        string
	Limit       int    // 0 = DefaultLimit
	AfterCursor string // only entries after this cursor (follow mode)
}

// Args builds the journalctl arguments. Only the highest selected level is
// sent (-p takes a range); individual levels and Grep are applied by Match.
// With AfterCursor set, Since is not sent: the cursor already bounds it.
func (q Query) Args() []string {
	args := []string{"-o", "json", "--all", "--no-pager"}
	if q.Scope == User {
		args = append(args, "--user")
	}
	limit := q.Limit
	if limit <= 0 {
		limit = DefaultLimit
	}
	args = append(args, "-n", strconv.Itoa(limit))
	if m := q.Levels.Max(); m < 7 {
		args = append(args, "-p", strconv.Itoa(m))
	}
	if q.Unit != "" {
		// In system scope match system and user units (journalctl ORs
		// the two), so rootless podman/user services are found too.
		if q.Scope == System {
			args = append(args, "--unit="+q.Unit)
		}
		args = append(args, "--user-unit="+q.Unit)
	}
	if q.AfterCursor != "" {
		args = append(args, "--after-cursor="+q.AfterCursor)
	} else {
		args = append(args, q.Since.args()...)
	}
	return args
}

// ServerKey identifies the server-side part of the query: two queries with
// the same key fetch the same entries, so only Match needs re-running.
func (q Query) ServerKey() string {
	q.Grep, q.AfterCursor = "", ""
	q.Levels = UpTo(q.Levels.Max())
	return strings.Join(q.Args(), "\x00")
}

// Match applies the client-side filters (individual levels and Grep).
func (q Query) Match(e Entry) bool {
	if !q.Levels.Has(e.Priority) {
		return false
	}
	if q.Grep == "" {
		return true
	}
	return MatchText(e, strings.ToLower(q.Grep))
}

// MatchText reports whether lowerNeedle occurs (case-insensitively) in the
// message, identifier or unit.
func MatchText(e Entry, lowerNeedle string) bool {
	return containsFold(e.Message, lowerNeedle) || containsFold(e.Identifier, lowerNeedle) ||
		containsFold(e.Unit, lowerNeedle)
}

func containsFold(s, lowerNeedle string) bool {
	if lowerNeedle == "" {
		return true
	}
	if len(s) < len(lowerNeedle) {
		return false
	}
	return strings.Contains(strings.ToLower(s), lowerNeedle)
}

// Filter returns the entries that Match.
func (q Query) Filter(in []Entry) []Entry {
	out := make([]Entry, 0, len(in))
	lg := strings.ToLower(q.Grep)
	for _, e := range in {
		if q.Levels.Has(e.Priority) && (lg == "" || MatchText(e, lg)) {
			out = append(out, e)
		}
	}
	return out
}

// Fetch runs journalctl for q and returns the entries in journal order
// (oldest first) without client-side filtering. warning is a permission
// note (see PermissionNote) or "".
func Fetch(ctx context.Context, r execx.Runner, q Query) ([]Entry, string, error) {
	res, err := r.Run(ctx, "journalctl", q.Args()...)
	if err != nil {
		return nil, "", err
	}
	warn := PermissionNote(res.Stderr)
	entries, _ := Parse(res.Stdout)
	if res.ExitCode != 0 && len(entries) == 0 {
		if warn != "" {
			return nil, warn, nil
		}
		return nil, "", fmt.Errorf("journalctl exited %d: %s", res.ExitCode, firstLine(res.Stderr))
	}
	return entries, warn, nil
}

// Read is Fetch followed by Filter.
func Read(ctx context.Context, r execx.Runner, q Query) ([]Entry, string, error) {
	entries, warn, err := Fetch(ctx, r, q)
	if err != nil {
		return nil, warn, err
	}
	return q.Filter(entries), warn, nil
}

// Permission notes shown instead of failing.
const (
	NotePartial = "only your own messages are visible (join group 'systemd-journal', 'wheel' or 'adm' to see the system journal)"
	NoteDenied  = "no journal files could be opened (insufficient permissions)"
)

// PermissionNote inspects journalctl's stderr for its permission hints.
func PermissionNote(stderr []byte) string {
	s := string(stderr)
	switch {
	case strings.Contains(s, "not seeing messages from other users"):
		return NotePartial
	case strings.Contains(s, "insufficient permissions"):
		return NoteDenied
	}
	return ""
}

func firstLine(b []byte) string {
	b = bytes.TrimSpace(b)
	if i := bytes.IndexByte(b, '\n'); i >= 0 {
		b = b[:i]
	}
	if len(b) == 0 {
		return "no error output"
	}
	return string(b)
}
