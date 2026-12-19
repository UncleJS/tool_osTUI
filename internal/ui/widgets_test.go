// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 UncleJS

package ui

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
)

func TestBarWidth(t *testing.T) {
	th := Dark()
	for _, p := range []float64{-5, 0, 33.3, 100, 250} {
		if w := ansi.StringWidth(Bar(&th, p, 10)); w != 10 {
			t.Errorf("Bar(%v) width = %d", p, w)
		}
	}
}

func TestTileExactSize(t *testing.T) {
	th := Dark()
	body := strings.Repeat("a very long line that must be truncated\n", 20)
	out := Tile(&th, "Title", body, 30, 8)
	lines := strings.Split(out, "\n")
	if len(lines) != 8 {
		t.Fatalf("height = %d", len(lines))
	}
	for i, l := range lines {
		if w := ansi.StringWidth(l); w != 30 {
			t.Fatalf("line %d width = %d: %q", i, w, l)
		}
	}
}

func TestBytes(t *testing.T) {
	cases := map[uint64]string{0: "0 B", 1023: "1023 B", 1024: "1.0 KiB", 5 << 30: "5.0 GiB"}
	for in, want := range cases {
		if got := Bytes(in); got != want {
			t.Errorf("Bytes(%d) = %q, want %q", in, got, want)
		}
	}
}

func TestSparklineWidth(t *testing.T) {
	th := Dark()
	if w := ansi.StringWidth(Sparkline(&th, []float64{1, 2, 3}, 8, 0, th.Accent)); w != 8 {
		t.Fatalf("width = %d", w)
	}
}

func TestChart(t *testing.T) {
	th := Dark()
	out := ansi.Strip(Chart(&th, []float64{0, 50, 100}, 5, 2, 100, th.Accent))
	want := "    █\n   ██"
	if out != want {
		t.Fatalf("got %q want %q", out, want)
	}
	if Chart(&th, nil, 0, 3, 0, th.Accent) != "" {
		t.Fatal("zero width must be empty")
	}
}

func TestFitBlockNegativeSize(t *testing.T) {
	for _, c := range [][2]int{{-1, 3}, {5, -2}, {-4, -4}} {
		got := FitBlock("abc\ndef", c[0], c[1])
		w, h := max(c[0], 0), max(c[1], 0)
		lines := strings.Split(got, "\n")
		if h > 0 && len(lines) != h {
			t.Fatalf("%v: %d lines", c, len(lines))
		}
		for _, l := range lines {
			if h > 0 && ansi.StringWidth(l) != w {
				t.Fatalf("%v: width %d", c, ansi.StringWidth(l))
			}
		}
	}
}
