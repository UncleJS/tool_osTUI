// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 UncleJS

package network

import (
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"

	netc "github.com/UncleJS/tool_osTUI/internal/collect/net"
	"github.com/UncleJS/tool_osTUI/internal/core"
	"github.com/UncleJS/tool_osTUI/internal/state"
	"github.com/UncleJS/tool_osTUI/internal/ui"
)

func testCtx() *core.Ctx {
	th := ui.Dark()
	cfg := state.Defaults()
	return &core.Ctx{Store: core.NewStore(), Theme: &th, Config: &cfg}
}

func fill(c *core.Ctx) {
	core.Put(c.Store, netc.Key, netc.Snapshot{
		Ifaces: []netc.Iface{
			{Name: "wlp0s20f3", State: "up", MTU: 1500, MAC: "aa:bb:cc:dd:ee:ff", V4: []string{"192.168.1.10/24"}, V6: []string{"fe80::2/64"},
				RxRate: 1 << 20, TxRate: 4096, RxHist: []float64{1, 2, 3}, TxHist: []float64{0, 1, 0}},
			{Name: "lo", State: "up", MTU: 65536, Virtual: true, V4: []string{"127.0.0.1/8"}},
			{Name: "veth1234", State: "no-carrier", Virtual: true},
			{Name: "podman0", State: "down", Virtual: true},
		},
		RxRate: 1 << 20, TxRate: 4096, Primary: "wlp0s20f3", PrimaryIP: "192.168.1.10",
	}, nil)
	core.Put(c.Store, netc.SocketsKey, sockets(), nil)
	core.Put(c.Store, netc.OnlineKey, netc.Online{Status: netc.StatusOnline, Route4: true, Iface: "wlp0s20f3", Gateway: "192.168.1.1",
		Host: netc.DefaultHost, DNSOK: true, Latency: 21 * time.Millisecond, Checked: time.Now()}, nil)
}

func sockets() netc.Sockets {
	return netc.Sockets{List: []netc.Socket{
		{Proto: "tcp", Addr: "*", Port: 22, User: "root", Process: "-"},
		{Proto: "tcp", Addr: "127.0.0.53", Port: 53, User: "systemd-resolve", Process: "-"},
		{Proto: "tcp6", Addr: "::1", Port: 631, User: "jacos", PID: 1000, Process: "cupsd"},
		{Proto: "udp", Addr: "*", Port: 5353, User: "avahi", Process: "-"},
	}, Resolved: 1}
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

func runes(s string) tea.KeyMsg { return tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(s)} }

func TestViewExactSize(t *testing.T) {
	c := testCtx()
	tab := NewTab(c).(*Tab)
	sizes := [][2]int{{80, 24}, {120, 40}, {40, 8}, {200, 60}, {10, 3}, {60, 4}}
	for _, sz := range sizes {
		checkSize(t, tab.View(sz[0], sz[1]), sz[0], sz[1])
	}
	fill(c)
	for _, sz := range sizes {
		checkSize(t, tab.View(sz[0], sz[1]), sz[0], sz[1])
	}
	out := ansi.Strip(tab.View(140, 30))
	for _, want := range []string{"Interfaces (4)", "wlp0s20f3", "phys", "virt", "no-carrier", "192.168.1.10/24 fe80::2/64",
		"mtu 1500", "1.0 MiB/s", "● online", "default via 192.168.1.1 dev wlp0s20f3", "Listening ports (4)", "1/4 owners visible",
		"cupsd", "5353", "127.0.0.53"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in\n%s", want, out)
		}
	}
	tab.Update(runes("/"))
	if !tab.Capturing() {
		t.Fatal("filter should capture")
	}
	for _, sz := range sizes {
		checkSize(t, tab.View(sz[0], sz[1]), sz[0], sz[1])
	}
}

func TestFilterFocusAndSelection(t *testing.T) {
	c := testCtx()
	fill(c)
	tab := NewTab(c).(*Tab)
	tab.View(100, 30)
	tab.Update(tea.KeyMsg{Type: tea.KeyDown})
	if tab.selPort != "tcp|127.0.0.53|53" {
		t.Fatalf("selected %q", tab.selPort)
	}
	// Refresh with a new socket on a lower port: the cursor follows port 53.
	time.Sleep(time.Millisecond)
	s := sockets()
	s.List = append([]netc.Socket{{Proto: "tcp", Addr: "*", Port: 7, Process: "-"}}, s.List...)
	core.Put(c.Store, netc.SocketsKey, s, nil)
	tab.View(100, 30)
	if tab.ports.Cursor != 2 {
		t.Fatalf("cursor %d", tab.ports.Cursor)
	}

	tab.Update(runes("/"))
	for _, r := range "cups" {
		tab.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}})
	}
	tab.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if tab.Capturing() || len(tab.ports.Rows) != 1 {
		t.Fatalf("filter rows %d", len(tab.ports.Rows))
	}
	if out := ansi.Strip(tab.View(100, 30)); !strings.Contains(out, "filter cups (1)") {
		t.Fatalf("filter header:\n%s", out)
	}
	tab.Update(tea.KeyMsg{Type: tea.KeyEsc})
	if len(tab.ports.Rows) != 5 {
		t.Fatal("esc clears filter")
	}

	// i focuses interfaces: navigation moves that table only.
	before := tab.ports.Cursor
	tab.Update(runes("i"))
	tab.Update(tea.KeyMsg{Type: tea.KeyDown})
	if tab.selIf != "lo" || tab.ports.Cursor != before {
		t.Fatalf("iface sel %q ports cursor %d", tab.selIf, tab.ports.Cursor)
	}
	tab.Update(runes("o"))
	if tab.focus != secPorts {
		t.Fatal("o focuses ports")
	}
}

func TestOfflineStatus(t *testing.T) {
	c := testCtx()
	fill(c)
	core.Put(c.Store, netc.OnlineKey, netc.Online{Status: netc.StatusDNS, Route4: true, DNSError: "i/o timeout", Checked: time.Now()}, nil)
	out := ansi.Strip(NewTab(c).View(120, 30))
	if !strings.Contains(out, "● DNS failing · i/o timeout") {
		t.Fatalf("status:\n%s", out)
	}
}
