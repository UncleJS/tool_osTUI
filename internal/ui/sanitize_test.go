// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 UncleJS

package ui

import (
	"strings"
	"testing"
)

// hostile are inputs that must not reach the terminal raw.
var hostile = []string{
	"\x1b]52;c;cm0K\a",   // OSC 52: write the clipboard
	"\x1b]0;x\x07",       // set the window title
	"\x1b[1z",            // forged mouse-zone marker
	"a\u009b31mb\u009dc", // C1 CSI / OSC
}

func noControls(t *testing.T, label, s string) {
	t.Helper()
	for _, r := range s {
		if isControl(r) {
			t.Errorf("%s: %q still has control %U", label, s, r)
		}
	}
}

func TestSanitize(t *testing.T) {
	for _, in := range hostile {
		noControls(t, "Sanitize", Sanitize(in))
	}
	cases := map[string]string{
		"plain":                 "plain",
		"héllo wörld ✓":         "héllo wörld ✓",
		"a\tb":                  "a b",
		"\x1b]0;x\x07":          "?]0;x?",
		"\x1b[1z":               "?[1z",
		"x\r\ny\x7f":            "x??y?",
		"bad\xffutf8":           "bad\uFFFDutf8",
		"c1\u0085":              "c1?",
		"\x1b]52;c;cm0K\a tail": "?]52;c;cm0K? tail",
	}
	for in, want := range cases {
		if got := Sanitize(in); got != want {
			t.Errorf("Sanitize(%q) = %q, want %q", in, got, want)
		}
	}
	if s := "unchanged"; Sanitize(s) != s {
		t.Error("clean input changed")
	}
}

func TestCleanText(t *testing.T) {
	if got := CleanText("a\x1b[31mred\x1b[0m\tb\r\nc", " ↵ ", " "); got != "ared b ↵ c" {
		t.Errorf("got %q", got)
	}
	for _, in := range hostile {
		noControls(t, "CleanText", CleanText(in, "\n", " "))
	}
}

func TestSanitizeStyled(t *testing.T) {
	th := Dark()
	styled := th.C(th.Crit).Render("red")
	if got := sanitizeStyled(styled); got != styled {
		t.Errorf("SGR styling lost: %q → %q", styled, got)
	}
	if got := sanitizeStyled("\x1b[1;31mx\x1b[0m"); got != "\x1b[1;31mx\x1b[0m" {
		t.Errorf("SGR changed: %q", got)
	}
	for _, in := range hostile {
		got := sanitizeStyled(in)
		noControls(t, "sanitizeStyled", got)
	}
	if got := sanitizeStyled("a\x1b[2Jb"); got != "a?[2Jb" {
		t.Errorf("erase display kept: %q", got)
	}
}

func TestTableNeutralisesEscapes(t *testing.T) {
	ResetZones()
	th := Dark()
	tb := &Table{Cols: []Column{{Title: "A", Width: 20}, {Title: "B"}}}
	var rows [][]string
	for _, h := range hostile {
		rows = append(rows, []string{h, "x" + h})
	}
	tb.SetRows(rows)
	frame, zones := ScanZones(tb.View(&th, 60, len(rows)+1))
	if strings.ContainsAny(frame, "\a\x07") || strings.Contains(frame, "\x1b]") ||
		strings.Contains(frame, "\x1b[1z") || strings.ContainsRune(frame, '\u009b') {
		t.Errorf("escape survived:\n%q", frame)
	}
	if len(zones) != len(rows) {
		t.Fatalf("zones %d, want %d (one per row)", len(zones), len(rows))
	}
	for _, z := range zones {
		if _, ok := z.Target.(RowZone); !ok {
			t.Errorf("unexpected zone target %#v", z.Target)
		}
	}
}

func TestSanitizeAfterNonASCII(t *testing.T) {
	for _, in := range []string{
		"é\x1b]0;x\a",
		"ü\x1b]52;c;cm0K\a",
		"é\x1b[3z",
		"ü\u009b31m",
		"✓\x07",
	} {
		for name, out := range map[string]string{
			"Sanitize":       Sanitize(in),
			"CleanText":      CleanText(in, " ", " "),
			"sanitizeStyled": sanitizeStyled(in),
		} {
			if strings.ContainsAny(out, "\x1b\a\u009b") {
				t.Errorf("%s(%q) = %q, still has a control", name, in, out)
			}
		}
	}
	if got := Sanitize("héllo £ wörld ✓"); got != "héllo £ wörld ✓" {
		t.Errorf("clean non-ASCII changed: %q", got)
	}
}
