// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 UncleJS

// Package security collects the SELinux mode, recent AVC denials and failed
// logins from the journal, firewalld zones (D-Bus), the login history and
// whether automatic updates are configured. Nothing here needs root; pieces
// that cannot be read are reported as NeedsPriv / NotAvailable.
package security

import (
	"bytes"
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/charmbracelet/lipgloss"

	"github.com/UncleJS/tool_osTUI/internal/core"
	"github.com/UncleJS/tool_osTUI/internal/execx"
	"github.com/UncleJS/tool_osTUI/internal/ui"
)

// Key is the store key.
const Key = "security"

// LoginKeep is how many login history entries are kept.
const LoginKeep = 10

// Snapshot is one security sample.
type Snapshot struct {
	SELinux SELinux

	AVCCount int   // denials in the last 24h
	AVCs     []AVC // newest first, at most Keep
	AVCErr   string

	FailedCount int // failed logins in the last 24h
	Failed      []FailedLogin
	FailedErr   string

	Firewall Firewall

	Logins    []Login
	LoginsErr string

	AutoUpdates AutoUpdates
}

// Collector gathers the security snapshot.
type Collector struct {
	SysRoot  string // default "/" (selinuxfs below sys/fs/selinux)
	EtcRoot  string // default "/"
	Run      execx.Runner
	Firewall FirewallReader
}

// Collect runs all probes concurrently. It never fails as a whole.
func (c *Collector) Collect(ctx context.Context) (Snapshot, error) {
	var s Snapshot
	run := c.Run
	if run == nil {
		run = execx.OS{}
	}
	s.SELinux = ReadSELinux(c.SysRoot, c.EtcRoot)

	var wg sync.WaitGroup
	wg.Add(5)
	go func() {
		defer wg.Done()
		out, errText := journal(ctx, run, AVCArgs)
		if errText != "" {
			s.AVCErr = errText
			return
		}
		s.AVCCount, s.AVCs = ParseAVC(out, Keep)
	}()
	go func() {
		defer wg.Done()
		out, errText := journal(ctx, run, FailedArgs)
		if errText != "" {
			s.FailedErr = errText
			return
		}
		s.FailedCount, s.Failed = ParseFailed(out, Keep)
	}()
	go func() {
		defer wg.Done()
		if c.Firewall == nil {
			s.Firewall.Err = NotAvailable
			return
		}
		fw, err := c.Firewall.ReadFirewall(ctx)
		if err != nil {
			fw.Err = DBusErrText(err)
		}
		s.Firewall = fw
	}()
	go func() {
		defer wg.Done()
		s.Logins, s.LoginsErr = ReadLogins(ctx, run, LoginKeep)
	}()
	go func() {
		defer wg.Done()
		s.AutoUpdates = ReadAutoUpdates(ctx, run)
	}()
	wg.Wait()
	return s, nil
}

// journal runs journalctl and maps failures: exit 1 without output is "no
// matches" (grep mode); an unprivileged view of the journal is NeedsPriv.
func journal(ctx context.Context, run execx.Runner, args []string) ([]byte, string) {
	res, err := run.Run(ctx, "journalctl", args...)
	if err != nil {
		if ctx.Err() != nil {
			return nil, "timed out"
		}
		return nil, NotAvailable
	}
	if journalDenied(res.Stderr) {
		return nil, NeedsPriv
	}
	if res.ExitCode != 0 && len(bytes.TrimSpace(res.Stdout)) == 0 {
		if res.ExitCode == 1 && strings.TrimSpace(string(res.Stderr)) == "" {
			// No matches. Limitation: for the AVC query this is also what
			// journalctl reports when journald does not collect audit
			// records at all (audit disabled, or auditd keeps them to
			// itself), so an AVC count of 0 can mean "not collected".
			return nil, "" // no matches
		}
		if s := firstLine(string(res.Stderr)); s != "" {
			return nil, s
		}
	}
	return res.Stdout, ""
}

// NewModule polls on the security interval (default 5 minutes).
func NewModule(c *core.Ctx) core.Component {
	col := &Collector{Run: c.Run, Firewall: DBusFirewall{}}
	return &core.Poller[Snapshot]{
		Key: Key, Every: core.Seconds(c.Config.Refresh.Security), Timeout: 30 * time.Second, Store: c.Store, Fn: col.Collect,
	}
}

// ModeColor colours a SELinux mode.
func ModeColor(th *ui.Theme, mode string) lipgloss.Color {
	switch mode {
	case ModeEnforcing:
		return th.Ok
	case ModePermissive:
		return th.Warn
	case ModeDisabled:
		return th.Crit
	}
	return th.Muted
}

// CountColor is Ok for 0, Warn below crit, Crit at or above it.
func CountColor(th *ui.Theme, n, crit int) lipgloss.Color {
	switch {
	case n <= 0:
		return th.Ok
	case n >= crit:
		return th.Crit
	}
	return th.Warn
}

// ModeText capitalises a SELinux mode ("Enforcing").
func ModeText(mode string) string {
	if mode == "" {
		return "unknown"
	}
	return strings.ToUpper(mode[:1]) + mode[1:]
}

// FirewallLine summarises firewalld in one styled line.
func FirewallLine(th *ui.Theme, fw Firewall) string {
	switch {
	case fw.Err != "":
		return th.Dim(fw.Err)
	case fw.State != "RUNNING":
		return th.C(th.Crit).Bold(true).Render(strings.ToLower(or(fw.State, "stopped")))
	case fw.Panic:
		return th.C(th.Crit).Bold(true).Render("PANIC MODE")
	}
	return th.C(th.Ok).Render(or(fw.DefaultZone, "running")) + th.Dim(fmt.Sprintf(" · %d active zone%s", len(fw.Zones), plural(len(fw.Zones))))
}

func plural(n int) string {
	if n == 1 {
		return ""
	}
	return "s"
}

// CountText renders "4" in its level colour, or the error text dimmed.
func CountText(th *ui.Theme, n int, errText string, crit int) string {
	if errText != "" {
		return th.Dim(errText)
	}
	return th.C(CountColor(th, n, crit)).Bold(n > 0).Render(fmt.Sprint(n))
}

// DashTile shows SELinux, AVC and failed-login counts and the firewall.
func DashTile(c *core.Ctx) core.DashTile {
	return core.DashTile{Title: "Security", Body: func(w, h int) string { return TileBody(c, w, h) }}
}

// TileBody renders the dashboard tile body.
func TileBody(c *core.Ctx, w, h int) string {
	th := c.Theme
	it, ok := core.Get[Snapshot](c.Store, Key)
	if !ok {
		return ui.FitBlock(th.Dim("checking…"), w, h)
	}
	s := it.Value
	lines := []string{
		th.Dim("SELinux   ") + th.C(ModeColor(th, s.SELinux.Mode)).Bold(s.SELinux.Mode != ModeEnforcing).Render(ModeText(s.SELinux.Mode)),
		th.Dim("AVC 24h   ") + CountText(th, s.AVCCount, s.AVCErr, 20),
		th.Dim("Failed    ") + CountText(th, s.FailedCount, s.FailedErr, 10) + th.Dim(" logins 24h"),
		th.Dim("Firewall  ") + FirewallLine(th, s.Firewall),
	}
	return ui.FitBlock(strings.Join(lines, "\n"), w, h)
}
