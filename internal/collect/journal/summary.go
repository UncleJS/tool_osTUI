// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 UncleJS

package journal

import (
	"bytes"
	"context"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/UncleJS/tool_osTUI/internal/core"
	"github.com/UncleJS/tool_osTUI/internal/execx"
	"github.com/UncleJS/tool_osTUI/internal/ui"
)

// SummaryKey is the store key of the 24h Summary.
const SummaryKey = "journal.summary"

// SummaryCap bounds each summary query (-n). Output is one short line per
// entry, so even the cap is cheap; Capped reports that it was hit.
const SummaryCap = 200000

// Offender is an identifier and its error count.
type Offender struct {
	Name  string
	Count int
}

// Summary counts the last 24h of the journal.
type Summary struct {
	Errors   int        // priority <= 3 (err and above)
	Warnings int        // priority 4
	Top      []Offender // up to 3 identifiers with the most errors
	Capped   bool       // a query hit SummaryCap; counts are lower bounds
	Note     string     // permission note, "" when the full journal is readable
}

// Summary query arguments: `-o cat --output-fields=X` prints one value per
// entry, which is far cheaper than JSON for tens of thousands of entries.
var (
	summaryPrioArgs  = []string{"-p", "warning", "--since=-24h", "-o", "cat", "--output-fields=PRIORITY", "--no-pager", "-n", strconv.Itoa(SummaryCap)}
	summaryIdentArgs = []string{"-p", "err", "--since=-24h", "-o", "cat", "--output-fields=SYSLOG_IDENTIFIER", "--no-pager", "-n", strconv.Itoa(SummaryCap)}
)

// Summarize collects the 24h summary with two cheap journalctl calls.
func Summarize(ctx context.Context, r execx.Runner) (Summary, error) {
	var s Summary
	res, err := r.Run(ctx, "journalctl", summaryPrioArgs...)
	if err != nil {
		return s, err
	}
	s.Note = PermissionNote(res.Stderr)
	if res.ExitCode != 0 && len(bytes.TrimSpace(res.Stdout)) == 0 && s.Note == "" {
		return s, fmt.Errorf("journalctl exited %d: %s", res.ExitCode, firstLine(res.Stderr))
	}
	n := 0
	s.Errors, s.Warnings, n = CountPriorities(res.Stdout)
	s.Capped = n >= SummaryCap

	res, err = r.Run(ctx, "journalctl", summaryIdentArgs...)
	if err != nil {
		return s, err
	}
	if s.Note == "" {
		s.Note = PermissionNote(res.Stderr)
	}
	s.Top, n = TopIdentifiers(res.Stdout, 3)
	s.Capped = s.Capped || n >= SummaryCap
	return s, nil
}

// CountPriorities counts err-and-above and warning lines in
// `-o cat --output-fields=PRIORITY` output; n is the number of lines.
func CountPriorities(out []byte) (errs, warns, n int) {
	for _, line := range bytes.Split(out, []byte("\n")) {
		line = bytes.TrimSpace(line)
		if len(line) != 1 || line[0] < '0' || line[0] > '7' {
			continue
		}
		n++
		switch p := int(line[0] - '0'); {
		case p <= 3:
			errs++
		case p == 4:
			warns++
		}
	}
	return errs, warns, n
}

// TopIdentifiers ranks the values of `-o cat --output-fields=X` output by
// count (ties by name) and returns the first k; n is the number of lines.
func TopIdentifiers(out []byte, k int) (top []Offender, n int) {
	counts := map[string]int{}
	if len(out) == 0 {
		return nil, 0
	}
	for _, line := range strings.Split(strings.TrimSuffix(string(out), "\n"), "\n") {
		n++ // every line is an entry, including empty values
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		counts[line]++
	}
	for name, c := range counts {
		top = append(top, Offender{Name: name, Count: c})
	}
	sort.Slice(top, func(i, j int) bool {
		if top[i].Count != top[j].Count {
			return top[i].Count > top[j].Count
		}
		return top[i].Name < top[j].Name
	})
	if len(top) > k {
		top = top[:k]
	}
	return top, n
}

// NewSummaryModule polls the summary every 60s.
func NewSummaryModule(c *core.Ctx) core.Component {
	run := c.Run
	return &core.Poller[Summary]{
		Key: SummaryKey, Every: 60 * time.Second, Timeout: 20 * time.Second, Store: c.Store,
		Fn: func(ctx context.Context) (Summary, error) { return Summarize(ctx, run) },
	}
}

// DashTile shows the 24h err/warn counts and the noisiest identifiers.
func DashTile(c *core.Ctx) core.DashTile {
	return core.DashTile{Title: "Journal 24h", Body: func(w, h int) string { return tileBody(c, w, h) }}
}

func tileBody(c *core.Ctx, w, h int) string {
	th := c.Theme
	it, ok := core.Get[Summary](c.Store, SummaryKey)
	if !ok {
		return th.Dim("reading journal…")
	}
	s := it.Value
	if it.Err != nil && s.Errors == 0 && s.Warnings == 0 && len(s.Top) == 0 {
		return th.C(th.Crit).Render(ui.Truncate("⚠ "+it.Err.Error(), w))
	}
	plus := ""
	if s.Capped {
		plus = "+"
	}
	errC, warnC := th.Ok, th.Ok
	if s.Errors > 0 {
		errC = th.Crit
	}
	if s.Warnings > 0 {
		warnC = th.Warn
	}
	lines := []string{
		th.C(errC).Bold(true).Render(fmt.Sprintf("%d%s err", s.Errors, plus)) + th.Dim("  ·  ") +
			th.C(warnC).Bold(true).Render(fmt.Sprintf("%d%s warn", s.Warnings, plus)),
	}
	var extra []string
	if it.Err != nil {
		extra = append(extra, th.C(th.Crit).Render("⚠ "+it.Err.Error()))
	}
	if s.Note != "" {
		extra = append(extra, th.C(th.Warn).Render("⚠ "+s.Note))
	}
	room := max(0, h-1-len(extra))
	numW := 0
	for _, o := range s.Top {
		numW = max(numW, len(strconv.Itoa(o.Count)))
	}
	for i, o := range s.Top {
		if i >= room {
			break
		}
		name := ui.PadRight(o.Name, max(1, w-numW-1))
		lines = append(lines, th.S().Render(name)+" "+th.C(th.Crit).Render(ui.PadLeft(strconv.Itoa(o.Count), numW)))
	}
	if len(s.Top) == 0 && room > 0 && it.Err == nil {
		lines = append(lines, th.Dim("no errors in the last 24h"))
	}
	lines = append(lines, extra...)
	if len(lines) > h && h > 0 {
		lines = lines[:h]
	}
	for i, l := range lines {
		lines[i] = ui.Truncate(l, w)
	}
	return strings.Join(lines, "\n")
}
