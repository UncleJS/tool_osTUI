// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 UncleJS

package timefmt

import (
	"testing"
	"time"
)

func TestUTCRoundTrip(t *testing.T) {
	in := time.Date(2026, 11, 8, 14, 5, 9, 0, time.FixedZone("x", 2*3600))
	s := UTC(in)
	if s != "2026-11-08T12:05:09Z" {
		t.Fatalf("UTC() = %q", s)
	}
	back, err := ParseUTC(s)
	if err != nil || !back.Equal(in) {
		t.Fatalf("ParseUTC(%q) = %v, %v", s, back, err)
	}
}

func TestLocalFormat(t *testing.T) {
	if got := Local(time.Time{}); got != "never" {
		t.Fatalf("zero = %q", got)
	}
	in := time.Date(2026, 11, 8, 14, 5, 9, 0, time.Local)
	if got := Local(in); got != "2026-11-08 14:05:09" {
		t.Fatalf("Local() = %q", got)
	}
}

func TestDuration(t *testing.T) {
	cases := map[time.Duration]string{
		42 * time.Second:                "42s",
		5 * time.Minute:                 "5m",
		3*time.Hour + 12*time.Minute:    "3h 12m",
		4*24*time.Hour + 2*time.Hour:    "4d 2h",
		26*time.Hour + 59*time.Minute:   "1d 2h",
		59*time.Minute + 59*time.Second: "59m",
	}
	for d, want := range cases {
		if got := Duration(d); got != want {
			t.Errorf("Duration(%v) = %q, want %q", d, got, want)
		}
	}
}

func TestLogIsUTC(t *testing.T) {
	loc := time.FixedZone("SAST", 2*3600)
	if got := Log(time.Date(2026, 11, 11, 20, 52, 11, 0, loc)); got != "2026-11-11 18:52:11" {
		t.Fatalf("Log = %q", got)
	}
}
