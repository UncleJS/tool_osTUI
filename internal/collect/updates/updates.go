// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 UncleJS

// Package updates checks the pending updates of several sources (dnf,
// flatpak, firmware, container images), persists the result in
// updates.json and exposes it to the UI via the store.
package updates

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/UncleJS/tool_osTUI/internal/execx"
	"github.com/UncleJS/tool_osTUI/internal/state"
	"github.com/UncleJS/tool_osTUI/internal/timefmt"
)

// Key is the store key.
const Key = "updates"

// StateFile is the persisted state file name inside the state directory.
const StateFile = "updates.json"

// Source names, in display order.
const (
	SrcDNF        = "dnf"
	SrcFlatpak    = "flatpak"
	SrcFirmware   = "firmware"
	SrcContainers = "containers"
)

// Skip reasons.
const (
	SkipNotInstalled = "not installed"
	SkipPrivilege    = "n/a (needs privilege)"
)

// Item is one pending update.
type Item struct {
	Source   string `json:"source"`
	Name     string `json:"name"`
	From     string `json:"from,omitempty"`
	To       string `json:"to,omitempty"`
	Repo     string `json:"repo,omitempty"`
	Type     string `json:"type,omitempty"`
	Security bool   `json:"security,omitempty"`
}

// SourceResult is the outcome of checking one source.
type SourceResult struct {
	Name     string
	Count    int
	Security int
	Items    []Item
	// Checked is the time of the last successful check (zero: never).
	Checked time.Time
	// Err is the last check's error ("" = ok). On error the previous
	// counts and items are kept and Checked stays at the last success.
	Err string
	// Skipped explains why the source was not checked ("not installed", …).
	Skipped string
	// Note is non-fatal extra information (e.g. advisories unavailable).
	Note string
}

// Failed reports whether the last check of this source failed.
func (r SourceResult) Failed() bool { return r.Err != "" }

// Snapshot is the stored state of all sources.
type Snapshot struct {
	// Running is true while a check started by this process is in progress.
	Running bool
	// LastChecked is the end of the last check (zero: never).
	LastChecked time.Time
	Sources     []SourceResult
	// LoadErr is a problem reading or writing the state file.
	LoadErr string
}

// Source returns the result for a source name.
func (s Snapshot) Source(name string) (SourceResult, bool) {
	for _, r := range s.Sources {
		if r.Name == name {
			return r, true
		}
	}
	return SourceResult{}, false
}

// Total is the number of pending updates over all sources.
func (s Snapshot) Total() int {
	n := 0
	for _, r := range s.Sources {
		n += r.Count
	}
	return n
}

// SecurityTotal is the number of security advisories over all sources.
func (s Snapshot) SecurityTotal() int {
	n := 0
	for _, r := range s.Sources {
		n += r.Security
	}
	return n
}

// Items returns every pending item, in source order.
func (s Snapshot) Items() []Item {
	var out []Item
	for _, r := range s.Sources {
		out = append(out, r.Items...)
	}
	return out
}

// Source checks one update source.
type Source interface {
	Name() string
	// Check returns the result. An error means the check failed; a missing
	// tool or lacking privilege is reported via SourceResult.Skipped.
	Check(ctx context.Context, r execx.Runner) (SourceResult, error)
}

// DefaultSources returns the built-in sources in display order.
func DefaultSources() []Source {
	return []Source{DNF{}, Flatpak{}, Firmware{}, Containers{}}
}

// SourceNames returns the built-in source names in display order.
func SourceNames() []string {
	return []string{SrcDNF, SrcFlatpak, SrcFirmware, SrcContainers}
}

// Check runs all sources in parallel. prev (may be empty) supplies the last
// good values for sources whose check fails now.
func Check(ctx context.Context, r execx.Runner, srcs []Source, prev Snapshot) Snapshot {
	res := make([]SourceResult, len(srcs))
	var wg sync.WaitGroup
	for i, s := range srcs {
		wg.Add(1)
		go func(i int, s Source) {
			defer wg.Done()
			res[i] = runOne(ctx, r, s, prev)
		}(i, s)
	}
	wg.Wait()
	return Snapshot{LastChecked: time.Now().UTC(), Sources: res}
}

func runOne(ctx context.Context, r execx.Runner, s Source, prev Snapshot) (out SourceResult) {
	defer func() {
		if p := recover(); p != nil {
			out = failed(s.Name(), fmt.Errorf("internal error: %v", p), prev)
		}
	}()
	sr, err := s.Check(ctx, r)
	if err != nil {
		if errors.Is(err, execx.ErrNotInstalled) {
			return SourceResult{Name: s.Name(), Skipped: SkipNotInstalled, Checked: time.Now().UTC()}
		}
		return failed(s.Name(), err, prev)
	}
	sr.Name = s.Name()
	if sr.Skipped == "" {
		sr.Count = len(sr.Items)
	}
	sr.Checked = time.Now().UTC()
	return sr
}

func failed(name string, err error, prev Snapshot) SourceResult {
	sr := SourceResult{Name: name}
	if p, ok := prev.Source(name); ok && p.Skipped == "" {
		sr = p
		sr.Note = ""
	}
	sr.Name = name
	sr.Err = oneLine(err.Error())
	return sr
}

// CheckAndSave runs all default sources and saves the state file. The
// returned error is about saving; per-source errors are in the snapshot.
func CheckAndSave(ctx context.Context, r execx.Runner, p state.Paths) (Snapshot, error) {
	prev, _ := Load(p)
	snap := Check(ctx, r, DefaultSources(), prev)
	if err := Save(p, snap); err != nil {
		snap.LoadErr = err.Error()
		return snap, err
	}
	return snap, nil
}

// ---- persisted format ----

type fileState struct {
	LastCheckedUTC string       `json:"last_checked_UTC"`
	Sources        []fileSource `json:"sources"`
}

type fileSource struct {
	Name       string `json:"name"`
	Count      int    `json:"count"`
	Security   int    `json:"security"`
	Packages   []Item `json:"packages"`
	CheckedUTC string `json:"checked_UTC"`
	Error      string `json:"error"`
	Skipped    string `json:"skipped"`
	Note       string `json:"note,omitempty"`
}

func stamp(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return timefmt.UTC(t)
}

func unstamp(s string) time.Time {
	if s == "" {
		return time.Time{}
	}
	t, err := timefmt.ParseUTC(s)
	if err != nil {
		return time.Time{}
	}
	return t
}

func toFile(s Snapshot) fileState {
	f := fileState{LastCheckedUTC: stamp(s.LastChecked), Sources: []fileSource{}}
	for _, r := range s.Sources {
		items := r.Items
		if items == nil {
			items = []Item{}
		}
		f.Sources = append(f.Sources, fileSource{
			Name: r.Name, Count: r.Count, Security: r.Security, Packages: items,
			CheckedUTC: stamp(r.Checked), Error: r.Err, Skipped: r.Skipped, Note: r.Note,
		})
	}
	return f
}

func fromFile(f fileState) Snapshot {
	s := Snapshot{LastChecked: unstamp(f.LastCheckedUTC)}
	for _, r := range f.Sources {
		s.Sources = append(s.Sources, SourceResult{
			Name: r.Name, Count: r.Count, Security: r.Security, Items: r.Packages,
			Checked: unstamp(r.CheckedUTC), Err: r.Error, Skipped: r.Skipped, Note: r.Note,
		})
	}
	return s
}

// Load reads the state file. A missing file yields an empty snapshot.
func Load(p state.Paths) (Snapshot, error) {
	var f fileState
	if err := state.LoadJSON(p, StateFile, &f); err != nil {
		return Snapshot{}, err
	}
	return fromFile(f), nil
}

// Save writes the state file atomically.
func Save(p state.Paths, s Snapshot) error {
	return state.SaveJSON(p, StateFile, toFile(s))
}

// ---- small helpers shared by the sources ----

// oneLine squeezes a (possibly multi-line) message into one line.
func oneLine(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

// lastLine returns the last non-empty line of out, or "".
func lastLine(out []byte) string {
	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		if l := strings.TrimSpace(lines[i]); l != "" {
			return l
		}
	}
	return ""
}

// needsPrivilege recognises polkit/permission failures in command output.
func needsPrivilege(out []byte) bool {
	s := strings.ToLower(string(out))
	for _, k := range []string{"permission denied", "not authorized", "authorization", "polkit", "operation not permitted", "access denied"} {
		if strings.Contains(s, k) {
			return true
		}
	}
	return false
}

// cmdErr builds an error for a failed command from its stderr/stdout.
func cmdErr(name string, res execx.Result) error {
	msg := lastLine(res.Stderr)
	if msg == "" {
		msg = lastLine(res.Stdout)
	}
	if msg == "" {
		msg = "no output"
	}
	return fmt.Errorf("%s exited %d: %s", name, res.ExitCode, msg)
}

func sortItems(items []Item) {
	sort.SliceStable(items, func(i, j int) bool { return items[i].Name < items[j].Name })
}
