// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 UncleJS

package security

import (
	"bufio"
	"bytes"
	"context"
	"regexp"
	"strings"
	"time"

	"github.com/UncleJS/tool_osTUI/internal/execx"
	"github.com/UncleJS/tool_osTUI/internal/ui"
)

// Login history command lines.
var (
	WtmpdbArgs = []string{"last", "-n", "200", "--time-format", "iso"}
	LastArgs   = []string{"--time-format", "iso", "-w", "-n", "200"}
)

// Login is one entry of the login history.
type Login struct {
	User     string
	TTY      string
	Host     string
	Time     time.Time
	End      time.Time // zero when still logged in / down / crash
	Status   string    // "still logged in", "down", "crash", "gone", "" (ended)
	Duration string    // "(00:05)" contents
}

// Active reports whether the session is still open.
func (l Login) Active() bool { return strings.HasPrefix(l.Status, "still") }

const isoTS = `\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d(?:[+-]\d\d:?\d\d|Z)`

var (
	lastRe  = regexp.MustCompile(`^(\S+)\s+(.*?)\s+(\S+)\s+(` + isoTS + `)\s*(.*)$`)
	endRe   = regexp.MustCompile(`^-\s+(` + isoTS + `|\S+)`)
	durRe   = regexp.MustCompile(`\(([^)]*)\)\s*$`)
	skipUsr = map[string]bool{"reboot": true, "shutdown": true, "runlevel": true}
)

func parseISO(s string) time.Time {
	for _, l := range []string{time.RFC3339, "2006-01-02T15:04:05-0700"} {
		if t, err := time.Parse(l, s); err == nil {
			return t
		}
	}
	return time.Time{}
}

// ParseLast parses `last --time-format iso` / `wtmpdb last` output, newest
// first, skipping reboot records and tmux pseudo-sessions.
func ParseLast(b []byte, keep int) []Login {
	var out []Login
	sc := bufio.NewScanner(bytes.NewReader(b))
	for sc.Scan() {
		m := lastRe.FindStringSubmatch(strings.TrimRight(sc.Text(), " "))
		if m == nil || skipUsr[m[1]] {
			continue
		}
		// User, tty and host come from wtmp; a remote host name is chosen by
		// whoever controls its DNS, so neutralise control characters.
		l := Login{User: ui.Sanitize(m[1]), TTY: ui.Sanitize(strings.TrimSpace(m[2])), Host: ui.Sanitize(m[3]), Time: parseISO(m[4])}
		if strings.HasPrefix(l.TTY, "tmux(") {
			continue
		}
		rest := strings.TrimSpace(m[5])
		if d := durRe.FindStringSubmatch(rest); d != nil {
			l.Duration = d[1]
		}
		switch {
		case strings.HasPrefix(rest, "still"):
			l.Status = "still logged in"
		case strings.HasPrefix(rest, "gone"):
			// "gone - no logout": the session's process is gone but no
			// logout was recorded, so there is no end time.
			l.Status = "gone"
		case endRe.MatchString(rest):
			e := endRe.FindStringSubmatch(rest)[1]
			if t := parseISO(e); !t.IsZero() {
				l.End = t
			} else {
				l.Status = e
			}
		}
		out = append(out, l)
		if keep > 0 && len(out) >= keep {
			break
		}
	}
	return out
}

// ReadLogins runs wtmpdb (if installed) or last.
func ReadLogins(ctx context.Context, run execx.Runner, keep int) ([]Login, string) {
	name, args := "last", LastArgs
	if run.LookPath("wtmpdb") {
		name, args = "wtmpdb", WtmpdbArgs
	}
	res, err := run.Run(ctx, name, args...)
	if err != nil {
		return nil, NotAvailable
	}
	if res.ExitCode != 0 && len(res.Stdout) == 0 {
		if s := strings.TrimSpace(string(res.Stderr)); strings.Contains(s, "ermission denied") {
			return nil, NeedsPriv
		} else if s != "" {
			return nil, firstLine(s)
		}
		return nil, NotAvailable
	}
	return ParseLast(res.Stdout, keep), ""
}

// AutoUpdates describes unattended update configuration.
type AutoUpdates struct {
	Timer      string // enabled dnf-automatic timer unit, "" if none
	TimerState string // its is-enabled state, or "not installed"
	Gnome      string // "on" | "off" | "" (unknown) for GNOME Software downloads
	GnomeApply string // allow-updates
}

// Timers checked for dnf automatic updates.
var Timers = []string{"dnf5-automatic.timer", "dnf-automatic.timer", "dnf-automatic-install.timer"}

// Summary is a short human description.
func (a AutoUpdates) Summary() string {
	var parts []string
	if a.Timer != "" {
		parts = append(parts, a.Timer+" "+a.TimerState)
	} else {
		parts = append(parts, "dnf-automatic "+or(a.TimerState, "unknown"))
	}
	switch a.Gnome {
	case "on":
		parts = append(parts, "GNOME Software downloads updates")
	case "off":
		parts = append(parts, "GNOME Software auto-download off")
	}
	return strings.Join(parts, " · ")
}

// Enabled reports whether any automatic update mechanism is on.
func (a AutoUpdates) Enabled() bool { return a.Timer != "" || a.Gnome == "on" }

// ReadAutoUpdates queries systemctl is-enabled and gsettings.
func ReadAutoUpdates(ctx context.Context, run execx.Runner) AutoUpdates {
	var a AutoUpdates
	args := append([]string{"is-enabled"}, Timers...)
	res, err := run.Run(ctx, "systemctl", args...)
	if err != nil {
		a.TimerState = NotAvailable
	} else {
		a.Timer, a.TimerState = ParseIsEnabled(res.Stdout)
	}
	if run.LookPath("gsettings") {
		a.Gnome = gsettingBool(ctx, run, "download-updates")
		a.GnomeApply = gsettingBool(ctx, run, "allow-updates")
	}
	return a
}

// ParseIsEnabled maps `systemctl is-enabled t1 t2 t3` output to the first
// enabled timer, or the best state seen ("disabled" beats "not installed").
func ParseIsEnabled(b []byte) (timer, state string) {
	lines := strings.Split(strings.TrimSpace(string(b)), "\n")
	state = "not installed"
	for i, l := range lines {
		l = strings.TrimSpace(l)
		if i >= len(Timers) {
			break
		}
		switch l {
		case "enabled", "enabled-runtime":
			return Timers[i], "enabled"
		case "disabled", "masked", "masked-runtime", "indirect", "generated", "transient":
			state = l
		}
	}
	return "", state
}

func gsettingBool(ctx context.Context, run execx.Runner, key string) string {
	res, err := run.Run(ctx, "gsettings", "get", "org.gnome.software", key)
	if err != nil || res.ExitCode != 0 {
		return ""
	}
	switch strings.TrimSpace(string(res.Stdout)) {
	case "true":
		return "on"
	case "false":
		return "off"
	}
	return ""
}

func firstLine(s string) string {
	s, _, _ = strings.Cut(strings.TrimSpace(s), "\n")
	return s
}
