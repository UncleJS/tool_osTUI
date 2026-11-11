// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 UncleJS

package systemd

import (
	"fmt"
	"strings"
	"time"

	"github.com/UncleJS/tool_osTUI/internal/core"
	"github.com/UncleJS/tool_osTUI/internal/timefmt"
	"github.com/UncleJS/tool_osTUI/internal/ui"
)

// DashTile is the dashboard summary tile.
func DashTile(c *core.Ctx) core.DashTile {
	return core.DashTile{Title: "systemd", Body: func(w, h int) string { return tileBody(c, w, h, time.Now()) }}
}

// RebootBadge returns the dashboard header badge: "reboot needed: kernel",
// "reboot needed: glibc" or "reboot needed", else "".
func RebootBadge(c *core.Ctx) func() string {
	return func() string {
		it, ok := core.Get[Snapshot](c.Store, Key)
		if !ok {
			return ""
		}
		return BadgeText(it.Value.Reboot)
	}
}

// BadgeText is the short reboot badge for r.
func BadgeText(r Reboot) string {
	switch {
	case !r.Needed:
		return ""
	case r.Kernel:
		return "reboot needed: kernel"
	case len(r.Packages) > 0:
		s := PackageName(r.Packages[0])
		if len(r.Packages) > 1 {
			s += fmt.Sprintf(" +%d", len(r.Packages)-1)
		}
		return "reboot needed: " + s
	default:
		return "reboot needed"
	}
}

// Relative renders "in 5m" or "3h 2m ago" for t relative to now.
func Relative(now, t time.Time) string {
	if t.IsZero() {
		return "-"
	}
	if t.After(now) {
		return "in " + timefmt.Duration(t.Sub(now))
	}
	return timefmt.Ago(now, t)
}

// BootString renders the boot total ("41.3s", "1m 2s") or the reason it is
// unknown.
func BootString(b Boot) string {
	if !b.Finished {
		if b.Err != "" {
			return b.Err
		}
		return "n/a"
	}
	return FormatDur(b.Total)
}

// FormatDur renders short durations with sub-second precision.
func FormatDur(d time.Duration) string {
	if d < time.Second {
		return fmt.Sprintf("%dms", d.Milliseconds())
	}
	if d < time.Minute {
		return fmt.Sprintf("%.1fs", d.Seconds())
	}
	return fmt.Sprintf("%dm %ds", int(d.Minutes()), int(d.Seconds())%60)
}

func tileBody(c *core.Ctx, w, h int, now time.Time) string {
	th := c.Theme
	it, ok := core.Get[Snapshot](c.Store, Key)
	if !ok {
		return ui.FitBlock(th.Dim("collecting…"), w, h)
	}
	s := it.Value
	sys, usr := s.FailedCount()
	count := func(n int, errStr string) string {
		switch {
		case errStr != "" && n == 0:
			return th.C(th.Warn).Render("n/a")
		case n > 0:
			return th.C(th.Crit).Bold(true).Render(fmt.Sprint(n))
		default:
			return th.C(th.Ok).Render("0")
		}
	}
	sep := th.Dim(" · ")
	lines := []string{th.Dim("failed ") + count(sys, s.SystemErr) + th.Dim(" system") + sep + count(usr, s.UserErr) + th.Dim(" user")}
	if len(s.Failed) > 0 {
		names := make([]string, 0, len(s.Failed))
		for _, u := range s.Failed {
			names = append(names, u.Name)
		}
		lines = append(lines, th.C(th.Crit).Render(strings.Join(names, ", ")))
	}
	if t, ok := s.NextTimer(now); ok {
		lines = append(lines, th.Dim("next ")+th.S().Render(strings.TrimSuffix(t.Unit, ".timer"))+" "+th.C(th.Info).Render(Relative(now, t.Next)))
	} else {
		lines = append(lines, th.Dim("next timer: none"))
	}
	boot := th.Dim("boot ") + th.S().Render(BootString(s.Boot))
	if s.Reboot.Needed {
		boot += sep + th.C(th.Warn).Bold(true).Render("reboot needed")
	}
	lines = append(lines, boot)
	if it.Err != nil && len(lines) < h {
		lines = append(lines, th.C(th.Crit).Render(it.Err.Error()))
	}
	return ui.FitBlock(strings.Join(lines, "\n"), w, h)
}
