// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 UncleJS

package updates

import (
	"context"
	"fmt"
	"io"
	"os"
	"time"

	"github.com/UncleJS/tool_osTUI/internal/core"
	"github.com/UncleJS/tool_osTUI/internal/execx"
	"github.com/UncleJS/tool_osTUI/internal/timefmt"
)

// RunCLI is the headless `ostui check-updates` used by the systemd timer.
// It prints one line per source and returns 0, or 1 if every checked
// source failed (or the state file could not be saved).
func RunCLI(c *core.Ctx) int {
	ctx, cancel := context.WithTimeout(context.Background(), CheckTimeout)
	defer cancel()
	run := c.Run
	if run == nil {
		run = execx.OS{}
	}
	snap, err := CheckAndSave(ctx, run, c.Paths)
	return report(os.Stdout, os.Stderr, snap, err, time.Now())
}

func report(stdout, stderr io.Writer, snap Snapshot, saveErr error, now time.Time) int {
	ts := timefmt.Log(now) // log output stays in UTC
	failed, attempted := 0, 0
	for _, r := range snap.Sources {
		fmt.Fprintf(stdout, "%s %s\n", ts, SummaryLine(r))
		if r.Skipped != "" {
			continue
		}
		attempted++
		if r.Failed() {
			failed++
		}
	}
	code := 0
	if attempted > 0 && failed == attempted {
		code = 1
	}
	if saveErr != nil {
		fmt.Fprintf(stderr, "%s error: saving %s: %v\n", ts, StateFile, saveErr)
		code = 1
	}
	return code
}

// SummaryLine renders "dnf: 12 pending (3 security)" style text for a source.
func SummaryLine(r SourceResult) string {
	switch {
	case r.Skipped != "":
		return fmt.Sprintf("%s: skipped (%s)", r.Name, r.Skipped)
	case r.Failed():
		return fmt.Sprintf("%s: error: %s", r.Name, r.Err)
	}
	s := fmt.Sprintf("%s: %d pending", r.Name, r.Count)
	if r.Security > 0 {
		s += fmt.Sprintf(" (%d security)", r.Security)
	}
	if r.Note != "" {
		s += " — " + r.Note
	}
	return s
}
