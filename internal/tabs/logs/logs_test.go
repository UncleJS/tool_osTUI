// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 UncleJS

package logs

import (
	"os"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"

	"github.com/UncleJS/tool_osTUI/internal/collect/journal"
	"github.com/UncleJS/tool_osTUI/internal/core"
	"github.com/UncleJS/tool_osTUI/internal/execx"
	"github.com/UncleJS/tool_osTUI/internal/state"
	"github.com/UncleJS/tool_osTUI/internal/ui"
)

const hint = "Hint: You are currently not seeing messages from other users and the system.\n"

func fixture(t *testing.T) []byte {
	t.Helper()
	b, err := os.ReadFile("../../collect/journal/testdata/entries.json")
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func cmdline(q journal.Query) string { return "journalctl " + strings.Join(q.Args(), " ") }

func newTab(t *testing.T) (*Tab, *execx.Fake) {
	t.Helper()
	th := ui.Dark()
	cfg := state.Defaults()
	f := execx.NewFake()
	c := &core.Ctx{Store: core.NewStore(), Theme: &th, Config: &cfg, Run: f}
	tab := NewTab(c).(*Tab)
	f.Results[cmdline(tab.q)] = execx.Result{Stdout: fixture(t), Stderr: []byte(hint)}
	return tab, f
}

// run executes a query Cmd returned by the tab and feeds its result back.
func run(t *testing.T, tab *Tab, cmd tea.Cmd) {
	t.Helper()
	if cmd == nil {
		t.Fatal("expected a query command")
	}
	msg, ok := cmd().(resultMsg)
	if !ok {
		t.Fatal("expected a resultMsg")
	}
	tab.Update(msg)
}

func key(s string) tea.KeyMsg {
	switch s {
	case "enter":
		return tea.KeyMsg{Type: tea.KeyEnter}
	case "esc":
		return tea.KeyMsg{Type: tea.KeyEsc}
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

func TestViewExactSize(t *testing.T) {
	tab, _ := newTab(t)
	sizes := [][2]int{{80, 24}, {120, 40}, {200, 60}, {40, 6}, {41, 3}, {1, 1}}
	for _, sz := range sizes {
		checkSize(t, tab.View(sz[0], sz[1]), sz[0], sz[1]) // empty, before loading
	}
	run(t, tab, tab.runQuery())
	modes := []func(){
		func() {},
		func() { tab.Update(key("L")) },
		func() { tab.Update(key("esc")); tab.Update(key("/")) },
		func() { tab.Update(key("esc")); tab.cur = 3; tab.Update(key("enter")) },
	}
	for i, m := range modes {
		m()
		for _, sz := range sizes {
			checkSize(t, tab.View(sz[0], sz[1]), sz[0], sz[1])
		}
		if i == 3 && tab.mode != modeDetail {
			t.Fatal("expected detail mode")
		}
	}
}

func TestLoadAndRender(t *testing.T) {
	tab, f := newTab(t)
	if cmd := tab.Init(); cmd != nil {
		t.Fatal("Init must not tick before the tab is opened")
	}
	// Not visible yet: a tick must not query.
	if cmd := tab.maybeRun(); cmd != nil {
		t.Fatal("queried while not visible")
	}
	tab.View(120, 30)
	run(t, tab, tab.maybeRun())
	if len(f.Calls) != 1 || f.Calls[0] != "journalctl -o json --all --no-pager -n 2000 --since=-1h" {
		t.Fatalf("calls %q", f.Calls)
	}
	if len(tab.rows) != 8 || tab.cur != 7 {
		t.Fatalf("rows %d cur %d", len(tab.rows), tab.cur)
	}
	out := ansi.Strip(tab.View(160, 30))
	for _, want := range []string{"scope system", "since 1h", "follow off", "8 entries", "only your own messages", "warn", "kernel", "Server listening on :: port 22.", "AUDIT1112"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q", want)
		}
	}
	if strings.Contains(out, "\r") {
		t.Error("control characters leaked")
	}
	if strings.Contains(ansi.Strip(tab.View(160, 30)), "loading") {
		t.Error("still loading")
	}
}

func TestFilterKeys(t *testing.T) {
	tab, f := newTab(t)
	tab.View(120, 30)
	run(t, tab, tab.runQuery())

	// p: ≤err needs a new query with -p 3.
	q := tab.q
	q.Levels = journal.UpTo(3)
	f.Results[cmdline(q)] = execx.Result{Stdout: fixture(t)}
	run(t, tab, tab.Update(key("p")))
	if got := f.Calls[len(f.Calls)-1]; !strings.Contains(got, " -p 3") {
		t.Fatalf("preset query %q", got)
	}
	if len(tab.rows) != 2 { // fake ignores -p; the client filter keeps err+crit
		t.Fatalf("≤err rows %d", len(tab.rows))
	}

	// Level picker: turning off 2 keeps the max at 3, so no new query.
	tab.Update(key("L"))
	if !tab.Capturing() {
		t.Fatal("picker should capture keys")
	}
	tab.Update(key("2"))
	calls := len(f.Calls)
	if cmd := tab.Update(key("enter")); cmd != nil {
		t.Fatal("lowering within the fetched range should not re-query")
	}
	if tab.Capturing() || len(f.Calls) != calls || len(tab.rows) != 1 || tab.q.Levels.String() != "emerg,alert,err" {
		t.Fatalf("after picker: rows %d levels %s", len(tab.rows), tab.q.Levels)
	}
	// The last level cannot be switched off.
	tab.Update(key("L"))
	for _, k := range []string{"0", "1", "3"} {
		tab.Update(key(k))
	}
	if tab.pending != journal.Levels(1<<3) {
		t.Fatalf("pending %08b", tab.pending)
	}
	tab.Update(key("esc"))
	if tab.q.Levels.String() != "emerg,alert,err" {
		t.Fatal("esc should cancel the picker")
	}

	// Search is client-side: no query, case-insensitive.
	tab.Update(key("+")) // ≤warn
	q = tab.q
	f.Results[cmdline(q)] = execx.Result{Stdout: fixture(t)}
	run(t, tab, tab.runQuery())
	tab.Update(key("/"))
	if !tab.Capturing() {
		t.Fatal("search input should capture keys")
	}
	for _, r := range "SELINUX" {
		tab.Update(key(string(r)))
	}
	calls = len(f.Calls)
	if cmd := tab.Update(key("enter")); cmd != nil {
		t.Fatal("search should not re-query")
	}
	if tab.q.Grep != "SELINUX" || len(tab.rows) != 1 || len(f.Calls) != calls {
		t.Fatalf("search rows %d grep %q", len(tab.rows), tab.q.Grep)
	}
	tab.Update(key("/"))
	tab.Update(key("x"))
	tab.Update(key("esc"))
	if tab.q.Grep != "SELINUX" {
		t.Fatal("esc should keep the old search")
	}
	if strings.Count(ansi.Strip(tab.View(120, 30)), `"SELINUX"`) != 1 {
		t.Error("search not shown in the filter bar")
	}

	// Unit, scope and time range are server-side.
	tab.Update(key("U"))
	for _, r := range "sshd.service" {
		tab.Update(key(string(r)))
	}
	if cmd := tab.Update(key("enter")); cmd == nil || tab.q.Unit != "sshd.service" {
		t.Fatal("unit should re-query")
	}
	if tab.Update(key("s")) == nil || tab.q.Scope != journal.User {
		t.Fatal("scope")
	}
	if args := strings.Join(tab.q.Args(), " "); !strings.Contains(args, "--user ") || !strings.Contains(args, "--user-unit=sshd.service") {
		t.Fatalf("args %v", tab.q.Args())
	}
	if tab.Update(key("T")) == nil || tab.q.Since != journal.Last24h {
		t.Fatal("time range")
	}
	if tab.Update(key("x")) == nil || tab.q.Unit != "" || tab.q.Grep != "" {
		t.Fatal("clear")
	}
	if tab.Update(key("R")) == nil {
		t.Fatal("R should re-run")
	}
}

func TestStaleResultsDropped(t *testing.T) {
	tab, _ := newTab(t)
	tab.View(80, 20)
	old := tab.runQuery()
	run(t, tab, tab.runQuery())
	n := len(tab.rows)
	tab.raw, tab.rows = nil, nil
	run(t, tab, old)
	if len(tab.rows) != 0 {
		t.Fatalf("stale result applied (%d rows, had %d)", len(tab.rows), n)
	}
}

func TestFollow(t *testing.T) {
	tab, f := newTab(t)
	tab.View(120, 30)
	run(t, tab, tab.runQuery())
	if tab.ensureTick() != nil {
		t.Fatal("no ticking needed when loaded and not following")
	}
	cmd := tab.Update(key("f"))
	if !tab.follow || cmd == nil {
		t.Fatal("follow should poll and tick")
	}
	last := tab.raw[len(tab.raw)-1].Cursor
	q := tab.q
	q.AfterCursor = last
	newLine := `{"__REALTIME_TIMESTAMP":"1794420999000000","PRIORITY":"3","SYSLOG_IDENTIFIER":"newbie","MESSAGE":"fresh error","__CURSOR":"s=new"}` + "\n"
	f.Results[cmdline(q)] = execx.Result{Stdout: []byte(newLine)}
	tab.polling = false
	run(t, tab, tab.poll())
	if len(tab.rows) != 9 || tab.cur != 8 || tab.raw[8].Identifier != "newbie" {
		t.Fatalf("follow append: rows %d cur %d", len(tab.rows), tab.cur)
	}
	if !strings.Contains(f.Calls[len(f.Calls)-1], "--after-cursor="+last) {
		t.Fatalf("poll args %q", f.Calls[len(f.Calls)-1])
	}
	// Not at the bottom: the cursor stays on its entry.
	tab.cur = 2
	q.AfterCursor = "s=new"
	f.Results[cmdline(q)] = execx.Result{Stdout: []byte(strings.Replace(newLine, "s=new", "s=newer", 1))}
	run(t, tab, tab.poll())
	if len(tab.rows) != 10 || tab.cur != 2 {
		t.Fatalf("rows %d cur %d", len(tab.rows), tab.cur)
	}
	// Hidden tab: no polling.
	tab.lastView = tab.lastView.Add(-visibleFor * 2)
	tab.lastPoll = tab.lastPoll.Add(-followEvery * 2)
	if tab.maybeRun() != nil {
		t.Fatal("polled while hidden")
	}
	if tab.Update(core.RefreshMsg{}) != nil {
		t.Fatal("refreshed while hidden")
	}
	// The tick stops while hidden, even with follow on…
	tab.ticking = true
	if tab.Update(tickMsg{tab: tab}) != nil || tab.ticking {
		t.Fatal("tick kept running while hidden")
	}
	if tab.ensureTick() != nil {
		t.Fatal("tick restarted while hidden")
	}
	// …and restarts when the tab is activated again.
	if tab.Activated() == nil || !tab.ticking {
		t.Fatal("activation should restart the follow tick")
	}
}

func TestTickOnlyWhileActive(t *testing.T) {
	tab, f := newTab(t)
	if tab.Init() != nil || tab.ticking {
		t.Fatal("ticking before the tab was opened")
	}
	if tab.Update(tickMsg{tab: tab}) != nil || len(f.Calls) != 0 {
		t.Fatal("stray tick did work while hidden")
	}
	if tab.Activated() == nil || !tab.ticking || !tab.loading {
		t.Fatal("activation should query and tick")
	}
}

var _ core.Activatable = (*Tab)(nil)

func TestDetailView(t *testing.T) {
	tab, _ := newTab(t)
	tab.View(100, 30)
	run(t, tab, tab.runQuery())
	tab.cur = 2
	tab.Update(key("enter"))
	out := ansi.Strip(tab.View(100, 30))
	for _, want := range []string{"MESSAGE", "Server listening on :: port 22.", "FIELDS", "CONTAINER_NAME", "prod_pegxit_forgejo"} {
		if !strings.Contains(out, want) {
			t.Errorf("detail missing %q", want)
		}
	}
	if tab.Capturing() {
		t.Error("detail view should not capture global keys")
	}
	tab.Update(key("j"))
	tab.Update(key("G"))
	if out := ansi.Strip(tab.View(100, 30)); !strings.Contains(out, "__SEQNUM_ID") || !strings.Contains(out, "100%") {
		t.Errorf("G should scroll to the last field:\n%s", out)
	}
	tab.Update(key("esc"))
	if tab.mode != modeList {
		t.Fatal("esc should close details")
	}
	if len(tab.Help()) < 10 {
		t.Error("list help too short")
	}
}

func TestClean(t *testing.T) {
	if got := clean("a\x1b[31mred\x1b[0m\tb\r\nc", 0); got != "ared b ↵ c" {
		t.Fatalf("clean %q", got)
	}
	if got := clean("ééé", 3); got != "é" {
		t.Fatalf("rune cut %q", got)
	}
	if got := cleanMulti("x\ty\n\x07z"); got != "x    y\nz" {
		t.Fatalf("cleanMulti %q", got)
	}
}
