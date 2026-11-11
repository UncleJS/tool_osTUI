// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 UncleJS

package securitytab

import (
	"errors"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"

	"github.com/UncleJS/tool_osTUI/internal/collect/security"
	"github.com/UncleJS/tool_osTUI/internal/core"
	"github.com/UncleJS/tool_osTUI/internal/state"
	"github.com/UncleJS/tool_osTUI/internal/ui"
)

var now = time.Date(2026, 11, 11, 20, 0, 0, 0, time.UTC)

func emptyCtx() *core.Ctx {
	th := ui.Dark()
	cfg := state.Defaults()
	return &core.Ctx{Store: core.NewStore(), Theme: &th, Config: &cfg}
}

func sample() security.Snapshot {
	return security.Snapshot{
		SELinux:  security.SELinux{Mode: security.ModeEnforcing, ConfigMode: "enforcing", Policy: "targeted", PolicyVers: "35"},
		AVCCount: 14,
		AVCs: []security.AVC{
			{Time: now.Add(-time.Hour), Comm: "chcon", Perm: "mac_admin", TClass: "capability2",
				SContext: "system_u:system_r:tuned_t:s0", TContext: "system_u:system_r:tuned_t:s0",
				Message: "AVC avc:  denied  { mac_admin } for  pid=1234 comm=\"chcon\" capability=33  scontext=system_u:system_r:tuned_t:s0 tcontext=system_u:system_r:tuned_t:s0 tclass=capability2 permissive=0"},
			{Time: now.Add(-2 * time.Hour), Comm: "httpd", Perm: "read write", TClass: "file", Target: "index.html", Permissive: true,
				SContext: "system_u:system_r:httpd_t:s0", TContext: "unconfined_u:object_r:user_home_t:s0"},
		},
		FailedCount: 1,
		Failed:      []security.FailedLogin{{Time: now.Add(-3 * time.Hour), Service: "sshd", User: "root", Source: "203.0.113.7", Message: "Failed password for root from 203.0.113.7 port 52211 ssh2"}},
		Firewall: security.Firewall{State: "RUNNING", Version: "2.4.4", DefaultZone: "FedoraWorkstation", Zones: []security.Zone{
			{Name: "FedoraWorkstation", Default: true, Target: "default", Interfaces: []string{"wlp4s0"}, Services: []string{"dhcpv6-client", "ssh"}, Ports: []string{"1025-65535/tcp"}},
			{Name: "libvirt", Target: "ACCEPT", Interfaces: []string{"virbr0", "virbr1"}, Services: []string{"dhcp", "dns"}},
		}},
		Logins: []security.Login{
			{User: "alice", TTY: "pts/2", Host: "203.0.113.24", Time: now.Add(-30 * time.Minute), End: now.Add(-25 * time.Minute), Duration: "00:05"},
			{User: "alice", TTY: "tty2", Host: "local", Time: now.Add(-10 * time.Hour), Status: "still logged in"},
		},
		AutoUpdates: security.AutoUpdates{TimerState: "not installed", Gnome: "on", GnomeApply: "on"},
	}
}

func fullCtx() *core.Ctx {
	c := emptyCtx()
	core.Put(c.Store, security.Key, sample(), nil)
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
	case "down":
		return tea.KeyMsg{Type: tea.KeyDown}
	}
	return tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(s)}
}

func checkSize(t *testing.T, out string, w, h int) {
	t.Helper()
	lines := strings.Split(out, "\n")
	if len(lines) != h {
		t.Fatalf("%dx%d: got %d lines", w, h, len(lines))
	}
	for i, l := range lines {
		if got := ansi.StringWidth(l); got != w {
			t.Fatalf("%dx%d: line %d width %d: %q", w, h, i, got, ansi.Strip(l))
		}
	}
}

var sizes = [][2]int{{100, 30}, {120, 40}, {200, 60}, {80, 24}, {40, 10}, {20, 4}, {8, 2}, {1, 1}}

func TestViewSizes(t *testing.T) {
	for _, c := range []*core.Ctx{emptyCtx(), fullCtx()} {
		tab := newTab(c)
		for _, sz := range sizes {
			checkSize(t, tab.View(sz[0], sz[1]), sz[0], sz[1])
		}
		for _, k := range []string{"z", "enter"} {
			tab.Update(key(k))
		}
		for _, sz := range sizes {
			checkSize(t, tab.View(sz[0], sz[1]), sz[0], sz[1])
		}
	}
}

func TestViewContent(t *testing.T) {
	tab := newTab(fullCtx())
	out := ansi.Strip(tab.View(170, 40))
	for _, want := range []string{"Enforcing", "targeted", "FedoraWorkstation", "SELinux denials (24h): 14, newest 2", "mac_admin", "tuned_t",
		"Failed logins (24h): 1", "203.0.113.7", "libvirt", "virbr0", "dhcpv6-client", "still logged in", "GNOME Software downloads updates",
		"2026-11-11 "} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in\n%s", want, out)
		}
	}
}

func TestFocusAndDetail(t *testing.T) {
	tab := newTab(fullCtx())
	tab.View(100, 30)
	tab.Update(key("down"))
	if tab.tables[secAVC].Cursor != 1 {
		t.Fatalf("avc cursor %d", tab.tables[secAVC].Cursor)
	}
	tab.Update(key("enter"))
	out := ansi.Strip(tab.View(100, 30))
	if !strings.Contains(out, "SELinux denial") || !strings.Contains(out, "permissive (logged only)") || !strings.Contains(out, "user_home_t") {
		t.Errorf("avc detail:\n%s", out)
	}
	tab.Update(key("esc"))
	tab.Update(key("f"))
	tab.Update(key("enter"))
	out = ansi.Strip(tab.View(60, 30))
	if !strings.Contains(out, "Failed login") || !strings.Contains(out, "port 52211") {
		t.Errorf("failed detail:\n%s", out)
	}
	tab.Update(key("w"))
	if tab.detail || tab.focus != secLogins {
		t.Fatal("focus key should close details")
	}
	tab.Update(key("enter"))
	if out := ansi.Strip(tab.View(100, 30)); !strings.Contains(out, "terminal") || !strings.Contains(out, "pts/2") {
		t.Errorf("login detail:\n%s", out)
	}
}

func TestDegraded(t *testing.T) {
	c := emptyCtx()
	s := security.Snapshot{SELinux: security.SELinux{Mode: security.ModeDisabled}, AVCErr: security.NeedsPriv,
		FailedErr: security.NeedsPriv, Firewall: security.Firewall{Err: security.NotAvailable}, LoginsErr: security.NotAvailable,
		AutoUpdates: security.AutoUpdates{TimerState: security.NotAvailable}}
	core.Put(c.Store, security.Key, s, errors.New("partial"))
	tab := newTab(c)
	out := ansi.Strip(tab.View(100, 30))
	for _, want := range []string{"Disabled", security.NeedsPriv, security.NotAvailable} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in\n%s", want, out)
		}
	}
	tab.Update(key("enter")) // nothing selected: no overlay
	if tab.detail {
		t.Error("detail opened on empty table")
	}
	checkSize(t, tab.View(100, 30), 100, 30)
}
