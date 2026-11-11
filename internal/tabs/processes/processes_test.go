// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 UncleJS

package processes

import (
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"

	"github.com/UncleJS/tool_osTUI/internal/collect/proc"
	"github.com/UncleJS/tool_osTUI/internal/core"
	"github.com/UncleJS/tool_osTUI/internal/state"
	"github.com/UncleJS/tool_osTUI/internal/ui"
)

func testCtx() *core.Ctx {
	th := ui.Dark()
	cfg := state.Defaults()
	return &core.Ctx{Store: core.NewStore(), Theme: &th, Config: &cfg}
}

func sample() []proc.Proc {
	return []proc.Proc{
		{PID: 1, PPID: 0, User: "root", Name: "systemd", Cmdline: "/usr/lib/systemd/systemd --system", State: 'S', Threads: 1, CPU: 0.5, RSS: 10 << 20, MemPct: 0.1, Start: time.Unix(1762840000, 0)},
		{PID: 2, PPID: 0, User: "root", Name: "kthreadd", State: 'S', Threads: 1},
		{PID: 900, PPID: 1, User: "jacos", Name: "firefox", Cmdline: "/usr/lib64/firefox/firefox", State: 'R', Threads: 120, CPU: 85, RSS: 2 << 30, MemPct: 12},
		{PID: 950, PPID: 900, User: "jacos", Name: "Web Content", Cmdline: "/usr/lib64/firefox/firefox -contentproc", State: 'S', Threads: 30, CPU: 20, RSS: 500 << 20, MemPct: 3},
		{PID: 1200, PPID: 1, User: "jacos", Name: "bash", Cmdline: "bash", State: 'S', Threads: 1, CPU: 0, RSS: 5 << 20},
	}
}

func put(c *core.Ctx, ps []proc.Proc) {
	core.Put(c.Store, proc.Key, proc.Snapshot{Procs: ps, Total: len(ps), Running: 1, Threads: 153, NumCPU: 16}, nil)
}

func key(s string) tea.KeyMsg {
	switch s {
	case "enter":
		return tea.KeyMsg{Type: tea.KeyEnter}
	case "esc":
		return tea.KeyMsg{Type: tea.KeyEsc}
	case "down":
		return tea.KeyMsg{Type: tea.KeyDown}
	}
	return tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(s)}
}

func checkSize(t *testing.T, out string, w, h int) {
	t.Helper()
	lines := strings.Split(out, "\n")
	if len(lines) != h {
		t.Fatalf("%dx%d: height %d", w, h, len(lines))
	}
	for i, l := range lines {
		if lw := ansi.StringWidth(l); lw != w {
			t.Fatalf("%dx%d: line %d width %d: %q", w, h, i, lw, ansi.Strip(l))
		}
	}
}

func pids(tab *Tab) []int {
	var out []int
	for _, r := range tab.rows {
		out = append(out, r.p.PID)
	}
	return out
}

func TestViewExactSize(t *testing.T) {
	c := testCtx()
	tab := NewTab(c).(*Tab)
	tab.root = "/nonexistent"
	sizes := [][2]int{{80, 24}, {120, 40}, {40, 8}, {200, 60}, {10, 3}}
	for _, sz := range sizes {
		checkSize(t, tab.View(sz[0], sz[1]), sz[0], sz[1])
	}
	put(c, sample())
	for _, sz := range sizes {
		checkSize(t, tab.View(sz[0], sz[1]), sz[0], sz[1])
	}
	tab.Update(key("enter"))
	for _, sz := range sizes {
		checkSize(t, tab.View(sz[0], sz[1]), sz[0], sz[1])
	}
	out := ansi.Strip(tab.View(120, 40))
	for _, want := range []string{"PID 900 · firefox", "cmd /usr/lib64/firefox/firefox", "exe -", "cwd -", "R (running)", "started "} {
		if !strings.Contains(out, want) {
			t.Errorf("detail missing %q:\n%s", want, out)
		}
	}
	tab.Update(key("esc"))
	tab.Update(key("/"))
	if !tab.Capturing() {
		t.Fatal("filter should capture")
	}
	for _, sz := range sizes {
		checkSize(t, tab.View(sz[0], sz[1]), sz[0], sz[1])
	}
}

func TestSortAndReverse(t *testing.T) {
	c := testCtx()
	put(c, sample())
	tab := NewTab(c).(*Tab)
	tab.View(100, 30)
	if got := pids(tab); got[0] != 900 || got[1] != 950 {
		t.Fatalf("cpu sort %v", got)
	}
	tab.Update(key("p"))
	if got := pids(tab); got[0] != 1 || got[4] != 1200 {
		t.Fatalf("pid sort %v", got)
	}
	tab.Update(key("p"))
	if got := pids(tab); got[0] != 1200 {
		t.Fatalf("pid reverse %v", got)
	}
	tab.Update(key("n"))
	if got := pids(tab); got[0] != 1200 || got[4] != 950 {
		t.Fatalf("name sort %v", got)
	}
	tab.Update(key("m"))
	if got := pids(tab); got[0] != 900 || got[1] != 950 {
		t.Fatalf("mem sort %v", got)
	}
}

func TestSelectionFollowsPID(t *testing.T) {
	c := testCtx()
	ps := sample()
	put(c, ps)
	tab := NewTab(c).(*Tab)
	tab.View(100, 30)
	tab.Update(key("down")) // firefox -> Web Content (pid 950)
	if tab.selPID != 950 {
		t.Fatalf("selected %d", tab.selPID)
	}
	// Next refresh: bash becomes the top CPU user, order changes.
	ps2 := append([]proc.Proc(nil), ps...)
	ps2[4].CPU = 99
	time.Sleep(time.Millisecond) // distinct snapshot time
	put(c, ps2)
	tab.View(100, 30)
	if r := tab.rows[tab.table.Cursor]; r.p.PID != 950 {
		t.Fatalf("cursor moved to pid %d (rows %v)", r.p.PID, pids(tab))
	}
	// The selected process exits: cursor keeps its index, selPID updates.
	ps3 := append(append([]proc.Proc(nil), ps2[:3]...), ps2[4])
	time.Sleep(time.Millisecond)
	put(c, ps3)
	tab.View(100, 30)
	if tab.selPID == 950 || tab.rows[tab.table.Cursor].p.PID != tab.selPID {
		t.Fatalf("after exit selPID %d", tab.selPID)
	}
}

func TestFilterAndTree(t *testing.T) {
	c := testCtx()
	put(c, sample())
	tab := NewTab(c).(*Tab)
	tab.View(100, 30)
	tab.Update(key("/"))
	for _, r := range "fire" {
		tab.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}})
	}
	tab.Update(key("enter"))
	if tab.Capturing() {
		t.Fatal("enter should blur")
	}
	tab.View(100, 30)
	if got := pids(tab); len(got) != 2 {
		t.Fatalf("filter rows %v", got)
	}
	if out := ansi.Strip(tab.View(100, 30)); !strings.Contains(out, "filter fire (2)") {
		t.Fatalf("filter header missing:\n%s", out)
	}
	tab.Update(key("esc"))
	tab.View(100, 30)
	if len(tab.rows) != 5 {
		t.Fatal("esc should clear filter")
	}

	tab.Update(key("T"))
	tab.Update(key("p"))
	got := pids(tab)
	want := []int{1, 900, 950, 1200, 2}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("tree order %v want %v", got, want)
		}
	}
	if tab.rows[2].depth != 2 {
		t.Fatalf("depth %d", tab.rows[2].depth)
	}
	out := ansi.Strip(tab.View(100, 30))
	if !strings.Contains(out, "  └ /usr/lib64/firefox/firefox -contentproc") || !strings.Contains(out, "[kthreadd]") {
		t.Fatalf("tree view:\n%s", out)
	}
}
