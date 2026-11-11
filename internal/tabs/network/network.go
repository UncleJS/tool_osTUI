// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 UncleJS

// Package network is the Network tab: interfaces with rates and sparklines,
// the online/DNS status and a filterable table of listening ports.
package network

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"

	netc "github.com/UncleJS/tool_osTUI/internal/collect/net"
	"github.com/UncleJS/tool_osTUI/internal/core"
	"github.com/UncleJS/tool_osTUI/internal/timefmt"
	"github.com/UncleJS/tool_osTUI/internal/ui"
)

type section int

const (
	secPorts section = iota
	secIfaces
)

const sparkW = 12

// Tab is the Network tab.
type Tab struct {
	ctx    *core.Ctx
	focus  section
	ifs    ui.Table
	ports  ui.Table
	filter textinput.Model

	ifNames  []string // aligned with ifs.Rows
	portKeys []string // aligned with ports.Rows
	selIf    string
	selPort  string
	ifAt     time.Time
	sockAt   time.Time
	dirty    bool
	snap     netc.Snapshot
	ifErr    error
	haveIf   bool
	socks    netc.Sockets
	sockErr  error
	haveSock bool
}

// NewTab creates the Network tab.
func NewTab(c *core.Ctx) core.Tab {
	ti := textinput.New()
	ti.Prompt = "/ "
	ti.Placeholder = "filter ports: proto, address, port, user or process"
	ti.CharLimit = 128
	return &Tab{
		ctx:    c,
		filter: ti,
		dirty:  true,
		ifs: ui.Table{Cols: []ui.Column{
			{Title: "IFACE", Width: 14},
			{Title: "KIND", Width: 4},
			{Title: "STATE", Width: 10},
			{Title: "RX/s", Width: 11, Right: true},
			{Title: "TX/s", Width: 11, Right: true},
			{Title: "HISTORY", Width: sparkW},
			{Title: "ADDRESSES", Width: 0},
		}},
		ports: ui.Table{Cols: []ui.Column{
			{Title: "PROTO", Width: 5},
			{Title: "ADDRESS", Width: 0},
			{Title: "PORT", Width: 6, Right: true},
			{Title: "USER", Width: 10},
			{Title: "PID", Width: 7, Right: true},
			{Title: "PROCESS", Width: 0},
		}},
	}
}

func (t *Tab) Title() string   { return "Network" }
func (t *Tab) Init() tea.Cmd   { return nil }
func (t *Tab) Capturing() bool { return t.filter.Focused() }

func (t *Tab) Help() []core.KeyHelp {
	return []core.KeyHelp{
		{Key: "i/o", Desc: "focus interfaces / ports"},
		{Key: "/", Desc: "filter ports"},
		{Key: "esc", Desc: "clear filter"},
	}
}

// Update handles keys (active tab only) and broadcast messages.
func (t *Tab) Update(msg tea.Msg) tea.Cmd {
	switch m := msg.(type) {
	case tea.KeyMsg:
		return t.key(m)
	case core.ThemeChangedMsg:
		t.dirty = true
	default:
		if t.filter.Focused() {
			var cmd tea.Cmd
			t.filter, cmd = t.filter.Update(msg)
			return cmd
		}
	}
	return nil
}

func (t *Tab) key(k tea.KeyMsg) tea.Cmd {
	if t.filter.Focused() {
		switch k.String() {
		case "enter":
			t.filter.Blur()
		case "esc":
			t.filter.Blur()
			t.filter.SetValue("")
		default:
			var cmd tea.Cmd
			t.filter, cmd = t.filter.Update(k)
			t.dirty = true
			t.sync()
			return cmd
		}
		t.dirty = true
		t.sync()
		return nil
	}
	t.sync()
	switch s := k.String(); s {
	case "i":
		t.focus = secIfaces
	case "o":
		t.focus = secPorts
	case "/":
		t.focus = secPorts
		t.dirty = true
		return t.filter.Focus()
	case "esc":
		if t.filter.Value() != "" {
			t.filter.SetValue("")
			t.dirty = true
		}
	default:
		if t.focus == secIfaces {
			if t.ifs.HandleKey(s) {
				if i := t.ifs.Selected(); i >= 0 {
					t.selIf = t.ifNames[i]
				}
			}
		} else if t.ports.HandleKey(s) {
			if i := t.ports.Selected(); i >= 0 {
				t.selPort = t.portKeys[i]
			}
		}
	}
	t.sync()
	return nil
}

// sync rebuilds rows when new data arrived or settings changed.
func (t *Tab) sync() {
	if it, ok := core.Get[netc.Snapshot](t.ctx.Store, netc.Key); ok && (t.dirty || !it.At.Equal(t.ifAt)) {
		t.snap, t.ifErr, t.ifAt, t.haveIf = it.Value, it.Err, it.At, true
		t.buildIfaces()
	}
	if it, ok := core.Get[netc.Sockets](t.ctx.Store, netc.SocketsKey); ok && (t.dirty || !it.At.Equal(t.sockAt)) {
		t.socks, t.sockErr, t.sockAt, t.haveSock = it.Value, it.Err, it.At, true
		t.buildPorts()
	}
	t.dirty = false
}

func (t *Tab) buildIfaces() {
	th := t.ctx.Theme
	rows := make([][]string, 0, len(t.snap.Ifaces))
	t.ifNames = t.ifNames[:0]
	for _, i := range t.snap.Ifaces {
		kind := "phys"
		name := th.S().Render(i.Name)
		if i.Virtual {
			kind, name = "virt", th.Dim(i.Name)
		}
		state := th.C(th.Ok).Render(i.State)
		switch i.State {
		case "no-carrier":
			state = th.C(th.Warn).Render(i.State)
		case "down":
			state = th.Dim(i.State)
		}
		addrs := append(append([]string(nil), i.V4...), i.V6...)
		info := strings.Join(addrs, " ")
		var extra []string
		if i.MTU > 0 {
			extra = append(extra, "mtu "+strconv.Itoa(i.MTU))
		}
		if i.MAC != "" {
			extra = append(extra, i.MAC)
		}
		if len(extra) > 0 {
			if info != "" {
				info += " "
			}
			info += th.Dim("· " + strings.Join(extra, " · "))
		}
		if info == "" {
			info = th.Dim("-")
		}
		rows = append(rows, []string{
			name, th.Dim(kind), state,
			th.C(th.Info).Render(ui.Rate(i.RxRate)), th.C(th.Accent).Render(ui.Rate(i.TxRate)),
			ui.Sparkline(th, netc.Sum(i.RxHist, i.TxHist), sparkW, 0, th.Info), info,
		})
		t.ifNames = append(t.ifNames, i.Name)
	}
	t.ifs.SetRows(rows)
	restore(&t.ifs, t.ifNames, &t.selIf)
}

func portKey(s netc.Socket) string { return s.Proto + "|" + s.Addr + "|" + strconv.Itoa(s.Port) }

func (t *Tab) buildPorts() {
	q := strings.ToLower(strings.TrimSpace(t.filter.Value()))
	rows := make([][]string, 0, len(t.socks.List))
	t.portKeys = t.portKeys[:0]
	th := t.ctx.Theme
	for _, s := range t.socks.List {
		pid := "-"
		if s.PID > 0 {
			pid = strconv.Itoa(s.PID)
		}
		port := strconv.Itoa(s.Port)
		if q != "" && !strings.Contains(strings.ToLower(strings.Join([]string{s.Proto, s.Addr, port, s.User, pid, s.Process}, " ")), q) {
			continue
		}
		proc := th.S().Render(s.Process)
		if s.PID == 0 {
			proc = th.Dim(s.Process)
		}
		rows = append(rows, []string{s.Proto, s.Addr, th.C(th.Accent).Render(port), s.User, pid, proc})
		t.portKeys = append(t.portKeys, portKey(s))
	}
	t.ports.SetRows(rows)
	restore(&t.ports, t.portKeys, &t.selPort)
}

// restore keeps the cursor on the remembered key across refreshes.
func restore(tb *ui.Table, keys []string, sel *string) {
	for i, k := range keys {
		if k == *sel {
			tb.Cursor = i
			return
		}
	}
	if i := tb.Selected(); i >= 0 {
		*sel = keys[i]
	}
}

// View renders exactly w×h.
func (t *Tab) View(w, h int) string {
	t.sync()
	th := t.ctx.Theme
	if !t.haveIf && !t.haveSock {
		return ui.FitBlock(th.Dim(" sampling network…"), w, h)
	}

	var parts []string
	add := func(s string) { parts = append(parts, s) }
	// Fixed lines: interfaces title, status, ports title (+ filter input).
	fixed := 3
	if t.filter.Focused() {
		fixed++
	}
	avail := max(0, h-fixed)
	ifH := min(len(t.snap.Ifaces)+1, max(2, avail/2))
	ifH = min(ifH, avail)
	portsH := max(0, avail-ifH)

	add(t.sectionTitle(secIfaces, w, fmt.Sprintf("Interfaces (%d)", len(t.snap.Ifaces)),
		th.C(th.Info).Render("↓ "+ui.Rate(t.snap.RxRate))+" "+th.C(th.Accent).Render("↑ "+ui.Rate(t.snap.TxRate))+th.Dim(" physical total"), t.ifErr))
	if ifH > 0 {
		t.ifs.FocusKey = focusKeyIf(t.focus != secIfaces, "i")
		add(t.ifs.View(th, w, ifH))
	}
	add(ui.PadRight(" "+t.statusLine(), w))
	extra := th.Dim("owners of other users' sockets need root")
	if t.haveSock {
		extra = th.Dim(fmt.Sprintf("%d/%d owners visible", t.socks.Resolved, len(t.socks.List)))
	}
	if v := t.filter.Value(); v != "" && !t.filter.Focused() {
		extra += th.Dim(" · filter ") + th.C(th.Warn).Render(v) + th.Dim(fmt.Sprintf(" (%d)", len(t.ports.Rows)))
	}
	add(t.sectionTitle(secPorts, w, fmt.Sprintf("Listening ports (%d)", len(t.socks.List)), extra, t.sockErr))
	if t.filter.Focused() {
		t.filter.Width = max(1, w-4)
		add(ui.PadRight(" "+t.filter.View(), w))
	}
	if portsH > 0 {
		t.ports.FocusKey = focusKeyIf(t.focus != secPorts, "o")
		add(t.ports.View(th, w, portsH))
	}
	return ui.FitBlock(strings.Join(parts, "\n"), w, h)
}

func (t *Tab) sectionTitle(s section, w int, title, extra string, err error) string {
	th := t.ctx.Theme
	mark := th.Dim("  ")
	ttl := th.Dim(title)
	if t.focus == s {
		mark = th.C(th.Accent).Render("▸ ")
		ttl = th.Bold(title)
	}
	line := " " + mark + ttl
	if extra != "" {
		line += th.Dim(" · ") + extra
	}
	if err != nil {
		line += th.Dim(" · ") + th.C(th.Crit).Render(err.Error())
	}
	return ui.PadRight(line, w)
}

func (t *Tab) statusLine() string {
	th := t.ctx.Theme
	it, ok := core.Get[netc.Online](t.ctx.Store, netc.OnlineKey)
	line := netc.StatusLine(th, it.Value, ok)
	if !ok {
		return line
	}
	o := it.Value
	sep := th.Dim(" · ")
	if o.DNSOK {
		line += th.Dim(" (" + o.Host + ")")
	} else if o.DNSError != "" {
		line += sep + th.C(th.Crit).Render(o.DNSError)
	}
	switch {
	case o.Iface != "" && o.Gateway != "":
		line += sep + th.Dim("default via ") + th.S().Render(o.Gateway) + th.Dim(" dev ") + th.S().Render(o.Iface)
	case o.Iface != "":
		line += sep + th.Dim("default dev ") + th.S().Render(o.Iface)
	}
	var fam []string
	if o.Route4 {
		fam = append(fam, "IPv4")
	}
	if o.Route6 {
		fam = append(fam, "IPv6")
	}
	if len(fam) > 0 {
		line += sep + th.Dim(strings.Join(fam, "+"))
	}
	if t.snap.PrimaryIP != "" {
		line += sep + th.Dim("ip ") + th.S().Render(t.snap.PrimaryIP)
	}
	return line + sep + th.Dim("checked "+timefmt.Local(o.Checked))
}

// focusKeyIf returns k for an unfocused table (a mouse click focuses it
// first) and "" for the focused one.
func focusKeyIf(unfocused bool, k string) string {
	if unfocused {
		return k
	}
	return ""
}
