// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 UncleJS

package ui

import (
	"strings"
	"unicode/utf8"

	"github.com/charmbracelet/x/ansi"
)

// Text that other local users control (process names, command lines, log
// messages, container names…) must never reach the terminal raw: an escape
// sequence in it could set the window title, write the clipboard (OSC 52),
// move the cursor or forge a mouse-zone marker (see Mark). Collectors run
// such text through Sanitize when they take it in.

// isControl reports whether r is a C0 control, DEL or a C1 control.
func isControl(r rune) bool {
	return r < 0x20 || r == 0x7f || (r >= 0x80 && r < 0xa0)
}

// needsSanitize is a fast check: does s hold a control character (C0, DEL,
// C1) or invalid UTF-8 anywhere? Multi-byte runes are decoded so a control
// after non-ASCII text is still found.
func needsSanitize(s string) bool {
	for i := 0; i < len(s); {
		c := s[i]
		if c < 0x80 {
			if c < 0x20 || c == 0x7f {
				return true
			}
			i++
			continue
		}
		r, n := utf8.DecodeRuneInString(s[i:])
		if (r == utf8.RuneError && n == 1) || isControl(r) {
			return true
		}
		i += n
	}
	return false
}

// Sanitize makes untrusted text safe to print: tabs become a space, every
// other C0 control (ESC, BEL, CR, LF, …), DEL and C1 control (U+0080 to
// U+009F) becomes '?', and invalid UTF-8 becomes U+FFFD. Printable text,
// including non-ASCII, is unchanged, and so is s when nothing needs fixing.
func Sanitize(s string) string {
	if !needsSanitize(s) {
		return s
	}
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s { // invalid bytes decode as utf8.RuneError (U+FFFD)
		switch {
		case r == '\t':
			b.WriteByte(' ')
		case isControl(r):
			b.WriteByte('?')
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

// SanitizeAll applies Sanitize to every element of list in place and
// returns it.
func SanitizeAll(list []string) []string {
	for i, s := range list {
		list[i] = Sanitize(s)
	}
	return list
}

// CleanText strips ANSI escape sequences from s, writes newline for each
// '\n' and tab for each '\t', drops every other control character and
// replaces invalid UTF-8 with U+FFFD. It suits log text, where colour codes
// are common and should simply disappear.
func CleanText(s, newline, tab string) string {
	if !needsSanitize(s) {
		return s
	}
	s = ansi.Strip(s)
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		switch {
		case r == '\n':
			b.WriteString(newline)
		case r == '\t':
			b.WriteString(tab)
		case isControl(r):
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

// sanitizeStyled is the Table's backstop for cells, which may carry styling:
// SGR sequences ("ESC [ params m", what lipgloss emits) are kept, any other
// escape has its ESC replaced by '?', and other controls are handled as in
// Sanitize. Cell data from collectors is already sanitized; this only
// catches what a caller forgot.
func sanitizeStyled(s string) string {
	if !needsSanitize(s) {
		return s
	}
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); {
		if s[i] == 0x1b {
			if n := sgrLen(s[i:]); n > 0 {
				b.WriteString(s[i : i+n])
				i += n
				continue
			}
		}
		r, size := utf8.DecodeRuneInString(s[i:])
		switch {
		case r == '\t':
			b.WriteByte(' ')
		case isControl(r):
			b.WriteByte('?')
		default:
			b.WriteRune(r) // RuneError for invalid bytes
		}
		i += size
	}
	return b.String()
}

// sgrLen returns the length of an SGR sequence at the start of s, or 0.
func sgrLen(s string) int {
	if len(s) < 3 || s[0] != 0x1b || s[1] != '[' {
		return 0
	}
	for i := 2; i < len(s); i++ {
		c := s[i]
		switch {
		case c >= '0' && c <= '9', c == ';', c == ':':
		case c == 'm':
			return i + 1
		default:
			return 0
		}
	}
	return 0
}
