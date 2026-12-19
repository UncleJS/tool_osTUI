// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 UncleJS

package processes

import (
	"testing"

	"github.com/charmbracelet/x/ansi"
)

func TestWrapUsesDisplayWidth(t *testing.T) {
	out := wrap("日本語日本語日本語", 6, 3) // 2 cells per rune
	if len(out) != 3 {
		t.Fatalf("lines = %q", out)
	}
	for _, l := range out[:2] {
		if w := ansi.StringWidth(l); w > 6 {
			t.Fatalf("line %q is %d cells wide", l, w)
		}
	}
}
