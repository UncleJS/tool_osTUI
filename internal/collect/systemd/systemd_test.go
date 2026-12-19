// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 UncleJS

package systemd

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"
	sd "github.com/coreos/go-systemd/v22/dbus"
	godbus "github.com/godbus/dbus/v5"

	"github.com/UncleJS/tool_osTUI/internal/core"
	"github.com/UncleJS/tool_osTUI/internal/execx"
	"github.com/UncleJS/tool_osTUI/internal/state"
	"github.com/UncleJS/tool_osTUI/internal/ui"
)

// Fixtures were recorded on the dev host (Fedora 44, dnf5 5.4, systemd)
// with the read-only commands this package runs.

func fixture(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestParseDuration(t *testing.T) {
	cases := map[string]time.Duration{
		"41.281s":     41281 * time.Millisecond,
		"1min 2.345s": time.Minute + 2345*time.Millisecond,
		"345ms":       345 * time.Millisecond,
		"780us":       780 * time.Microsecond,
		"1h 2min":     time.Hour + 2*time.Minute,
	}
	for in, want := range cases {
		got, err := ParseDuration(in)
		if err != nil || got != want {
			t.Errorf("%q: %v %v", in, got, err)
		}
	}
	if _, err := ParseDuration("soon"); err == nil {
		t.Error("expected error")
	}
}

func TestParseAnalyze(t *testing.T) {
	b := ParseAnalyze(fixture(t, "analyze.txt"), 0)
	if !b.Finished || b.Total != 41281*time.Millisecond || len(b.Parts) != 5 {
		t.Fatalf("boot %+v", b)
	}
	if b.Parts[0].Name != "firmware" || b.Parts[4].Name != "userspace" || b.Parts[4].Dur != 10796*time.Millisecond {
		t.Errorf("parts %+v", b.Parts)
	}
	if !strings.HasPrefix(b.Target, "graphical.target") {
		t.Errorf("target %q", b.Target)
	}
	// Output while the boot is still running (exit 1).
	inProgress := "Bootup is not yet finished (org.freedesktop.systemd1.Manager.FinishTimestampMonotonic=0).\nPlease try again later.\n"
	b = ParseAnalyze(inProgress, 1)
	if b.Finished || b.Err != "boot in progress" {
		t.Errorf("in progress %+v", b)
	}
	if BootString(b) != "boot in progress" {
		t.Error(BootString(b))
	}
}

func TestParseBlame(t *testing.T) {
	bl := ParseBlame(fixture(t, "blame.txt"), BlameTop)
	if len(bl) != BlameTop {
		t.Fatalf("blame %d", len(bl))
	}
	if bl[0].Unit != "sys-module-fuse.device" || bl[0].Dur != 16554*time.Millisecond {
		t.Errorf("blame[0] %+v", bl[0])
	}
	if got := ParseBlame("1min 2.003s slow.service\n12ms fast.service\n", 0); len(got) != 2 || got[0].Dur != time.Minute+2003*time.Millisecond {
		t.Errorf("multi-token %+v", got)
	}
}

func TestParseNeedsRestarting(t *testing.T) {
	nr, ok := ParseNeedsRestarting(fixture(t, "needs_restarting.json"))
	if !ok || nr.Required {
		t.Errorf("json %+v %v", nr, ok)
	}
	nr, ok = ParseNeedsRestarting(fixture(t, "needs_restarting.txt"))
	if !ok || nr.Required {
		t.Errorf("text %+v %v", nr, ok)
	}
	nr, ok = ParseNeedsRestarting(`[{"type":"reboot","reboot_required":true,"packages":["kernel-core-7.3.4-200.fc44.x86_64","glibc-2.43-3.fc44.x86_64"]}]`)
	if !ok || !nr.Required || len(nr.Packages) != 2 {
		t.Errorf("required %+v", nr)
	}
	text := "Core libraries or services have been updated since boot-up:\n  * glibc\n  * systemd\n\nReboot is required to fully utilize these updates.\n"
	nr, ok = ParseNeedsRestarting(text)
	if !ok || !nr.Required || strings.Join(nr.Packages, ",") != "glibc,systemd" {
		t.Errorf("required text %+v", nr)
	}
	// dnf errors exit 1 too: never trust the exit code alone.
	if _, ok := ParseNeedsRestarting(`Cache-only enabled but no cache for repository "fedora"`); ok {
		t.Error("error text must not parse")
	}
}

func TestKernels(t *testing.T) {
	ks := ParseKernels(fixture(t, "rpm_kernel.txt"))
	if len(ks) != 3 {
		t.Fatalf("kernels %v", ks)
	}
	n, ok := NewestKernel(ks)
	if !ok || n.Release != "7.3.3-200.fc44.x86_64" {
		t.Errorf("newest %v", n)
	}
	same := []InstalledKernel{{Release: "6.9.10-100.fc40.x86_64", Installed: time.Unix(5, 0)}, {Release: "6.10.2-100.fc40.x86_64", Installed: time.Unix(5, 0)}}
	if n, _ := NewestKernel(same); n.Release != "6.10.2-100.fc40.x86_64" {
		t.Errorf("tie break %v", n)
	}
	for in, want := range map[string]string{
		"kernel-core-7.3.4-200.fc44.x86_64": "kernel-core",
		"glibc-2.43-3.fc44.x86_64":          "glibc",
		"systemd":                           "systemd",
		"dbus-broker-1:36-6.fc44.x86_64":    "dbus-broker",
	} {
		if got := PackageName(in); got != want {
			t.Errorf("PackageName(%q) = %q", in, got)
		}
	}
}

// fakeConn implements Conn.
type fakeConn struct {
	failed []sd.UnitStatus
	timers []sd.UnitStatus
	props  map[string]map[string]interface{}
	since  map[string]uint64
	err    error
	closed bool
}

func (f *fakeConn) ListUnitsFilteredContext(_ context.Context, states []string) ([]sd.UnitStatus, error) {
	if f.err != nil {
		return nil, f.err
	}
	if len(states) != 1 || states[0] != "failed" {
		return nil, errors.New("unexpected filter")
	}
	return f.failed, nil
}

func (f *fakeConn) ListUnitsByPatternsContext(_ context.Context, _ []string, patterns []string) ([]sd.UnitStatus, error) {
	if f.err != nil {
		return nil, f.err
	}
	return f.timers, nil
}

func (f *fakeConn) GetUnitTypePropertiesContext(_ context.Context, unit, typ string) (map[string]interface{}, error) {
	if typ != "Timer" {
		return nil, errors.New("unexpected type")
	}
	return f.props[unit], nil
}

func (f *fakeConn) GetUnitPropertyContext(_ context.Context, unit, prop string) (*sd.Property, error) {
	return &sd.Property{Name: prop, Value: godbus.MakeVariant(f.since[unit])}, nil
}

func (f *fakeConn) Close() { f.closed = true }

var (
	testNow  = time.Date(2026, 11, 11, 18, 15, 0, 0, time.UTC)
	testMono = 13 * time.Hour
)

func usec(t time.Time) uint64 { return uint64(t.UnixMicro()) }

func fakeBuses() (sys, usr *fakeConn) {
	sys = &fakeConn{
		timers: []sd.UnitStatus{
			{Name: "fstrim.timer", LoadState: "loaded", ActiveState: "active"},
			{Name: "dnf-makecache.timer", LoadState: "loaded", ActiveState: "active"},
			{Name: "systemd-tmpfiles-clean.timer", LoadState: "loaded", ActiveState: "active"},
			{Name: "rpm-ostree-countme.timer", LoadState: "loaded", ActiveState: "inactive"},
		},
		props: map[string]map[string]interface{}{
			"fstrim.timer":                 {"NextElapseUSecRealtime": usec(testNow.Add(96 * time.Hour)), "LastTriggerUSec": usec(testNow.Add(-60 * time.Hour)), "Unit": "fstrim.service"},
			"dnf-makecache.timer":          {"NextElapseUSecRealtime": uint64(0), "NextElapseUSecMonotonic": uint64((testMono + 33*time.Minute) / time.Microsecond), "LastTriggerUSec": usec(testNow.Add(-3 * time.Hour)), "Unit": "dnf-makecache.service"},
			"systemd-tmpfiles-clean.timer": {"NextElapseUSecRealtime": usec(testNow.Add(10 * time.Hour)), "LastTriggerUSec": usec(testNow.Add(-13 * time.Hour)), "Unit": "systemd-tmpfiles-clean.service"},
			"rpm-ostree-countme.timer":     {"Unit": "rpm-ostree-countme.service"},
		},
	}
	hc := "66e4ed297b851240af3c9e2b2efc8c1926147d68fbe919f2fe79cf4d0c1fb83d-3ff629c14354f0e8.timer"
	usr = &fakeConn{
		failed: []sd.UnitStatus{{Name: "podmantui-demo-tcp.service", Description: "podmanTUI demo tcp (busybox nc)", LoadState: "loaded", ActiveState: "failed", SubState: "failed"}},
		since:  map[string]uint64{"podmantui-demo-tcp.service": usec(testNow.Add(-50 * time.Minute))},
		timers: []sd.UnitStatus{{Name: hc, LoadState: "loaded", ActiveState: "active"}},
		props:  map[string]map[string]interface{}{hc: {"NextElapseUSecRealtime": usec(testNow.Add(2 * time.Second)), "Unit": strings.TrimSuffix(hc, ".timer") + ".service"}},
	}
	return sys, usr
}

func fakeRunner(t *testing.T) *execx.Fake {
	f := execx.NewFake()
	f.Set(strings.Join(cmdAnalyze, " "), fixture(t, "analyze.txt"), 0)
	f.Set(strings.Join(cmdBlame, " "), fixture(t, "blame.txt"), 0)
	f.Set(strings.Join(cmdNeedsRst, " "), fixture(t, "needs_restarting.json"), 0)
	f.Set(strings.Join(cmdKernels, " "), fixture(t, "rpm_kernel.txt"), 0)
	return f
}

func newTestCollector(t *testing.T, sys, usr Conn) (*Collector, *execx.Fake) {
	f := fakeRunner(t)
	return &Collector{
		Run: f,
		Dial: func(_ context.Context, s Scope) (Conn, error) {
			if s == User {
				return usr, nil
			}
			return sys, nil
		},
		Now:       func() time.Time { return testNow },
		Mono:      func() time.Duration { return testMono },
		OSRelease: func() (string, error) { return "7.3.3-200.fc44.x86_64", nil },
	}, f
}

func TestCollect(t *testing.T) {
	sys, usr := fakeBuses()
	col, f := newTestCollector(t, sys, usr)
	s, err := col.Collect(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if ns, nu := s.FailedCount(); ns != 0 || nu != 1 {
		t.Fatalf("failed %d %d", ns, nu)
	}
	if !s.Failed[0].Since.Equal(testNow.Add(-50 * time.Minute)) {
		t.Errorf("since %v", s.Failed[0].Since)
	}
	if len(s.Timers) != 5 {
		t.Fatalf("timers %d", len(s.Timers))
	}
	// Order: healthcheck (2s), dnf-makecache (monotonic, 33m), tmpfiles, fstrim, unscheduled.
	order := []string{}
	for _, tm := range s.Timers {
		order = append(order, tm.Unit)
	}
	if !s.Timers[0].Healthcheck || order[1] != "dnf-makecache.timer" || order[2] != "systemd-tmpfiles-clean.timer" || order[4] != "rpm-ostree-countme.timer" {
		t.Errorf("order %v", order)
	}
	if got := s.Timers[1].Next; !got.Equal(testNow.Add(33 * time.Minute)) {
		t.Errorf("monotonic conversion %v", got)
	}
	nt, ok := s.NextTimer(testNow)
	if !ok || nt.Unit != "dnf-makecache.timer" || nt.Activates != "dnf-makecache.service" {
		t.Errorf("next timer %+v", nt)
	}
	if !s.Boot.Finished || len(s.Blame) != BlameTop {
		t.Errorf("boot %+v blame %d", s.Boot, len(s.Blame))
	}
	if s.Reboot.Needed || s.Reboot.Source != "dnf needs-restarting + kernel" || s.Reboot.Reason != "up to date" {
		t.Errorf("reboot %+v", s.Reboot)
	}

	// Within the slow interval only the buses are read.
	f.Calls = nil
	if _, err := col.Collect(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(f.Calls) != 0 {
		t.Errorf("unexpected commands %v", f.Calls)
	}
	col.Force()
	if _, err := col.Collect(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(f.Calls) != 4 {
		t.Errorf("forced commands %v", f.Calls)
	}
}

func TestNeedsRestartingDNF4Fallback(t *testing.T) {
	sys, usr := fakeBuses()
	col, f := newTestCollector(t, sys, usr)
	f.Results[strings.Join(cmdNeedsRst, " ")] = execx.Result{ExitCode: 2, Stderr: []byte("dnf needs-restarting: error: unrecognized arguments: --json\n")}
	f.Set(strings.Join(cmdNeedsRst4, " "), fixture(t, "needs_restarting.txt"), 0)
	s, err := col.Collect(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if r := s.Reboot; !strings.HasPrefix(r.Source, "dnf needs-restarting") || strings.Contains(r.Err, "needs-restarting") {
		t.Errorf("reboot %+v", r)
	}
}

func TestCollectKernelMismatchAndBusDown(t *testing.T) {
	sys, _ := fakeBuses()
	col, f := newTestCollector(t, sys, nil)
	col.Dial = func(_ context.Context, s Scope) (Conn, error) {
		if s == User {
			return nil, errors.New("user bus: no such file")
		}
		return sys, nil
	}
	col.OSRelease = func() (string, error) { return "7.2.15-200.fc44.x86_64", nil }
	f.Set(strings.Join(cmdNeedsRst, " "), `Cache-only enabled but no cache for repository "fedora"`, 1)
	s, err := col.Collect(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if s.UserErr == "" || s.SystemErr != "" {
		t.Errorf("scope errors %q %q", s.SystemErr, s.UserErr)
	}
	r := s.Reboot
	if !r.Needed || !r.Kernel || r.Source != "kernel" || !strings.Contains(r.Err, "needs-restarting") {
		t.Errorf("reboot %+v", r)
	}
	if BadgeText(r) != "reboot needed: kernel" {
		t.Errorf("badge %q", BadgeText(r))
	}
	if !strings.Contains(r.Reason, "7.3.3-200.fc44.x86_64") {
		t.Errorf("reason %q", r.Reason)
	}
}

func TestCollectBusErrorDropsConn(t *testing.T) {
	sys, usr := fakeBuses()
	col, _ := newTestCollector(t, sys, usr)
	usr.err = errors.New("connection reset")
	s, _ := col.Collect(context.Background())
	if !strings.Contains(s.UserErr, "connection reset") || !usr.closed {
		t.Errorf("user err %q closed %v", s.UserErr, usr.closed)
	}
}

func TestBadge(t *testing.T) {
	if BadgeText(Reboot{}) != "" {
		t.Error("no badge when not needed")
	}
	r := Reboot{Needed: true, Packages: []string{"glibc-2.43-3.fc44.x86_64", "systemd-259-1.fc44.x86_64"}}
	if got := BadgeText(r); got != "reboot needed: glibc +1" {
		t.Error(got)
	}
	if BadgeText(Reboot{Needed: true}) != "reboot needed" {
		t.Error("plain badge")
	}
	th := ui.Dark()
	cfg := state.Defaults()
	c := &core.Ctx{Store: core.NewStore(), Theme: &th, Config: &cfg}
	if RebootBadge(c)() != "" {
		t.Error("empty store must give no badge")
	}
	core.Put(c.Store, Key, Snapshot{Reboot: Reboot{Needed: true, Kernel: true}}, nil)
	if RebootBadge(c)() != "reboot needed: kernel" {
		t.Error("kernel badge")
	}
}

func TestJournal(t *testing.T) {
	f := execx.NewFake().
		Set("journalctl --user-unit podmantui-demo-tcp.service -n 30 --no-pager -o short-iso", fixture(t, "journal_user.txt"), 0).
		Set("journalctl -u nothing.service -n 30 --no-pager -o short-iso", "-- No entries --\n", 0)
	lines, err := Journal(context.Background(), f, User, "podmantui-demo-tcp.service", 30)
	if err != nil || len(lines) != 30 {
		t.Fatalf("journal %d %v", len(lines), err)
	}
	lines, err = Journal(context.Background(), f, System, "nothing.service", 30)
	if err != nil || len(lines) != 0 {
		t.Fatalf("empty journal %v %v", lines, err)
	}
}

func TestDashTile(t *testing.T) {
	th := ui.Dark()
	cfg := state.Defaults()
	c := &core.Ctx{Store: core.NewStore(), Theme: &th, Config: &cfg}
	sys, usr := fakeBuses()
	col, _ := newTestCollector(t, sys, usr)
	s, err := col.Collect(context.Background())
	core.Put(c.Store, Key, s, err)
	tile := DashTile(c)
	if tile.Title != "systemd" {
		t.Fatal(tile.Title)
	}
	out := tileBody(c, 30, 4, testNow)
	lines := strings.Split(out, "\n")
	if len(lines) != 4 {
		t.Fatalf("height %d", len(lines))
	}
	for i, l := range lines {
		if ansi.StringWidth(l) != 30 {
			t.Fatalf("line %d width %d", i, ansi.StringWidth(l))
		}
	}
	plain := ansi.Strip(out)
	for _, want := range []string{"failed 0 system · 1 user", "podmantui-demo-tcp", "next dnf-makecache in 33m", "boot 41.3s"} {
		if !strings.Contains(plain, want) {
			t.Errorf("missing %q in\n%s", want, plain)
		}
	}
}

func TestNewestKernelByVersion(t *testing.T) {
	// An older kernel installed last (e.g. a downgrade or reinstall) must not
	// hide the higher version.
	ks := []InstalledKernel{
		{Release: "7.3.3-200.fc44.x86_64", Installed: time.Unix(100, 0)},
		{Release: "7.10.1-200.fc44.x86_64", Installed: time.Unix(200, 0)},
		{Release: "7.2.15-200.fc44.x86_64", Installed: time.Unix(300, 0)},
	}
	if n, _ := NewestKernel(ks); n.Release != "7.10.1-200.fc44.x86_64" {
		t.Errorf("newest %v", n)
	}
	cases := []struct {
		running, newest string
		want            bool
	}{
		{"7.10.1-200.fc44.x86_64", "7.10.1-200.fc44.x86_64", false},
		{"7.10.1-200.fc44.x86_64+debug", "7.10.1-200.fc44.x86_64", false},
		{"7.3.3-200.fc44.x86_64+debug", "7.10.1-200.fc44.x86_64", true},
		{"7.3.3-200.fc44.x86_64", "7.10.1-200.fc44.x86_64", true},
		{"7.11.0-1.fc44.x86_64", "7.10.1-200.fc44.x86_64", false}, // custom newer build
	}
	for _, c := range cases {
		if got := KernelOutdated(c.running, c.newest); got != c.want {
			t.Errorf("KernelOutdated(%q, %q) = %v", c.running, c.newest, got)
		}
	}
}

func TestCollectRunningDebugKernel(t *testing.T) {
	sys, usr := fakeBuses()
	col, _ := newTestCollector(t, sys, usr)
	col.OSRelease = func() (string, error) { return "7.3.3-200.fc44.x86_64+debug", nil }
	s, err := col.Collect(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if s.Reboot.Needed || s.Reboot.Kernel {
		t.Errorf("debug variant of the newest kernel flagged: %+v", s.Reboot)
	}
}

// ctxConn is a Conn that fails once the context it was dialled with ends,
// like a godbus connection does.
type ctxConn struct {
	*fakeConn
	dialCtx context.Context
}

func (c *ctxConn) ListUnitsFilteredContext(ctx context.Context, states []string) ([]sd.UnitStatus, error) {
	if c.dialCtx.Err() != nil {
		return nil, errors.New("dbus: connection closed by user")
	}
	return c.fakeConn.ListUnitsFilteredContext(ctx, states)
}

func (c *ctxConn) ListUnitsByPatternsContext(ctx context.Context, states, patterns []string) ([]sd.UnitStatus, error) {
	if c.dialCtx.Err() != nil {
		return nil, errors.New("dbus: connection closed by user")
	}
	return c.fakeConn.ListUnitsByPatternsContext(ctx, states, patterns)
}

func TestConnOutlivesPollContext(t *testing.T) {
	sys, usr := fakeBuses()
	col, _ := newTestCollector(t, sys, usr)
	dials := 0
	col.Dial = func(ctx context.Context, s Scope) (Conn, error) {
		dials++
		if s == User {
			return &ctxConn{usr, ctx}, nil
		}
		return &ctxConn{sys, ctx}, nil
	}
	for i := 0; i < 2; i++ {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		s, err := col.Collect(ctx)
		cancel()
		if err != nil || s.SystemErr != "" || s.UserErr != "" {
			t.Fatalf("poll %d: err %v system %q user %q", i, err, s.SystemErr, s.UserErr)
		}
	}
	if dials != 2 { // once per scope
		t.Errorf("dialled %d times, want 2", dials)
	}
}

func TestSlowDialPickedUpNextPoll(t *testing.T) {
	sys, usr := fakeBuses()
	col, _ := newTestCollector(t, sys, usr)
	release := make(chan struct{})
	col.Dial = func(_ context.Context, s Scope) (Conn, error) {
		if s == User {
			<-release
			return usr, nil
		}
		return sys, nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	s, _ := col.Collect(ctx)
	cancel()
	if !strings.Contains(s.UserErr, "connecting") || s.SystemErr != "" {
		t.Fatalf("first poll: system %q user %q", s.SystemErr, s.UserErr)
	}
	close(release)
	s, _ = col.Collect(context.Background())
	if s.UserErr != "" {
		t.Fatalf("second poll user %q", s.UserErr)
	}
	if nu := len(s.Failed); nu != 1 {
		t.Errorf("failed %d", nu)
	}
}

func TestFailedSortedSystemFirstWhenReusingPrevious(t *testing.T) {
	sys, usr := fakeBuses()
	sys.failed = []sd.UnitStatus{{Name: "zz-sys.service", LoadState: "loaded", ActiveState: "failed", SubState: "failed"}}
	col, _ := newTestCollector(t, sys, usr)
	if _, err := col.Collect(context.Background()); err != nil {
		t.Fatal(err)
	}
	sys.err = errors.New("connection reset") // system keeps its previous list
	s, _ := col.Collect(context.Background())
	if len(s.Failed) != 2 || s.Failed[0].Scope != System || s.Failed[1].Scope != User {
		t.Errorf("order %+v", s.Failed)
	}
}
