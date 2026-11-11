// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 UncleJS

package updatestab

import (
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"

	"github.com/UncleJS/tool_osTUI/internal/collect/updates"
	"github.com/UncleJS/tool_osTUI/internal/core"
	"github.com/UncleJS/tool_osTUI/internal/state"
	"github.com/UncleJS/tool_osTUI/internal/ui"
)

var now = time.Date(2026, 11, 11, 20, 0, 0, 0, time.UTC)

func testCtx() *core.Ctx {
	th := ui.Dark()
	cfg := state.Defaults()
	c := &core.Ctx{Store: core.NewStore(), Theme: &th, Config: &cfg}
	core.Put(c.Store, updates.Key, updates.Snapshot{
		LastChecked: now.Add(-3 * time.Hour),
		Sources: []updates.SourceResult{
			{Name: updates.SrcDNF, Count: 2, Security: 1, Checked: now.Add(-3 * time.Hour), Items: []updates.Item{
				{Source: updates.SrcDNF, Name: "curl.x86_64", From: "8.18.0-4.fc44", To: "8.18.0-14.fc44", Repo: "updates", Type: "security (Moderate)", Security: true},
				{Source: updates.SrcDNF, Name: "glib2.x86_64", From: "2.88.0-1.fc44", To: "2.88.4-1.fc44", Repo: "updates", Type: "enhancement"},
			}},
			{Name: updates.SrcFlatpak, Count: 1, Checked: now.Add(-3 * time.Hour), Items: []updates.Item{
				{Source: updates.SrcFlatpak, Name: "org.darktable.Darktable", From: "5.6.1", To: "5.6.1", Repo: "fedora", Type: "system"},
			}},
			{Name: updates.SrcFirmware, Skipped: updates.SkipNotInstalled},
			{Name: updates.SrcContainers, Err: "podman exited 125: boom"},
		},
	}, nil)
	return c
}

func newTab(c *core.Ctx) *Tab {
	t := NewTab(c).(*Tab)
	t.now = func() time.Time { return now }
	return t
}

func key(s string) tea.KeyMsg {
	switch s {
	case "esc":
		return tea.KeyMsg{Type: tea.KeyEsc}
	case "enter":
		return tea.KeyMsg{Type: tea.KeyEnter}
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
			t.Fatalf("%dx%d: line %d width %d", w, h, i, lw)
		}
	}
}

func TestViewExactSize(t *testing.T) {
	tab := newTab(testCtx())
	for _, sz := range [][2]int{{80, 24}, {120, 40}, {200, 60}, {40, 10}, {40, 3}, {20, 1}} {
		checkSize(t, tab.View(sz[0], sz[1]), sz[0], sz[1])
	}
	out := ansi.Strip(tab.View(160, 30))
	for _, want := range []string{
		"Updates", "3 pending", "1 security", "last checked: ", "(3h 0m ago)",
		"curl.x86_64", "8.18.0-4.fc44 → 8.18.0-14.fc44", "security (Moderate)",
		"org.darktable.Darktable", "5.6.1 · new build", "skipped: not installed", "✗ podman exited 125: boom",
		"io.containers.autoupdate",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
	// Empty store and running state still fit exactly.
	th := ui.Dark()
	cfg := state.Defaults()
	empty := newTab(&core.Ctx{Store: core.NewStore(), Theme: &th, Config: &cfg})
	checkSize(t, empty.View(80, 24), 80, 24)
	if !strings.Contains(ansi.Strip(empty.View(80, 24)), "loading") {
		t.Error("expected loading")
	}
	c := testCtx()
	it, _ := core.Get[updates.Snapshot](c.Store, updates.Key)
	s := it.Value
	s.Running = true
	core.Put(c.Store, updates.Key, s, nil)
	if !strings.Contains(ansi.Strip(newTab(c).View(120, 30)), "checking…") {
		t.Error("expected checking…")
	}
}

func TestFilters(t *testing.T) {
	c := testCtx()
	tab := newTab(c)
	it, _ := core.Get[updates.Snapshot](c.Store, updates.Key)
	snap := it.Value
	if n := len(tab.visible(snap)); n != 3 {
		t.Fatalf("all: %d", n)
	}
	tab.Update(key("f"))
	if v := tab.visible(snap); len(v) != 1 || v[0].Source != updates.SrcFlatpak {
		t.Fatalf("flatpak filter: %v", v)
	}
	tab.Update(key("d"))
	if n := len(tab.visible(snap)); n != 2 {
		t.Fatalf("dnf filter: %d", n)
	}
	tab.Update(key("a"))

	// Text filter captures keys until esc/enter.
	tab.Update(key("/"))
	if !tab.Capturing() {
		t.Fatal("should capture after /")
	}
	for _, r := range "glib" {
		tab.Update(key(string(r)))
	}
	if v := tab.visible(snap); len(v) != 1 || v[0].Name != "glib2.x86_64" {
		t.Fatalf("text filter: %v", v)
	}
	tab.Update(key("enter"))
	if tab.Capturing() {
		t.Fatal("enter should blur")
	}
	if n := len(tab.visible(snap)); n != 1 {
		t.Fatal("filter should stay after enter")
	}
	tab.Update(key("esc"))
	if n := len(tab.visible(snap)); n != 3 {
		t.Fatal("esc should clear the text filter")
	}
	tab.Update(key("/"))
	tab.Update(key("esc"))
	if tab.Capturing() {
		t.Fatal("esc should blur")
	}
	if tab.Title() != "Updates" {
		t.Fatal("title")
	}
	found := false
	for _, h := range tab.Help() {
		if h.Key == "u" {
			found = true
		}
	}
	if !found {
		t.Fatal("help should mention u")
	}
}
