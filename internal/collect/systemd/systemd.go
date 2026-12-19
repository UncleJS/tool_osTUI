// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 UncleJS

// Package systemd collects failed units and timers of both the system and
// the user manager (over D-Bus, read-only), the boot time and blame from
// systemd-analyze, and whether a reboot is needed (dnf needs-restarting,
// cross-checked against the newest installed kernel).
package systemd

import (
	"context"
	"errors"
	"fmt"
	"os"
	"sort"
	"strings"
	"sync/atomic"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/UncleJS/tool_osTUI/internal/core"
	"github.com/UncleJS/tool_osTUI/internal/execx"
)

// Key is the store key.
const Key = "systemd"

// BlameTop is how many blame entries are kept.
const BlameTop = 10

// Command lines (also the execx.Fake keys used by tests).
var (
	cmdAnalyze  = []string{"systemd-analyze"}
	cmdBlame    = []string{"systemd-analyze", "blame", "--no-pager"}
	cmdNeedsRst = []string{"dnf", "-q", "--disablerepo=*", "needs-restarting", "--json"}
	// dnf4 has no --json (exit 2, "unrecognized arguments"); -r prints the
	// same verdict as text, which ParseNeedsRestarting also reads.
	cmdNeedsRst4 = []string{"dnf", "-q", "--disablerepo=*", "needs-restarting", "-r"}
	cmdKernels   = []string{"rpm", "-q", "kernel-core", "--qf", `%{VERSION}-%{RELEASE}.%{ARCH} %{INSTALLTIME}\n`}
)

// Snapshot is the systemd state.
type Snapshot struct {
	Failed []Unit  // both scopes, system first
	Timers []Timer // both scopes, sorted by next elapse
	Boot   Boot
	Blame  []BlameEntry
	Reboot Reboot
	// Per-scope bus errors ("" = fine); the other scope still reports.
	SystemErr, UserErr string
	BlameErr           string
	SlowAt             time.Time
}

// FailedCount returns failed units per scope.
func (s Snapshot) FailedCount() (system, user int) {
	for _, u := range s.Failed {
		if u.Scope == User {
			user++
		} else {
			system++
		}
	}
	return
}

// NextTimer returns the next scheduled timer, skipping podman healthcheck
// timers (they fire every few seconds).
func (s Snapshot) NextTimer(now time.Time) (Timer, bool) {
	for _, t := range s.Timers {
		if !t.Healthcheck && !t.Next.IsZero() && !t.Next.Before(now.Add(-time.Second)) {
			return t, true
		}
	}
	return Timer{}, false
}

// ScopeErr returns the bus error of a scope.
func (s Snapshot) ScopeErr(sc Scope) string {
	if sc == User {
		return s.UserErr
	}
	return s.SystemErr
}

// Collector gathers snapshots. It runs on one goroutine at a time (the
// Poller never overlaps), except force which is set from the update loop.
type Collector struct {
	Run       execx.Runner
	Dial      Dialer        // default DialDBus
	SlowEvery time.Duration // blame, needs-restarting, kernels; default 5m
	Now       func() time.Time
	Mono      func() time.Duration   // default CLOCK_MONOTONIC
	OSRelease func() (string, error) // running kernel; default /proc/sys/kernel/osrelease

	force   atomic.Bool
	conns   map[Scope]Conn
	dialing map[Scope]chan dialResult // dials that outlived their poll
	prev    Snapshot
	have    bool
}

// Force makes the next collection redo the slow checks.
func (c *Collector) Force() { c.force.Store(true) }

func (c *Collector) now() time.Time {
	if c.Now != nil {
		return c.Now()
	}
	return time.Now()
}

type dialResult struct {
	conn Conn
	err  error
}

// conn returns the cached connection of a scope, dialling it if needed.
//
// The dial runs with a background context, never the poll's ctx: godbus
// ties the connection's lifetime to the dial context, so dialling with the
// per-poll timeout would close the cached connection as soon as that poll
// ended. The poll's ctx only bounds how long this call waits; a dial that
// is still running when it expires is picked up by the next poll (or
// closed by Close).
func (c *Collector) conn(ctx context.Context, s Scope) (Conn, error) {
	if cn, ok := c.conns[s]; ok {
		return cn, nil
	}
	ch, ok := c.dialing[s]
	if !ok {
		dial := c.Dial
		if dial == nil {
			dial = DialDBus
		}
		ch = make(chan dialResult, 1)
		go func() {
			cn, err := dial(context.Background(), s)
			ch <- dialResult{cn, err}
		}()
		if c.dialing == nil {
			c.dialing = map[Scope]chan dialResult{}
		}
		c.dialing[s] = ch
	}
	select {
	case r := <-ch:
		delete(c.dialing, s)
		if r.err != nil {
			return nil, r.err
		}
		if c.conns == nil {
			c.conns = map[Scope]Conn{}
		}
		c.conns[s] = r.conn
		return r.conn, nil
	case <-ctx.Done():
		return nil, fmt.Errorf("%s bus: connecting: %w", s, ctx.Err())
	}
}

func (c *Collector) drop(s Scope) {
	if cn, ok := c.conns[s]; ok {
		cn.Close()
		delete(c.conns, s)
	}
}

// Close releases the bus connections, including ones still being dialled.
func (c *Collector) Close() {
	for s := range c.conns {
		c.drop(s)
	}
	for s, ch := range c.dialing {
		delete(c.dialing, s)
		go func() {
			if r := <-ch; r.conn != nil {
				r.conn.Close()
			}
		}()
	}
}

func (c *Collector) scope(ctx context.Context, s Scope, now time.Time, mono time.Duration) ([]Unit, []Timer, error) {
	cn, err := c.conn(ctx, s)
	if err != nil {
		return nil, nil, err
	}
	failed, err := failedUnits(ctx, cn, s)
	if err != nil {
		c.drop(s) // reconnect next time
		return nil, nil, fmt.Errorf("%s manager: %w", s, err)
	}
	ts, err := timers(ctx, cn, s, now, mono)
	if err != nil {
		c.drop(s)
		return failed, nil, fmt.Errorf("%s manager: %w", s, err)
	}
	return failed, ts, nil
}

// Collect takes one snapshot. Errors are recorded per part, so it only
// fails when nothing at all could be read.
func (c *Collector) Collect(ctx context.Context) (Snapshot, error) {
	now := c.now()
	mono := time.Duration(0)
	if c.Mono != nil {
		mono = c.Mono()
	} else {
		mono = monoNow()
	}
	force := c.force.Swap(false)
	snap := c.prev
	snap.Failed, snap.Timers = nil, nil

	sysF, sysT, sysErr := c.scope(ctx, System, now, mono)
	usrF, usrT, usrErr := c.scope(ctx, User, now, mono)
	snap.SystemErr, snap.UserErr = errString(sysErr), errString(usrErr)
	snap.Failed = append(append(snap.Failed, sysF...), usrF...)
	snap.Timers = append(append(snap.Timers, sysT...), usrT...)
	SortTimers(snap.Timers)
	// Keep the previous lists of a scope that failed to answer this time.
	if sysErr != nil || usrErr != nil {
		for _, u := range c.prev.Failed {
			if (u.Scope == System && sysErr != nil && sysF == nil) || (u.Scope == User && usrErr != nil && usrF == nil) {
				snap.Failed = append(snap.Failed, u)
			}
		}
		for _, t := range c.prev.Timers {
			if (t.Scope == System && sysErr != nil && sysT == nil) || (t.Scope == User && usrErr != nil && usrT == nil) {
				snap.Timers = append(snap.Timers, t)
			}
		}
		SortTimers(snap.Timers)
		// Reused units were appended after the fresh ones: put system first again.
		sortUnits(snap.Failed)
	}

	slow := c.SlowEvery
	if slow <= 0 {
		slow = 5 * time.Minute
	}
	doSlow := force || !c.have || now.Sub(snap.SlowAt) >= slow
	if doSlow || !snap.Boot.Finished {
		snap.Boot = c.boot(ctx)
	}
	if doSlow {
		snap.Blame, snap.BlameErr = c.blame(ctx)
		snap.Reboot = c.reboot(ctx, now)
		snap.SlowAt = now
	}
	c.prev, c.have = snap, true

	if sysErr != nil && usrErr != nil && !snap.Boot.Finished && snap.Reboot.Source == "" {
		return snap, fmt.Errorf("systemd: %v; %v", sysErr, usrErr)
	}
	return snap, nil
}

// sortUnits orders failed units system scope first, then by name.
func sortUnits(us []Unit) {
	sort.SliceStable(us, func(i, j int) bool {
		if us[i].Scope != us[j].Scope {
			return us[i].Scope == System
		}
		return us[i].Name < us[j].Name
	})
}

func errString(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

func (c *Collector) run(ctx context.Context, argv []string) (execx.Result, error) {
	return c.Run.Run(ctx, argv[0], argv[1:]...)
}

func (c *Collector) boot(ctx context.Context) Boot {
	res, err := c.run(ctx, cmdAnalyze)
	if err != nil {
		return Boot{Err: err.Error()}
	}
	out := string(res.Stdout)
	if res.ExitCode != 0 {
		out += "\n" + string(res.Stderr)
	}
	return ParseAnalyze(out, res.ExitCode)
}

func (c *Collector) blame(ctx context.Context) ([]BlameEntry, string) {
	res, err := c.run(ctx, cmdBlame)
	if err != nil {
		return nil, err.Error()
	}
	if res.ExitCode != 0 {
		msg := firstLine(string(res.Stderr))
		if msg == "" {
			msg = fmt.Sprintf("systemd-analyze blame: exit status %d", res.ExitCode)
		}
		return nil, msg
	}
	return ParseBlame(string(res.Stdout), BlameTop), ""
}

func (c *Collector) osRelease() (string, error) {
	if c.OSRelease != nil {
		return c.OSRelease()
	}
	b, err := os.ReadFile("/proc/sys/kernel/osrelease")
	return strings.TrimSpace(string(b)), err
}

// reboot combines dnf needs-restarting (authoritative when its output
// parses) with a running-vs-highest kernel version comparison.
func (c *Collector) reboot(ctx context.Context, now time.Time) Reboot {
	r := Reboot{Checked: now}
	var errs, sources []string

	res, err := c.run(ctx, cmdNeedsRst)
	if err == nil && res.ExitCode == 2 && strings.Contains(string(res.Stderr), "unrecognized arguments") {
		res, err = c.run(ctx, cmdNeedsRst4)
	}
	switch {
	case err != nil:
		if !errors.Is(err, execx.ErrNotInstalled) {
			errs = append(errs, err.Error())
		}
	default:
		nr, ok := ParseNeedsRestarting(string(res.Stdout))
		if ok {
			sources = append(sources, "dnf needs-restarting")
			r.Needed = nr.Required
			r.Packages = nr.Packages
		} else {
			msg := firstLine(string(res.Stderr))
			if msg == "" {
				msg = fmt.Sprintf("exit status %d", res.ExitCode)
			}
			errs = append(errs, "needs-restarting: "+msg)
		}
	}

	running, rerr := c.osRelease()
	r.Running = running
	kres, kerr := c.run(ctx, cmdKernels)
	switch {
	case rerr != nil || running == "":
		errs = append(errs, "running kernel unknown")
	case kerr != nil:
		if !errors.Is(kerr, execx.ErrNotInstalled) {
			errs = append(errs, kerr.Error())
		}
	case kres.ExitCode != 0:
		// kernel-core not installed (other distro/flavour): skip the check.
	default:
		if newest, ok := NewestKernel(ParseKernels(string(kres.Stdout))); ok {
			sources = append(sources, "kernel")
			r.Newest = newest.Release
			if KernelOutdated(running, newest.Release) {
				r.Needed, r.Kernel = true, true
			}
		}
	}

	r.Source = strings.Join(sources, " + ")
	r.Err = strings.Join(errs, "; ")
	switch {
	case r.Kernel:
		r.Reason = "kernel " + r.Newest + " installed, running " + r.Running
	case r.Needed && len(r.Packages) > 0:
		names := make([]string, 0, len(r.Packages))
		for _, p := range r.Packages {
			names = append(names, PackageName(p))
		}
		r.Reason = "updated since boot: " + strings.Join(names, ", ")
	case r.Needed:
		r.Reason = "core packages updated since boot"
	case r.Source != "":
		r.Reason = "up to date"
	}
	return r
}

// Journal returns the last n journal lines of a unit (short-iso format).
func Journal(ctx context.Context, r execx.Runner, s Scope, unit string, n int) ([]string, error) {
	flag := "-u"
	if s == User {
		flag = "--user-unit"
	}
	res, err := r.Run(ctx, "journalctl", flag, unit, "-n", fmt.Sprint(n), "--no-pager", "-o", "short-iso")
	if err != nil {
		return nil, err
	}
	out := strings.TrimRight(string(res.Stdout), "\n")
	if res.ExitCode != 0 && out == "" {
		msg := firstLine(string(res.Stderr))
		if msg == "" {
			msg = fmt.Sprintf("journalctl: exit status %d", res.ExitCode)
		}
		return nil, errors.New(msg)
	}
	if out == "" || out == "-- No entries --" {
		return nil, nil
	}
	return strings.Split(out, "\n"), nil
}

type module struct {
	p   *core.Poller[Snapshot]
	col *Collector
}

func (m *module) Init() tea.Cmd { return m.p.Init() }

func (m *module) Update(msg tea.Msg) tea.Cmd {
	if _, ok := msg.(core.RefreshMsg); ok {
		m.col.Force()
	}
	return m.p.Update(msg)
}

// NewModule polls systemd on the Systemd interval (default 30s).
func NewModule(c *core.Ctx) core.Component {
	col := &Collector{Run: c.Run}
	return &module{col: col, p: &core.Poller[Snapshot]{
		Key: Key, Every: core.Seconds(c.Config.Refresh.Systemd), Timeout: 30 * time.Second,
		Store: c.Store, Fn: col.Collect,
	}}
}
