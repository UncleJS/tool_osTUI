// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 UncleJS

package ui

import (
	"fmt"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
)

func TestTableScrollAndSize(t *testing.T) {
	th := Dark()
	tb := &Table{Cols: []Column{{Title: "PID", Width: 6, Right: true}, {Title: "Name"}}}
	var rows [][]string
	for i := 0; i < 50; i++ {
		rows = append(rows, []string{fmt.Sprint(i), fmt.Sprintf("proc-%d", i)})
	}
	tb.SetRows(rows)
	out := tb.View(&th, 40, 10)
	lines := strings.Split(out, "\n")
	if len(lines) != 10 {
		t.Fatalf("height %d", len(lines))
	}
	for i, l := range lines {
		if ansi.StringWidth(l) != 40 {
			t.Fatalf("line %d width %d", i, ansi.StringWidth(l))
		}
	}
	tb.HandleKey("G")
	out = ansi.Strip(tb.View(&th, 40, 10))
	if !strings.Contains(out, "proc-49") || strings.Contains(out, "proc-0 ") {
		t.Fatalf("end not visible:\n%s", out)
	}
	if tb.ScrollStatus() != "50/50" {
		t.Fatalf("status %s", tb.ScrollStatus())
	}
	tb.SetRows(rows[:3])
	if tb.Selected() != 2 {
		t.Fatalf("cursor not clamped: %d", tb.Selected())
	}
	tb.SetRows(nil)
	if tb.Selected() != -1 {
		t.Fatal("empty table must select -1")
	}
}
