// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 UncleJS

package journal

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"

	"github.com/UncleJS/tool_osTUI/internal/core"
	"github.com/UncleJS/tool_osTUI/internal/execx"
	"github.com/UncleJS/tool_osTUI/internal/state"
	"github.com/UncleJS/tool_osTUI/internal/ui"
)

func fixture(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestParseFixture(t *testing.T) {
	entries, skipped := Parse(fixture(t, "entries.json"))
	if skipped != 0 || len(entries) != 8 {
		t.Fatalf("got %d entries, %d skipped", len(entries), skipped)
	}
	k := entries[0]
	if k.Priority != 4 || k.Identifier != "kernel" || k.Unit != "" || k.PID != 0 || k.Hostname != "fedora" {
		t.Errorf("kernel entry: %+v", k)
	}
	if !k.Time.Equal(time.UnixMicro(1794420875785922)) {
		t.Errorf("time %v", k.Time)
	}
	if !strings.HasPrefix(k.Cursor, "s=") || k.Fields["_TRANSPORT"] != "kernel" {
		t.Errorf("cursor/fields: %q %q", k.Cursor, k.Fields["_TRANSPORT"])
	}

	// Audit records carry no PRIORITY: default to info.
	if a := entries[1]; a.Priority != DefaultPriority || a.Identifier != "audit" || a.PID != 2575658 {
		t.Errorf("audit entry: %+v", a)
	}

	// MESSAGE as a byte array (container output with CRLF).
	b := entries[2]
	if b.Message != "Server listening on :: port 22." {
		t.Errorf("byte-array message: %q", b.Message)
	}
	if b.Unit != "prod_pegxit_forgejo.service" || b.Identifier != "prod_pegxit_forgejo" {
		t.Errorf("user unit should win over user@1000.service: %+v", b)
	}

	// Very long line survives intact.
	if l := entries[3]; len(l.Message) < 1500 || !strings.HasPrefix(l.Message, `{"filename"`) {
		t.Errorf("long message len %d", len(l.Message))
	}
	if e := entries[4]; e.Priority != 3 || strings.HasSuffix(e.Message, "\n") {
		t.Errorf("err entry: %d %q", e.Priority, e.Message)
	}
	if entries[5].Priority != 2 || entries[6].Priority != 7 || entries[7].Priority != 5 {
		t.Errorf("priorities %d %d %d", entries[5].Priority, entries[6].Priority, entries[7].Priority)
	}
	names := entries[0].FieldNames()
	for i := 1; i < len(names); i++ {
		if names[i-1] > names[i] {
			t.Fatal("field names not sorted")
		}
	}
}

func TestParseAwkward(t *testing.T) {
	in := strings.Join([]string{
		`-- No entries --`,
		`{"MESSAGE":[104,105,255],"_COMM":"bin","PRIORITY":"9","_PID":"x"}`,
		`{"MESSAGE":null,"SYSLOG_IDENTIFIER":"big"}`,
		`{"MESSAGE":["one","two"],"_SYSTEMD_UNIT":"a.service"}`,
		`{broken`,
		``,
	}, "\n")
	entries, skipped := Parse([]byte(in))
	if skipped != 2 || len(entries) != 3 {
		t.Fatalf("got %d entries, %d skipped", len(entries), skipped)
	}
	if e := entries[0]; e.Message != "hi\uFFFD" || e.Identifier != "bin" || e.Priority != DefaultPriority || e.PID != 0 {
		t.Errorf("invalid utf-8 / fallback: %+v", e)
	}
	if e := entries[1]; e.Message != "(omitted)" {
		t.Errorf("null message: %q", e.Message)
	}
	if e := entries[2]; e.Message != "one\ntwo" || e.Source() != "a.service" {
		t.Errorf("multi-valued: %+v", e)
	}
}

func TestArgs(t *testing.T) {
	cases := []struct {
		q    Query
		want string
	}{
		{Query{}, "-o json --all --no-pager -n 2000 --since=-15m"},
		{Query{Levels: UpTo(3), Since: Last1h, Limit: 50}, "-o json --all --no-pager -n 50 -p 3 --since=-1h"},
		{Query{Scope: User, Unit: "foo.service", Since: ThisBoot}, "-o json --all --no-pager --user -n 2000 --user-unit=foo.service -b"},
		{Query{Unit: "sshd.service", Since: AllTime, Levels: Levels(1<<0 | 1<<6)}, "-o json --all --no-pager -n 2000 -p 6 --unit=sshd.service --user-unit=sshd.service"},
		{Query{Since: Last24h, AfterCursor: "s=1;i=2", Grep: "x"}, "-o json --all --no-pager -n 2000 --after-cursor=s=1;i=2"},
	}
	for _, c := range cases {
		if got := strings.Join(c.q.Args(), " "); got != c.want {
			t.Errorf("%+v:\n got %s\nwant %s", c.q, got, c.want)
		}
	}
	a := Query{Levels: Levels(1<<1 | 1<<4), Grep: "a"}
	b := Query{Levels: UpTo(4), AfterCursor: "c"}
	if a.ServerKey() != b.ServerKey() {
		t.Error("level subsets with the same max should share a server key")
	}
	if a.ServerKey() == (Query{Levels: UpTo(5)}).ServerKey() {
		t.Error("different max level must change the server key")
	}
}

func TestLevels(t *testing.T) {
	if UpTo(3) != 0b1111 || UpTo(7) != AllLevels || Levels(0).Max() != 7 {
		t.Fatal("UpTo/Max")
	}
	l := UpTo(4).Toggle(2)
	if l.Has(2) || !l.Has(4) || l.Max() != 4 || l.Contiguous() {
		t.Fatalf("toggle: %08b", l)
	}
	for _, c := range []struct {
		l    Levels
		want string
	}{{AllLevels, "all"}, {0, "all"}, {UpTo(3), "≤err"}, {UpTo(4), "≤warn"}, {Levels(1<<0 | 1<<6), "emerg,info"}} {
		if c.l.String() != c.want {
			t.Errorf("%08b: %q want %q", c.l, c.l.String(), c.want)
		}
	}
	if Last15m.Next() != Last1h || AllTime.Next() != Last15m || ThisBoot.String() != "this boot" {
		t.Error("range cycle")
	}
}

func TestFilter(t *testing.T) {
	entries, _ := Parse(fixture(t, "entries.json"))
	q := Query{Levels: Levels(1<<2 | 1<<3)}
	got := q.Filter(entries)
	if len(got) != 2 || got[0].Priority != 3 || got[1].Priority != 2 {
		t.Fatalf("levels 2,3: %d", len(got))
	}
	// Grep is case-insensitive and also looks at identifier and unit.
	for _, c := range []struct {
		grep string
		n    int
	}{{"ACCESS DENIED", 1}, {"forgejo", 1}, {"vscode-3847792.scope", 1}, {"kernel", 2}, {"zzz-none", 0}} {
		if n := len((Query{Grep: c.grep}).Filter(entries)); n != c.n {
			t.Errorf("grep %q: %d want %d", c.grep, n, c.n)
		}
	}
	if !(Query{Grep: "SERVER LISTENING"}).Match(entries[2]) {
		t.Error("byte-array message should be searchable")
	}
}

const hint = "Hint: You are currently not seeing messages from other users and the system.\n" +
	"      Users in groups 'adm', 'systemd-journal', 'wheel' can see all messages.\n" +
	"      Pass -q to turn off this notice.\n"

func TestFetchAndPermissions(t *testing.T) {
	q := Query{Levels: UpTo(3), Since: Last24h}
	cmd := "journalctl " + strings.Join(q.Args(), " ")
	f := execx.NewFake()
	f.Results[cmd] = execx.Result{Stdout: fixture(t, "entries.json"), Stderr: []byte(hint)}
	got, warn, err := Fetch(context.Background(), f, q)
	if err != nil || warn != NotePartial {
		t.Fatalf("err %v warn %q", err, warn)
	}
	if n := len(q.Filter(got)); n != 2 { // err + crit; the fake ignores -p, Filter applies it
		t.Fatalf("got %d", n)
	}

	f.Results[cmd] = execx.Result{Stderr: []byte("No journal files were opened due to insufficient permissions.\n"), ExitCode: 1}
	got, warn, err = Fetch(context.Background(), f, q)
	if err != nil || warn != NoteDenied || len(got) != 0 {
		t.Fatalf("denied: %v %q %d", err, warn, len(got))
	}

	f.Results[cmd] = execx.Result{Stderr: []byte("Failed to parse timestamp: bogus\n"), ExitCode: 1}
	if _, _, err = Fetch(context.Background(), f, q); err == nil || !strings.Contains(err.Error(), "bogus") {
		t.Fatalf("want exit error, got %v", err)
	}
	if _, _, err = Fetch(context.Background(), execx.NewFake(), q); !errors.Is(err, execx.ErrNotInstalled) {
		t.Fatalf("want not installed, got %v", err)
	}
}

func summaryFake(t *testing.T, stderr string) *execx.Fake {
	f := execx.NewFake()
	f.Results["journalctl "+strings.Join(summaryPrioArgs, " ")] = execx.Result{Stdout: fixture(t, "summary_prio.txt"), Stderr: []byte(stderr)}
	f.Results["journalctl "+strings.Join(summaryIdentArgs, " ")] = execx.Result{Stdout: fixture(t, "summary_ident.txt"), Stderr: []byte(stderr)}
	return f
}

func TestSummarize(t *testing.T) {
	s, err := Summarize(context.Background(), summaryFake(t, ""))
	if err != nil {
		t.Fatal(err)
	}
	if s.Errors != 74 || s.Warnings != 4 || s.Capped || s.Note != "" {
		t.Fatalf("summary %+v", s)
	}
	want := []Offender{{"dev_pegxit_idp_worker", 24}, {"bookmark-db", 20}, {"dev_pegxit_oauth2_proxy", 12}}
	if len(s.Top) != 3 {
		t.Fatalf("top %+v", s.Top)
	}
	for i := range want {
		if s.Top[i] != want[i] {
			t.Errorf("top[%d] = %+v want %+v", i, s.Top[i], want[i])
		}
	}
	s, err = Summarize(context.Background(), summaryFake(t, hint))
	if err != nil || s.Note != NotePartial {
		t.Fatalf("note: %v %q", err, s.Note)
	}
	if e, w, n := CountPriorities([]byte("0\n2\n3\n4\n4\n6\nx\n")); e != 3 || w != 2 || n != 6 {
		t.Errorf("count: %d %d %d", e, w, n)
	}
}

func testCtx(r execx.Runner) *core.Ctx {
	th := ui.Dark()
	cfg := state.Defaults()
	return &core.Ctx{Store: core.NewStore(), Theme: &th, Config: &cfg, Run: r}
}

func TestDashTile(t *testing.T) {
	c := testCtx(execx.NewFake())
	tile := DashTile(c)
	if tile.Title != "Journal 24h" {
		t.Fatal(tile.Title)
	}
	if !strings.Contains(tile.Body(26, 4), "reading journal") {
		t.Error("expected loading text")
	}
	core.Put(c.Store, SummaryKey, Summary{Errors: 36274, Warnings: 2451, Note: NotePartial,
		Top: []Offender{{"bookmark-db", 6615}, {"dev_pegxit_idp_worker", 5598}, {"kernel", 9}}}, nil)
	out := tile.Body(26, 4)
	lines := strings.Split(out, "\n")
	if len(lines) != 4 {
		t.Fatalf("lines %d: %q", len(lines), out)
	}
	for i, l := range lines {
		if ansi.StringWidth(l) > 26 {
			t.Errorf("line %d too wide: %d", i, ansi.StringWidth(l))
		}
	}
	plain := ansi.Strip(out)
	for _, want := range []string{"36274 err", "2451 warn", "bookmark-db", "6615", "⚠ only your own"} {
		if !strings.Contains(plain, want) {
			t.Errorf("missing %q in %q", want, plain)
		}
	}

	c2 := testCtx(execx.NewFake())
	core.Put(c2.Store, SummaryKey, Summary{}, errors.New("journalctl: not installed"))
	if !strings.Contains(ansi.Strip(DashTile(c2).Body(30, 4)), "not installed") {
		t.Error("expected error text")
	}
}

func TestSummaryModule(t *testing.T) {
	c := testCtx(summaryFake(t, ""))
	m := NewSummaryModule(c)
	msg := m.Init()()
	m.Update(msg)
	it, ok := core.Get[Summary](c.Store, SummaryKey)
	if !ok || it.Err != nil || it.Value.Errors != 74 {
		t.Fatalf("store: %+v %v", it, ok)
	}
}

func TestTopIdentifiersCountsEmptyLines(t *testing.T) {
	top, n := TopIdentifiers([]byte("sshd\n\nsshd\n\n\n"), 3)
	if n != 5 || len(top) != 1 || top[0].Count != 2 {
		t.Fatalf("n=%d top=%+v", n, top)
	}
}
