// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 UncleJS

package proc

import (
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"

	"github.com/UncleJS/tool_osTUI/internal/core"
	"github.com/UncleJS/tool_osTUI/internal/state"
	"github.com/UncleJS/tool_osTUI/internal/ui"
)

func near(a, b float64) bool { return math.Abs(a-b) < 1e-6 }

func TestParseStat(t *testing.T) {
	line := []byte("4242 (tmux: server (x)) R 1 4242 4242 0 -1 4194368 2000 0 0 0 300 200 0 0 20 0 4 0 50000 300000000 25000 18446744073709551615 1 1 0\n")
	f, ok := parseStat(line)
	if !ok {
		t.Fatal("parse failed")
	}
	if string(f.Name) != "tmux: server (x)" || f.State != 'R' || f.PPID != 1 || f.Ticks != 500 ||
		f.Threads != 4 || f.StartTick != 50000 || f.RSSPages != 25000 {
		t.Fatalf("bad fields: %+v name=%q", f, f.Name)
	}
	for _, bad := range []string{"", "1 (x", "1 (x) S 0 1"} {
		if _, ok := parseStat([]byte(bad)); ok {
			t.Errorf("%q should not parse", bad)
		}
	}
}

// Process names and command lines are chosen by whoever starts the process;
// escape sequences in them must not reach the terminal.
func TestNameAndCmdlineSanitized(t *testing.T) {
	line := []byte("7 (\x1b]0;x\x07\u0085\xffé) S 1 7 7 0 -1 0 0 0 0 0 1 1 0 0 20 0 1 0 5 1 1 1 1 1 0\n")
	f, ok := parseStat(line)
	if !ok {
		t.Fatal("parse failed")
	}
	if string(f.Name) != "?]0;x????é" {
		t.Fatalf("name %q", f.Name)
	}
	for _, in := range []string{"\x1b]52;c;cm0K\a", "\x1b]0;x\x07", "\x1b[1z"} {
		got := cmdlineString([]byte("sh\x00" + in))
		if strings.ContainsAny(got, "\x1b\x07") {
			t.Errorf("cmdline %q", got)
		}
	}
}

func TestCmdlineAndHelpers(t *testing.T) {
	if got := cmdlineString([]byte("a\x00b c\x00\x00")); got != "a b c" {
		t.Fatalf("cmdline %q", got)
	}
	if !isPID("123") || isPID("self") || isPID("") || isPID("12a") {
		t.Fatal("isPID")
	}
	if atou([]byte("-1")) != 0 || atou([]byte("42")) != 42 {
		t.Fatal("atou")
	}
	if !near(CPUPercent(100, 300, 2, 100), 100) || CPUPercent(300, 100, 2, 100) != 0 || CPUPercent(1, 2, 0, 100) != 0 {
		t.Fatal("CPUPercent")
	}
	if (Proc{Name: "kworker"}).Command() != "[kworker]" || StateName('Z') != "zombie" {
		t.Fatal("Command/StateName")
	}
}

func fixtureSampler(root string) *Sampler {
	s := NewSampler(root)
	s.PageSize = 4096
	s.LookupUser = func(uid int) string { return "u" + strconv.Itoa(uid) }
	return s
}

func TestCollectFixture(t *testing.T) {
	s := fixtureSampler("testdata/proc")
	now := time.Now()
	snap, err := s.collect(now)
	if err != nil {
		t.Fatal(err)
	}
	if snap.Total != 3 || snap.Running != 1 || snap.Threads != 6 || snap.NumCPU != 2 || snap.MemTotal != 16000000*1024 {
		t.Fatalf("totals: %+v", snap)
	}
	by := map[int]Proc{}
	for _, p := range snap.Procs {
		by[p.PID] = p
	}
	tm := by[4242]
	if tm.Name != "tmux: server (x)" || tm.Cmdline != "tmux new-session -s main" || tm.PPID != 1 || tm.Threads != 4 || tm.State != 'R' {
		t.Fatalf("tmux: %+v", tm)
	}
	if tm.RSS != 25000*4096 || !near(tm.MemPct, float64(25000*4096)/float64(16000000*1024)*100) {
		t.Fatalf("rss %d mem%% %v", tm.RSS, tm.MemPct)
	}
	if want := time.Unix(1762840000+500, 0); !tm.Start.Equal(want) {
		t.Fatalf("start %v want %v", tm.Start, want)
	}
	if tm.UID < 0 || !strings.HasPrefix(tm.User, "u") {
		t.Fatalf("user %d %q", tm.UID, tm.User)
	}
	if by[2].Cmdline != "" || by[2].Command() != "[kthreadd]" {
		t.Fatalf("kthread %+v", by[2])
	}
	if tm.CPU != 0 {
		t.Fatal("first sample must report 0 CPU")
	}
}

func writeProc(t *testing.T, root string, pid int, name string, ticks, start uint64) {
	t.Helper()
	dir := filepath.Join(root, strconv.Itoa(pid))
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	line := fmt.Sprintf("%d (%s) S 1 1 1 0 -1 0 0 0 0 0 %d 0 0 0 20 0 1 0 %d 1000 10 0 0 0\n", pid, name, ticks, start)
	if err := os.WriteFile(filepath.Join(dir, "stat"), []byte(line), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "cmdline"), []byte(name+"\x00--flag\x00"), 0o644); err != nil {
		t.Fatal(err)
	}
}

func writeUptime(t *testing.T, root string, up float64) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(root, "uptime"), []byte(fmt.Sprintf("%.2f 0.00\n", up)), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestDeltasAndPIDReuse(t *testing.T) {
	root := t.TempDir()
	os.WriteFile(filepath.Join(root, "stat"), []byte("cpu 1 1 1 1\ncpu0 1\ncpu1 1\ncpu2 1\ncpu3 1\nbtime 1000\n"), 0o644)
	os.WriteFile(filepath.Join(root, "meminfo"), []byte("MemTotal: 1000 kB\n"), 0o644)
	writeUptime(t, root, 100)
	writeProc(t, root, 10, "busy", 1000, 100)
	writeProc(t, root, 20, "old", 50, 200)
	s := fixtureSampler(root)
	t0 := time.Unix(5000, 0)
	if _, err := s.collect(t0); err != nil {
		t.Fatal(err)
	}

	// 2s later: busy used 300 ticks (1.5 cores), pid 20 was replaced by a
	// new process (different start time) started 0.5s ago with 25 ticks,
	// and pid 30 appeared 1s ago with 50 ticks.
	writeUptime(t, root, 102)
	writeProc(t, root, 10, "busy", 1300, 100)
	writeProc(t, root, 20, "new", 25, 10150)
	writeProc(t, root, 30, "fresh", 50, 10100)
	snap, err := s.collect(t0.Add(2 * time.Second))
	if err != nil {
		t.Fatal(err)
	}
	by := map[int]Proc{}
	for _, p := range snap.Procs {
		by[p.PID] = p
	}
	if !near(by[10].CPU, 150) || !near(by[10].CPUShare, 37.5) {
		t.Fatalf("busy cpu %v share %v", by[10].CPU, by[10].CPUShare)
	}
	if by[20].Name != "new" || by[20].Cmdline != "new --flag" || !near(by[20].CPU, 50) {
		t.Fatalf("reused pid: %+v", by[20])
	}
	if !near(by[30].CPU, 50) {
		t.Fatalf("fresh cpu %v", by[30].CPU)
	}
	if len(s.cache) != 3 {
		t.Fatalf("stale cache entries kept: %d", len(s.cache))
	}

	// A process exits: its cache entry is dropped; an exec renames another.
	os.RemoveAll(filepath.Join(root, "30"))
	writeProc(t, root, 10, "renamed", 1300, 100)
	snap, _ = s.collect(t0.Add(4 * time.Second))
	if snap.Total != 2 || len(s.cache) != 2 {
		t.Fatalf("after exit: total %d cache %d", snap.Total, len(s.cache))
	}
	for _, p := range snap.Procs {
		if p.PID == 10 && (p.Name != "renamed" || p.Cmdline != "renamed --flag" || p.CPU != 0) {
			t.Fatalf("exec'd process: %+v", p)
		}
	}
}

func TestReadDetail(t *testing.T) {
	d := ReadDetail("testdata/proc", 1)
	if d.Err != nil || d.Cmdline != "/usr/lib/systemd/systemd --switched-root --system --deserialize=42" || d.Cwd != "-" || d.Exe != "-" {
		t.Fatalf("%+v", d)
	}
	if d := ReadDetail("testdata/proc", 999999); d.Err == nil {
		t.Fatal("missing pid should error")
	}
}

func TestTop(t *testing.T) {
	ps := []Proc{{PID: 1, CPU: 5}, {PID: 2, CPU: 50}, {PID: 3, CPU: 1}, {PID: 4, CPU: 20}, {PID: 5, CPU: 50}}
	got := Top(ps, 3, ByCPU)
	if len(got) != 3 || ps[got[0]].PID != 2 || ps[got[1]].PID != 5 || ps[got[2]].PID != 4 {
		t.Fatalf("top %v", got)
	}
	if len(Top(nil, 3, ByCPU)) != 0 {
		t.Fatal("empty")
	}
}

func TestDashTile(t *testing.T) {
	th := ui.Dark()
	cfg := state.Defaults()
	c := &core.Ctx{Store: core.NewStore(), Theme: &th, Config: &cfg}
	tile := DashTile(c)
	if tile.Title != "Top processes" || !strings.Contains(ansi.Strip(tile.Body(30, 4)), "sampling") {
		t.Fatal("placeholder")
	}
	core.Put(c.Store, Key, Snapshot{Procs: []Proc{
		{PID: 1, Name: "firefox", CPU: 45.2, RSS: 2 << 30},
		{PID: 2, Name: "gnome-shell", CPU: 12},
		{PID: 3, Name: "podman", CPU: 3.1},
		{PID: 4, Name: "idle", CPU: 0},
	}}, nil)
	out := ansi.Strip(tile.Body(30, 4))
	lines := strings.Split(out, "\n")
	if len(lines) != 4 || !strings.Contains(lines[0], "firefox") || !strings.Contains(lines[0], "45.2%") ||
		!strings.Contains(lines[3], "mem firefox") || !strings.Contains(lines[3], "2.0 GiB") {
		t.Fatalf("tile:\n%s", out)
	}
	for _, l := range lines {
		if ansi.StringWidth(l) > 30 {
			t.Fatalf("too wide: %q", l)
		}
	}
}

func TestActivityWake(t *testing.T) {
	th := ui.Dark()
	cfg := state.Defaults()
	c := &core.Ctx{Store: core.NewStore(), Theme: &th, Config: &cfg}
	m := NewModule(c).(*module)
	m.onResult(Snapshot{}, nil)
	if m.p.Every != IdleEvery || WakeCmd(c) != nil {
		t.Fatalf("should idle at %v", m.p.Every)
	}
	MarkViewed(c)
	cmd := WakeCmd(c)
	if cmd == nil {
		t.Fatal("expected wake")
	}
	if _, ok := cmd().(wakeMsg); !ok {
		t.Fatal("wake msg")
	}
	m.Update(wakeMsg{})
	if m.p.Every != 2*time.Second {
		t.Fatalf("fast interval %v", m.p.Every)
	}
	m.onResult(Snapshot{}, nil)
	if m.p.Every != 2*time.Second || WakeCmd(c) != nil {
		t.Fatal("should stay fast while viewed")
	}
}

// BenchmarkCollect850 measures one pass over a synthetic 850-process tree.
func BenchmarkCollect850(b *testing.B) {
	root := b.TempDir()
	os.WriteFile(filepath.Join(root, "stat"), []byte("cpu0 1\nbtime 1000\n"), 0o644)
	os.WriteFile(filepath.Join(root, "meminfo"), []byte("MemTotal: 16000000 kB\n"), 0o644)
	os.WriteFile(filepath.Join(root, "uptime"), []byte("100.0 0\n"), 0o644)
	for pid := 1; pid <= 850; pid++ {
		dir := filepath.Join(root, strconv.Itoa(pid))
		os.MkdirAll(dir, 0o755)
		os.WriteFile(filepath.Join(dir, "stat"), []byte(fmt.Sprintf("%d (proc-%d) S 1 1 1 0 -1 4194560 104366 6431466 151 3197 1234 567 15890 4797 20 0 1 0 %d 23748608 3402 18446744073709551615 1 1 0 0 0 0 671173123 4096 1260 0 0 0 17 4 0 0 0 0 0 0 0 0 0 0 0 0 0\n", pid, pid, pid)), 0o644)
		os.WriteFile(filepath.Join(dir, "cmdline"), []byte("/usr/bin/something\x00--arg\x00"), 0o644)
	}
	s := fixtureSampler(root)
	now := time.Now()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		now = now.Add(2 * time.Second)
		if _, err := s.collect(now); err != nil {
			b.Fatal(err)
		}
	}
}

// BenchmarkCollectHost samples the real /proc (whatever the test runs in).
func BenchmarkCollectHost(b *testing.B) {
	s := NewSampler("")
	now := time.Now()
	for i := 0; i < b.N; i++ {
		now = now.Add(2 * time.Second)
		if _, err := s.collect(now); err != nil {
			b.Fatal(err)
		}
	}
}
