// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 UncleJS

package ui

import (
	"fmt"
	"math"
	"strings"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
)

// Bar renders a horizontal utilisation bar of exactly width cells, coloured
// by utilisation level.
func Bar(t *Theme, pct float64, width int) string {
	return BarColor(t, pct, width, t.Level(pct))
}

// BarColor is Bar with an explicit fill colour.
func BarColor(t *Theme, pct float64, width int, color lipgloss.Color) string {
	if width <= 0 {
		return ""
	}
	pct = clamp(pct, 0, 100)
	filled := int(math.Round(pct / 100 * float64(width)))
	return t.C(color).Render(strings.Repeat("█", filled)) +
		t.C(t.Border).Render(strings.Repeat("░", width-filled))
}

var sparkRunes = []rune("▁▂▃▄▅▆▇█")

// Sparkline renders the last width values. If max <= 0 it auto-scales.
func Sparkline(t *Theme, values []float64, width int, max float64, color lipgloss.Color) string {
	if width <= 0 {
		return ""
	}
	if len(values) > width {
		values = values[len(values)-width:]
	}
	if max <= 0 {
		for _, v := range values {
			max = math.Max(max, v)
		}
		if max == 0 {
			max = 1
		}
	}
	var b strings.Builder
	b.WriteString(strings.Repeat(" ", width-len(values)))
	for _, v := range values {
		i := int(clamp(v/max, 0, 1) * float64(len(sparkRunes)-1))
		b.WriteRune(sparkRunes[i])
	}
	return t.C(color).Render(b.String())
}

// Tile draws a rounded box of exactly w×h cells with a title line and body.
// Body lines beyond the box are dropped; long lines are truncated.
func Tile(t *Theme, title, body string, w, h int) string {
	if w < 6 || h < 3 {
		return ""
	}
	innerW, innerH := w-4, h-2
	lines := []string{t.Bold(Truncate(title, innerW))}
	if body != "" {
		lines = append(lines, strings.Split(body, "\n")...)
	}
	if len(lines) > innerH {
		lines = lines[:innerH]
	}
	for i, l := range lines {
		lines[i] = Truncate(l, innerW)
	}
	return lipgloss.NewStyle().
		Border(lipgloss.RoundedBorder()).
		BorderForeground(t.Border).
		Padding(0, 1).
		Width(w - 2).
		Height(innerH).
		Render(strings.Join(lines, "\n"))
}

// Truncate cuts s (which may contain ANSI codes) to n visible cells.
func Truncate(s string, n int) string {
	if n <= 0 {
		return ""
	}
	if ansi.StringWidth(s) <= n {
		return s
	}
	return ansi.Truncate(s, n, "…")
}

// PadRight pads s with spaces to n visible cells (truncating if longer).
func PadRight(s string, n int) string {
	s = Truncate(s, n)
	if w := ansi.StringWidth(s); w < n {
		s += strings.Repeat(" ", n-w)
	}
	return s
}

// PadLeft right-aligns s in n visible cells.
func PadLeft(s string, n int) string {
	s = Truncate(s, n)
	if w := ansi.StringWidth(s); w < n {
		s = strings.Repeat(" ", n-w) + s
	}
	return s
}

// FitBlock forces a rendered block to exactly w×h (pads or crops).
func FitBlock(s string, w, h int) string {
	w, h = max(w, 0), max(h, 0)
	lines := strings.Split(s, "\n")
	if len(lines) > h {
		lines = lines[:h]
	}
	for len(lines) < h {
		lines = append(lines, "")
	}
	for i, l := range lines {
		lines[i] = PadRight(l, w)
	}
	return strings.Join(lines, "\n")
}

// Bytes formats n using IEC units ("12.3 GiB").
func Bytes(n uint64) string {
	const unit = 1024
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}
	div, exp := uint64(unit), 0
	for m := n / unit; m >= unit && exp < 5; m /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %ciB", float64(n)/float64(div), "KMGTPE"[exp])
}

// Rate formats bytes/second.
func Rate(bps float64) string {
	if bps < 0 {
		bps = 0
	}
	return Bytes(uint64(bps)) + "/s"
}

// Pct formats a percentage with no decimals, right-aligned to 4 cells.
func Pct(p float64) string { return fmt.Sprintf("%3.0f%%", clamp(p, 0, 999)) }

func clamp(v, lo, hi float64) float64 {
	if math.IsNaN(v) {
		return lo
	}
	return math.Max(lo, math.Min(hi, v))
}

// Chart draws a multi-row area chart of the last width values in exactly
// width×height cells (newest on the right), scaled to max (0 = auto).
func Chart(t *Theme, values []float64, width, height int, max float64, color lipgloss.Color) string {
	if width <= 0 || height <= 0 {
		return ""
	}
	if len(values) > width {
		values = values[len(values)-width:]
	}
	if max <= 0 {
		for _, v := range values {
			max = math.Max(max, v)
		}
		if max == 0 {
			max = 1
		}
	}
	pad := width - len(values)
	eighths := make([]int, len(values))
	for i, v := range values {
		eighths[i] = int(math.Round(clamp(v/max, 0, 1) * float64(height*8)))
	}
	partial := []rune(" ▁▂▃▄▅▆▇█")
	style := t.C(color)
	rows := make([]string, height)
	for r := 0; r < height; r++ {
		base := (height - 1 - r) * 8
		var b strings.Builder
		b.WriteString(strings.Repeat(" ", pad))
		for _, e := range eighths {
			b.WriteRune(partial[min(8, max0(e-base))])
		}
		rows[r] = style.Render(b.String())
	}
	return strings.Join(rows, "\n")
}

func max0(n int) int {
	if n < 0 {
		return 0
	}
	return n
}
