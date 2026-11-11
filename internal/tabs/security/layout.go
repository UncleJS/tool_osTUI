// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 UncleJS

package securitytab

import (
	"strings"

	"github.com/charmbracelet/lipgloss"

	"github.com/UncleJS/tool_osTUI/internal/ui"
)

// section is one bordered box in a column. Render gets the inner content
// area (iw×ih) and returns at most ih lines.
type section struct {
	title  string
	want   int // natural number of content lines
	min    int // content lines before the box is shrunk to its title
	grow   bool
	render func(iw, ih int) []string
}

// box draws a rounded box of exactly w×h with a title line; focused boxes
// get an accent border.
func box(th *ui.Theme, title string, lines []string, w, h int, focused bool) string {
	if w < 6 || h < 3 {
		return ui.FitBlock("", w, h)
	}
	innerW, innerH := w-4, h-2
	all := []string{th.Bold(ui.Truncate(title, innerW))}
	for _, l := range lines {
		all = append(all, strings.Split(l, "\n")...)
	}
	if len(all) > innerH {
		all = all[:innerH]
	}
	for i, l := range all {
		all[i] = ui.Truncate(l, innerW)
	}
	border := th.Border
	if focused {
		border = th.Accent
	}
	out := lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).BorderForeground(border).
		Padding(0, 1).Width(w - 2).Height(innerH).Render(strings.Join(all, "\n"))
	return ui.FitBlock(out, w, h)
}

// heights distributes h rows among sections: natural sizes first, spare
// rows to the growing section; when short, the largest are shrunk to their
// min, then trailing (lower priority) sections are dropped (height 0).
func heights(secs []section, h int) []int {
	hs := make([]int, len(secs))
	sum := 0
	for i, s := range secs {
		hs[i] = s.want + 3
		sum += hs[i]
	}
	if sum <= h {
		for i, s := range secs {
			if s.grow {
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
	shrink(func(i int) int { return min(hs[i], secs[i].min+3) })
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
	// to the growing (or last) remaining section.
	for i := range hs {
		if hs[i] > 0 && sum < h {
			add := min(h-sum, secs[i].want+3-hs[i])
			if add > 0 {
				hs[i] += add
				sum += add
			}
		}
	}
	if sum < h {
		last := -1
		for i := range hs {
			if hs[i] > 0 && (last < 0 || !secs[last].grow) {
				last = i
			}
		}
		if last >= 0 {
			hs[last] += h - sum
		}
	}
	return hs
}

// column renders sections stacked into exactly w×h.
func column(th *ui.Theme, secs []section, focus int, w, h int) string {
	hs := heights(secs, h)
	var parts []string
	for i, s := range secs {
		if hs[i] <= 0 {
			continue
		}
		ih := hs[i] - 3
		var lines []string
		if ih > 0 && s.render != nil {
			lines = s.render(w-4, ih)
		}
		parts = append(parts, box(th, s.title, lines, w, hs[i], i == focus))
	}
	return ui.FitBlock(strings.Join(parts, "\n"), w, h)
}

// columns joins two exact-size blocks side by side.
func columns(left, right string, w, h int) string {
	return ui.FitBlock(lipgloss.JoinHorizontal(lipgloss.Top, left, right), w, h)
}
