// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 UncleJS

// Package ui holds the theme and reusable rendering widgets.
//
// Themes only set foreground colours (the terminal background is left alone):
// "dark" suits dark terminals and is the default, "light" suits light ones.
package ui

import "github.com/charmbracelet/lipgloss"

// Theme is the active colour palette. It is shared by pointer; Set swaps it
// in place so every view picks up a toggle on the next render.
type Theme struct {
	Name        string
	Fg          lipgloss.Color
	Muted       lipgloss.Color
	Border      lipgloss.Color
	Accent      lipgloss.Color
	Title       lipgloss.Color
	Ok          lipgloss.Color
	Warn        lipgloss.Color
	Crit        lipgloss.Color
	Info        lipgloss.Color
	TabActiveFg lipgloss.Color
	TabActiveBg lipgloss.Color
	SelectFg    lipgloss.Color
	SelectBg    lipgloss.Color
}

// Dark is the default palette.
func Dark() Theme {
	return Theme{
		Name: "dark", Fg: "#E5E7EB", Muted: "#9CA3AF", Border: "#4B5563",
		Accent: "#7AA2F7", Title: "#BB9AF7", Ok: "#9ECE6A", Warn: "#E0AF68",
		Crit: "#F7768E", Info: "#7DCFFF", TabActiveFg: "#1A1B26", TabActiveBg: "#7AA2F7",
		SelectFg: "#1A1B26", SelectBg: "#BB9AF7",
	}
}

// Light is the palette for light terminals.
func Light() Theme {
	return Theme{
		Name: "light", Fg: "#1F2937", Muted: "#6B7280", Border: "#9CA3AF",
		Accent: "#2563EB", Title: "#7C3AED", Ok: "#15803D", Warn: "#B45309",
		Crit: "#B91C1C", Info: "#0369A1", TabActiveFg: "#FFFFFF", TabActiveBg: "#2563EB",
		SelectFg: "#FFFFFF", SelectBg: "#7C3AED",
	}
}

// ByName returns the palette for "light", else dark.
func ByName(name string) Theme {
	if name == "light" {
		return Light()
	}
	return Dark()
}

// Toggle flips between dark and light in place.
func (t *Theme) Toggle() {
	if t.Name == "dark" {
		*t = Light()
	} else {
		*t = Dark()
	}
}

// S returns a plain style with the theme foreground.
func (t *Theme) S() lipgloss.Style { return lipgloss.NewStyle().Foreground(t.Fg) }

// C returns a style with the given foreground colour.
func (t *Theme) C(c lipgloss.Color) lipgloss.Style { return lipgloss.NewStyle().Foreground(c) }

// Dim renders muted text.
func (t *Theme) Dim(s string) string { return t.C(t.Muted).Render(s) }

// Bold renders bold text in the title colour.
func (t *Theme) Bold(s string) string { return t.C(t.Title).Bold(true).Render(s) }

// Level picks ok/warn/crit for a 0-100 utilisation value.
func (t *Theme) Level(pct float64) lipgloss.Color {
	switch {
	case pct >= 90:
		return t.Crit
	case pct >= 70:
		return t.Warn
	default:
		return t.Ok
	}
}

// Selected is the style for a highlighted table row.
func (t *Theme) Selected() lipgloss.Style {
	return lipgloss.NewStyle().Foreground(t.SelectFg).Background(t.SelectBg).Bold(true)
}
