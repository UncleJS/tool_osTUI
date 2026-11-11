// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 UncleJS

// Package journal reads the systemd journal through `journalctl -o json`
// (the binary is static, so sd-journal is not available) and provides a
// 24h error/warning summary for the dashboard.
package journal

import (
	"bytes"
	"encoding/json"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// DefaultPriority is used when an entry has no PRIORITY field (syslog "info").
const DefaultPriority = 6

// LevelNames are the short syslog level names, indexed by priority 0-7.
var LevelNames = [8]string{"emerg", "alert", "crit", "err", "warn", "notice", "info", "debug"}

// LevelName returns the short name for priority p ("?" when out of range).
func LevelName(p int) string {
	if p < 0 || p > 7 {
		return "?"
	}
	return LevelNames[p]
}

// Entry is one journal record.
type Entry struct {
	Time       time.Time // from __REALTIME_TIMESTAMP (µs since the epoch)
	Priority   int       // 0-7, DefaultPriority when missing
	Identifier string    // SYSLOG_IDENTIFIER, else _COMM
	Unit       string    // _SYSTEMD_USER_UNIT, else _SYSTEMD_UNIT
	PID        int       // _PID (0 when missing)
	Hostname   string    // _HOSTNAME
	Message    string    // MESSAGE decoded to UTF-8, trailing whitespace trimmed
	Cursor     string    // __CURSOR
	// Fields holds every field as decoded text for the detail view.
	// Multi-valued fields are joined with newlines; fields journalctl
	// omitted for size are "(omitted)".
	Fields map[string]string
}

// Source is the identifier, falling back to the unit.
func (e Entry) Source() string {
	if e.Identifier != "" {
		return e.Identifier
	}
	return e.Unit
}

// FieldNames returns the entry's field names, sorted.
func (e Entry) FieldNames() []string {
	names := make([]string, 0, len(e.Fields))
	for k := range e.Fields {
		names = append(names, k)
	}
	sort.Strings(names)
	return names
}

// Parse decodes `journalctl -o json` output (one object per line). Lines
// that are not JSON objects are skipped and counted.
func Parse(data []byte) (entries []Entry, skipped int) {
	for len(data) > 0 {
		var line []byte
		if i := bytes.IndexByte(data, '\n'); i >= 0 {
			line, data = data[:i], data[i+1:]
		} else {
			line, data = data, nil
		}
		line = bytes.TrimSpace(line)
		if len(line) == 0 {
			continue
		}
		e, ok := ParseLine(line)
		if !ok {
			skipped++
			continue
		}
		entries = append(entries, e)
	}
	return entries, skipped
}

// ParseLine decodes one JSON journal record.
func ParseLine(line []byte) (Entry, bool) {
	if len(line) == 0 || line[0] != '{' {
		return Entry{}, false
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(line, &raw); err != nil {
		return Entry{}, false
	}
	e := Entry{Priority: DefaultPriority, Fields: make(map[string]string, len(raw))}
	for k, v := range raw {
		e.Fields[k] = decodeValue(v)
	}
	f := e.Fields
	if us, err := strconv.ParseInt(f["__REALTIME_TIMESTAMP"], 10, 64); err == nil {
		e.Time = time.UnixMicro(us)
	}
	if p, err := strconv.Atoi(strings.TrimSpace(f["PRIORITY"])); err == nil && p >= 0 && p <= 7 {
		e.Priority = p
	}
	e.Identifier = f["SYSLOG_IDENTIFIER"]
	if e.Identifier == "" {
		e.Identifier = f["_COMM"]
	}
	e.Unit = f["_SYSTEMD_USER_UNIT"]
	if e.Unit == "" {
		e.Unit = f["_SYSTEMD_UNIT"]
	}
	e.PID, _ = strconv.Atoi(f["_PID"])
	e.Hostname = f["_HOSTNAME"]
	e.Message = strings.TrimRight(f["MESSAGE"], " \t\r\n")
	e.Cursor = f["__CURSOR"]
	return e, true
}

// decodeValue turns one JSON field value into text. journalctl emits a
// string, an array of byte values (non-UTF-8 or binary data), null (field
// too large), or an array of those (field set more than once).
func decodeValue(v json.RawMessage) string {
	v = bytes.TrimSpace(v)
	if len(v) == 0 {
		return ""
	}
	switch v[0] {
	case '"':
		var s string
		if json.Unmarshal(v, &s) == nil {
			return s
		}
	case 'n':
		return "(omitted)"
	case '[':
		var bs []int
		if json.Unmarshal(v, &bs) == nil {
			return bytesToText(bs)
		}
		var multi []json.RawMessage
		if json.Unmarshal(v, &multi) == nil {
			parts := make([]string, 0, len(multi))
			for _, m := range multi {
				parts = append(parts, decodeValue(m))
			}
			return strings.Join(parts, "\n")
		}
	}
	return string(v)
}

func bytesToText(bs []int) string {
	b := make([]byte, len(bs))
	for i, n := range bs {
		b[i] = byte(n)
	}
	if utf8.Valid(b) {
		return string(b)
	}
	return strings.ToValidUTF8(string(b), "�")
}
