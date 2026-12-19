// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 UncleJS

// Package proc samples the process table straight from /proc.
//
// Each sample reads /proc/<pid>/stat (one small read) and stats the pid
// directory for the owner; the command line and user name are cached per
// process (pid + start time, so reused PIDs are handled). CPU% comes from
// utime+stime deltas between samples.
package proc

import (
	"time"
	"unicode/utf8"

	"github.com/UncleJS/tool_osTUI/internal/ui"
)

// Key is the store key.
const Key = "proc"

// DefaultRoot is the procfs mount point.
const DefaultRoot = "/proc"

// Proc is one process in a snapshot.
type Proc struct {
	PID, PPID int
	UID       int    // -1 when unknown
	User      string // name, or the numeric uid when it has no passwd entry
	Name      string // comm (at most 15 chars)
	Cmdline   string // argv joined by spaces; "" for kernel threads
	State     byte   // R S D Z T t I X …
	Threads   int
	CPU       float64 // percent, 100 = one full core
	CPUShare  float64 // percent of total machine capacity (CPU / NumCPU)
	RSS       uint64  // bytes
	MemPct    float64 // RSS / MemTotal * 100
	Start     time.Time
	StartTick uint64 // start time in clock ticks since boot (identity with PID)
}

// Command returns the command line, or "[name]" for kernel threads.
func (p Proc) Command() string {
	if p.Cmdline != "" {
		return p.Cmdline
	}
	return "[" + p.Name + "]"
}

// Snapshot is one sample of the process table.
type Snapshot struct {
	Procs    []Proc
	Total    int // processes
	Running  int // state R
	Threads  int // sum of threads
	NumCPU   int
	MemTotal uint64
	At       time.Time
}

// StateName describes a /proc state letter.
func StateName(s byte) string {
	switch s {
	case 'R':
		return "running"
	case 'S':
		return "sleeping"
	case 'D':
		return "disk sleep"
	case 'Z':
		return "zombie"
	case 'T':
		return "stopped"
	case 't':
		return "tracing stop"
	case 'I':
		return "idle"
	case 'X', 'x':
		return "dead"
	case 'P':
		return "parked"
	case 'W':
		return "waking"
	}
	return "unknown"
}

// statFields holds what one /proc/<pid>/stat line provides.
type statFields struct {
	Name      []byte // comm, aliasing the input buffer
	State     byte
	PPID      int
	Ticks     uint64 // utime + stime
	Threads   int
	StartTick uint64
	RSSPages  uint64
}

// parseStat parses a /proc/<pid>/stat line without allocating; Name aliases
// b and is sanitized in place (see sanitizeName). The comm field may contain spaces and parentheses, so fields are counted
// after the last ')'.
func parseStat(b []byte) (statFields, bool) {
	var f statFields
	lp, rp := -1, -1
	for i, c := range b {
		if c == '(' && lp < 0 {
			lp = i
		}
		if c == ')' {
			rp = i
		}
	}
	if lp < 0 || rp < lp || rp+2 >= len(b) {
		return f, false
	}
	f.Name = b[lp+1 : rp]
	sanitizeName(f.Name)
	// Fields after ')' start at field 3 (state). idx counts from 3.
	idx := 3
	i := rp + 2
	var utime, stime uint64
	for i < len(b) && idx <= 24 {
		j := i
		for j < len(b) && b[j] != ' ' && b[j] != '\n' {
			j++
		}
		tok := b[i:j]
		switch idx {
		case 3:
			if len(tok) > 0 {
				f.State = tok[0]
			}
		case 4:
			f.PPID = int(atou(tok))
		case 14:
			utime = atou(tok)
		case 15:
			stime = atou(tok)
		case 20:
			f.Threads = int(atou(tok))
		case 22:
			f.StartTick = atou(tok)
		case 24:
			f.RSSPages = atou(tok)
		}
		idx++
		i = j + 1
	}
	if idx <= 24 {
		return f, false
	}
	f.Ticks = utime + stime
	return f, true
}

// sanitizeName neutralises terminal control characters in a comm field in
// place, without allocating: any user can name a process "\x1b]0;…".
// C0 controls and DEL become '?', as do the bytes of C1 controls (U+0080 to
// U+009F, encoded C2 80..C2 9F) and of invalid UTF-8.
func sanitizeName(b []byte) {
	for i := 0; i < len(b); {
		c := b[i]
		if c < 0x80 {
			if c < 0x20 || c == 0x7f {
				b[i] = '?'
			}
			i++
			continue
		}
		r, n := utf8.DecodeRune(b[i:])
		if (r == utf8.RuneError && n == 1) || (r >= 0x80 && r < 0xa0) {
			for j := i; j < i+n; j++ {
				b[j] = '?'
			}
		}
		i += n
	}
}

// atou parses a decimal; negative or invalid input yields 0.
func atou(b []byte) uint64 {
	var n uint64
	for _, c := range b {
		if c < '0' || c > '9' {
			return 0
		}
		n = n*10 + uint64(c-'0')
	}
	return n
}

// isPID reports whether a /proc entry name is all digits.
func isPID(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

// cmdlineString turns NUL-separated argv into a space-joined string, with
// terminal control characters neutralised (ui.Sanitize): argv is chosen by
// whoever started the process.
func cmdlineString(b []byte) string {
	for len(b) > 0 && (b[len(b)-1] == 0 || b[len(b)-1] == '\n') {
		b = b[:len(b)-1]
	}
	out := make([]byte, len(b))
	for i, c := range b {
		if c == 0 || c == '\n' {
			c = ' '
		}
		out[i] = c
	}
	return ui.Sanitize(string(out))
}

// CPUPercent converts a tick delta over elapsed seconds to percent of one
// core. clkTck is ticks per second (USER_HZ, 100 on Linux).
func CPUPercent(prevTicks, curTicks uint64, elapsed float64, clkTck float64) float64 {
	if curTicks < prevTicks || elapsed <= 0 || clkTck <= 0 {
		return 0
	}
	return float64(curTicks-prevTicks) / clkTck / elapsed * 100
}
