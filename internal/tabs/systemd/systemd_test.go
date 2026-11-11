// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 UncleJS

package systemdtab

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"

	"github.com/UncleJS/tool_osTUI/internal/collect/systemd"
	"github.com/UncleJS/tool_osTUI/internal/core"
	"github.com/UncleJS/tool_osTUI/internal/execx"
	"github.com/UncleJS/tool_osTUI/internal/state"
	"github.com/UncleJS/tool_osTUI/internal/timefmt"
	"github.com/UncleJS/tool_osTUI/internal/ui"
)

var now = time.Date(2026, 11, 11, 20, 0, 0, 0, time.UTC)

const (
	hcTimer    = "45b43bb7cfdc2840f1970ecb7c58757dfb1008ec374a226a94fca312b8ff7cbb-6f1b2c3d4e5f6a7b.timer"
	journalCmd = "journalctl --user-unit podmantui-demo-tcp.service -n 30 --no-pager -o short-iso"
)

func fixture(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("..", "..", "collect", "systemd", "testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func snapshot(t *testing.T) systemd.Snapshot {
	return systemd.Snapshot{
		Boot:  systemd.ParseAnalyze(fixture(t, "analyze.txt"), 0),
		Blame: systemd.ParseBlame(fixture(t, "blame.txt"), systemd.BlameTop),
		Failed: []systemd.Unit{{
			Scope: systemd.User, Name: "podmantui-demo-tcp.service",
			Description: "podmanTUI demo tcp (busybox nc)", Load: "loaded", Active: "failed", Sub: "failed",
			Since: now.Add(-38 * time.Minute),
		}},
		Timers: []systemd.Timer{
			{Scope: systemd.User, Unit: hcTimer, Activates: strings.TrimSuffix(hcTimer, ".timer") + ".service", Next: now.Add(20 * time.Second), Healthcheck: true, Active: "active"},
			{Scope: systemd.System, Unit: "dnf-makecache.timer", Activates: "dnf-makecache.service", Next: now.Add(33 * time.Minute), Last: now.Add(-27 * time.Minute), Active: "active"},
			{Scope: systemd.System, Unit: "fstrim.timer", Activates: "fstrim.service", Next: now.Add(50 * time.Hour), Last: now.Add(-5 * 24 * time.Hour), Active: "active"},
			{Scope: systemd.User, Unit: "grub-boot-success.timer", Activates: "grub-boot-success.service", Active: "inactive"},
		},
		Reboot: systemd.Reboot{
			Needed: true, Kernel: true, Running: "7.3.3-200.fc44.x86_64", Newest: "7.3.4-200.fc44.x86_64",
			Reason: "kernel 7.3.4-200.fc44.x86_64 installed, running 7.3.3-200.fc44.x86_64",
			Source: "dnf needs-restarting + kernel", Checked: now.Add(-2 * time.Minute),
		},
		SlowAt: now.Add(-2 * time.Minute),
	}
}

func testCtx(t *testing.T) *core.Ctx {
	t.Helper()
	th := ui.Dark()
	cfg := state.Defaults()
	f := execx.NewFake().Set(journalCmd, fixture(t, "journal_user.txt"), 0)
	c := &core.Ctx{Store: core.NewStore(), Theme: &th, Config: &cfg, Run: f}
	core.Put(c.Store, systemd.Key, snapshot(t), nil)
	return c
}

func newTab(c *core.Ctx) *Tab {
	tab := NewTab(c).(*Tab)
	tab.now = func() time.Time { return now }
	return tab
}

func key(s string) tea.KeyMsg {
	switch s {
	case "esc":
		return tea.KeyMsg{Type: tea.KeyEsc}
	case "enter":
		return tea.KeyMsg{Type: tea.KeyEnter}
	case "down":
		return tea.KeyMsg{Type: tea.KeyDown}
	case "up":
		return tea.KeyMsg{Type: tea.KeyUp}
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

var sizes = [][2]int{{80, 24}, {120, 40}, {200, 60}, {60, 12}, {40, 10}, {40, 3}, {20, 1}, {10, 5}}

func TestViewExactSize(t *testing.T) {
	tab := newTab(testCtx(t))
	for _, sec := range []string{"f", "t", "b"} {
		tab.Update(key(sec))
		for _, sz := range sizes {
			checkSize(t, tab.View(sz[0], sz[1]), sz[0], sz[1])
		}
	}
	th := ui.Dark()
	cfg := state.Defaults()
	empty := newTab(&core.Ctx{Store: core.NewStore(), Theme: &th, Config: &cfg})
	for _, sz := range sizes {
		checkSize(t, empty.View(sz[0], sz[1]), sz[0], sz[1])
	}
	if !strings.Contains(ansi.Strip(empty.View(80, 5)), "collecting") {
		t.Error("expected collecting placeholder")
	}
}

func TestHeaderAndFailed(t *testing.T) {
	tab := newTab(testCtx(t))
	out := ansi.Strip(tab.View(160, 30))
	for _, want := range []string{
		"boot 41.3s = 9.6s firmware + 2.4s loader + 2.7s kernel + 15.7s initrd + 10.8s userspace",
		"reboot needed · kernel 7.3.4-200.fc44.x86_64 installed, running 7.3.3-200.fc44.x86_64",
		"via dnf needs-restarting + kernel", "checked 2m ago",
		"[f] Failed 1", "[t] Timers 3", "[b] Blame 10", "scope all", "1 healthcheck timers hidden",
		"user", "podmantui-demo-tcp.service", "podmanTUI demo tcp (busybox nc)", "failed/failed",
		timefmt.Local(now.Add(-38 * time.Minute)), "38m ago",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
	if tab.focus != secFailed {
		t.Error("should open on failed units when there are some")
	}
}

func TestTimersAndScope(t *testing.T) {
	tab := newTab(testCtx(t))
	tab.Update(key("t"))
	out := ansi.Strip(tab.View(160, 30))
	for _, want := range []string{
		"dnf-makecache.timer", timefmt.Local(now.Add(33 * time.Minute)), "in 33m", "27m ago",
		"dnf-makecache.service", "fstrim.timer", "in 2d 2h", "grub-boot-success.timer (inactive)",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
	if strings.Contains(out, hcTimer) {
		t.Error("healthcheck timer should be hidden")
	}
	if tab.timers[0].Unit != "dnf-makecache.timer" {
		t.Errorf("first timer %q", tab.timers[0].Unit)
	}
	tab.Update(key("a"))
	if len(tab.timers) != 4 || tab.hidden != 0 {
		t.Errorf("a should show healthcheck timers: %d hidden %d", len(tab.timers), tab.hidden)
	}
	tab.Update(key("s")) // system
	if len(tab.timers) != 2 || len(tab.failed) != 0 || len(tab.blame) != 10 {
		t.Errorf("system scope: timers %d failed %d blame %d", len(tab.timers), len(tab.failed), len(tab.blame))
	}
	tab.Update(key("s")) // user
	if len(tab.timers) != 2 || len(tab.failed) != 1 || len(tab.blame) != 0 {
		t.Errorf("user scope: timers %d failed %d blame %d", len(tab.timers), len(tab.failed), len(tab.blame))
	}
	if !strings.Contains(ansi.Strip(tab.View(120, 20)), "scope user") {
		t.Error("scope label")
	}
	tab.Update(key("s"))
	if tab.scope != scopeAll {
		t.Error("scope should cycle back to all")
	}
}

func TestBlame(t *testing.T) {
	tab := newTab(testCtx(t))
	tab.Update(key("b"))
	out := ansi.Strip(tab.View(120, 20))
	for _, want := range []string{"16.6s", "sys-module-fuse.device", "dev-tpm0.device"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
	ref, ok := tab.selectedUnit()
	if !ok || ref.Scope != systemd.System || ref.Unit != "sys-module-fuse.device" {
		t.Errorf("blame selection %v", ref)
	}
}

func TestJournal(t *testing.T) {
	tab := newTab(testCtx(t))
	tab.View(120, 20)
	cmd := tab.Update(key("enter"))
	if cmd == nil || !tab.detail {
		t.Fatal("enter should open the journal")
	}
	if !strings.Contains(ansi.Strip(tab.View(120, 20)), "loading") {
		t.Error("expected loading")
	}
	tab.Update(cmd())
	for _, sz := range sizes {
		checkSize(t, tab.View(sz[0], sz[1]), sz[0], sz[1])
	}
	out := ansi.Strip(tab.View(160, 20))
	last, _ := time.Parse(time.RFC3339, "2026-11-11T19:21:31+02:00")
	for _, want := range []string{
		"journal user podmantui-demo-tcp.service", "last 30 lines", "esc closes",
		timefmt.Local(last) + " fedora systemd[1859]: Stopped podmantui-demo-tcp.service",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
	if strings.Contains(out, "+02:00 fedora") {
		t.Error("journal timestamps should be reformatted")
	}
	// Follows the end; scrolling up shows earlier lines, G returns.
	tab.Update(key("g"))
	out = ansi.Strip(tab.View(160, 20))
	first, _ := time.Parse(time.RFC3339, "2026-11-11T19:15:31+02:00")
	if !strings.Contains(out, timefmt.Local(first)+" fedora systemd[1859]: Started podmantui-demo-tcp.service") {
		t.Errorf("g should show the first line:\n%s", out)
	}
	tab.Update(key("G"))
	if tab.jOffset != -1 {
		t.Error("G should follow the end")
	}
	tab.Update(key("esc"))
	if tab.detail {
		t.Error("esc should close")
	}
}

func TestJournalForTimerUsesActivatedUnit(t *testing.T) {
	tab := newTab(testCtx(t))
	tab.Update(key("t"))
	tab.View(120, 20)
	ref, ok := tab.selectedUnit()
	if !ok || ref.Unit != "dnf-makecache.service" || ref.Scope != systemd.System {
		t.Fatalf("timer journal ref %v", ref)
	}
	cmd := tab.Update(key("enter"))
	tab.Update(cmd()) // unknown command in the fake → inline error
	out := ansi.Strip(tab.View(120, 20))
	if !strings.Contains(out, "journal system dnf-makecache.service") || !strings.Contains(out, "not installed") {
		t.Errorf("expected inline journal error:\n%s", out)
	}
}

func TestErrorsAndUnknownReboot(t *testing.T) {
	c := testCtx(t)
	s := snapshot(t)
	s.UserErr = "user bus: dial unix /run/user/1000/bus: connect: no such file or directory"
	s.Reboot = systemd.Reboot{Err: "needs-restarting: exit status 1"}
	s.Boot = systemd.Boot{Err: "boot in progress"}
	core.Put(c.Store, systemd.Key, s, nil)
	tab := newTab(c)
	out := ansi.Strip(tab.View(200, 20))
	for _, want := range []string{"boot boot in progress", "reboot unknown", "needs-restarting: exit status 1", "user: user bus: dial unix"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
	checkSize(t, tab.View(80, 24), 80, 24)
	// Up to date.
	s.Reboot = systemd.Reboot{Source: "dnf needs-restarting + kernel", Reason: "up to date", Running: "7.3.3-200.fc44.x86_64", Checked: now}
	core.Put(c.Store, systemd.Key, s, nil)
	if out := ansi.Strip(tab.View(200, 20)); !strings.Contains(out, "reboot not needed · running 7.3.3-200.fc44.x86_64") {
		t.Errorf("up to date line:\n%s", out)
	}
}

func TestOpensOnTimersWithoutFailures(t *testing.T) {
	c := testCtx(t)
	s := snapshot(t)
	s.Failed = nil
	core.Put(c.Store, systemd.Key, s, nil)
	tab := newTab(c)
	tab.View(80, 20)
	if tab.focus != secTimers {
		t.Error("should open on timers")
	}
	if tab.Title() != "systemd" || tab.Capturing() || len(tab.Help()) == 0 || tab.Init() != nil {
		t.Error("title/capturing/help/init")
	}
}
