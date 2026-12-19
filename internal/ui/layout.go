// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 UncleJS

package ui

import (
	"strings"

	"github.com/charmbracelet/lipgloss"
)

// Section is one bordered box in a column. Render gets the inner content
// area (iw×ih) and returns at most ih lines.
type Section struct {
	Title  string
	Want   int // natural number of content lines
	Min    int // content lines before the box is shrunk to its title
	Grow   bool
	Render func(iw, ih int) []string
}

// Box draws a rounded box of exactly w×h with a title line; focused boxes
// get an accent border.
func Box(th *Theme, title string, lines []string, w, h int, focused bool) string {
	if w < 6 || h < 3 {
		return FitBlock("", w, h)
	}
	innerW, innerH := w-4, h-2
	all := []string{th.Bold(Truncate(title, innerW))}
	for _, l := range lines {
		all = append(all, strings.Split(l, "\n")...)
	}
	if len(all) > innerH {
		all = all[:innerH]
	}
	for i, l := range all {
		all[i] = Truncate(l, innerW)
	}
	border := th.Border
	if focused {
		border = th.Accent
	}
	out := lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).BorderForeground(border).
		Padding(0, 1).Width(w - 2).Height(innerH).Render(strings.Join(all, "\n"))
	return FitBlock(out, w, h)
}

// Heights distributes h rows among sections: natural sizes first, spare
// rows to the growing section; when short, the largest are shrunk to their
// min, then trailing (lower priority) sections are dropped (height 0).
func Heights(secs []Section, h int) []int {
	hs := make([]int, len(secs))
	sum := 0
	for i, s := range secs {
		hs[i] = s.Want + 3
		sum += hs[i]
	}
	if sum <= h {
		for i, s := range secs {
			if s.Grow {
				hs[i] += h - sum
				return hs
			}
		}
		if len(hs) > 0 {
			hs[len(hs)-1] += h - sum
		}
		return hs
	}
	shrink := func(floor func(int) int) {
		for sum > h {
			best, gap := -1, 0
			for i := range secs {
				if g := hs[i] - floor(i); g > gap {
					best, gap = i, g
				}
			}
			if best < 0 {
				return
			}
			hs[best]--
			sum--
		}
	}
	shrink(func(i int) int { return min(hs[i], secs[i].Min+3) })
	// Still too tall: drop sections from the end (lowest priority), keeping
	// the first, then shrink what is left down to bare titles.
	for i := len(hs) - 1; i > 0 && sum > h; i-- {
		sum -= hs[i]
		hs[i] = 0
	}
	shrink(func(int) int { return 3 })
	if sum > h && len(hs) > 0 {
		sum -= hs[0]
		hs[0] = 0
	}
	// Hand rows freed by dropping back: up to natural size, then the rest
	// to the growing (or last) remaining Section.
	for i := range hs {
		if hs[i] > 0 && sum < h {
			add := min(h-sum, secs[i].Want+3-hs[i])
			if add > 0 {
				hs[i] += add
				sum += add
			}
		}
	}
	if sum < h {
		last := -1
		for i := range hs {
			if hs[i] > 0 && (last < 0 || !secs[last].Grow) {
				last = i
			}
		}
		if last >= 0 {
			hs[last] += h - sum
		}
	}
	return hs
}

// Stack renders sections stacked into exactly w×h.
func Stack(th *Theme, secs []Section, focus int, w, h int) string {
	hs := Heights(secs, h)
	var parts []string
	for i, s := range secs {
		if hs[i] <= 0 {
			continue
		}
		ih := hs[i] - 3
		var lines []string
		if ih > 0 && s.Render != nil {
			lines = s.Render(w-4, ih)
		}
		parts = append(parts, Box(th, s.Title, lines, w, hs[i], i == focus))
	}
	return FitBlock(strings.Join(parts, "\n"), w, h)
}

// SideBySide joins two exact-size blocks side by side.
func SideBySide(left, right string, w, h int) string {
	return FitBlock(lipgloss.JoinHorizontal(lipgloss.Top, left, right), w, h)
}
