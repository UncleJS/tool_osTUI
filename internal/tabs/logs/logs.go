// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 UncleJS

// Package logs is the journal reader tab: a filterable, followable list of
// journal entries with a per-entry detail view.
package logs

import (
	"context"
	"sort"
	"strings"
	"time"

	"github.com/charmbracelet/bubbles/textinput"
	"github.com/charmbracelet/bubbles/viewport"
	tea "github.com/charmbracelet/bubbletea"

	"github.com/UncleJS/tool_osTUI/internal/collect/journal"
	"github.com/UncleJS/tool_osTUI/internal/core"
)

const (
	queryTimeout = 15 * time.Second
	tickEvery    = time.Second
	followEvery  = 2 * time.Second
	// visibleFor: the tab counts as visible this long after its last View.
	visibleFor = 2500 * time.Millisecond
	// maxKeep bounds memory while following.
	maxKeep  = 10000
	flashFor = 4 * time.Second
)

type mode int

const (
	modeList mode = iota
	modeDetail
	modeLevels
	modeUnit
	modeSearch
)

// presets cycled with "p": ≤err, ≤warning, ≤info, all.
var presets = []journal.Levels{journal.UpTo(3), journal.UpTo(4), journal.UpTo(6), journal.AllLevels}

// Tab is the Logs tab.
type Tab struct {
	c      *core.Ctx
	q      journal.Query // active filters (AfterCursor is never set here)
	follow bool

	raw  []journal.Entry // fetched entries, oldest first
	rows []int           // indices into raw that pass q.Match
	cur  int             // cursor into rows
	off  int             // first visible row
	page int             // visible list rows at the last View

	rawKey    string // q.ServerKey() of raw
	gen       int    // generation of the latest full query
	loaded    bool   // a full query has finished at least once
	loading   bool
	polling   bool
	ticking   bool
	lastPoll  time.Time
	lastView  time.Time
	truncated bool // the last full query hit the limit
	warn      string
	err       error
	took      time.Duration
	at        time.Time
	flash     string
	flashAt   time.Time

	mode    mode
	pending journal.Levels // level picker selection before it is applied
	input   textinput.Model
	vp      viewport.Model
	detail  journal.Entry // entry shown in the detail view
	detailW int           // width the detail content was built for (-1 = rebuild)
}

type resultMsg struct {
	tab     *Tab
	gen     int
	follow  bool
	key     string
	entries []journal.Entry
	warn    string
	err     error
	took    time.Duration
}

type tickMsg struct{ tab *Tab }

// NewTab creates the Logs tab. Defaults: system scope, all levels, last hour.
func NewTab(c *core.Ctx) core.Tab {
	ti := textinput.New()
	ti.CharLimit = 200
	return &Tab{
		c:     c,
		q:     journal.Query{Scope: journal.System, Levels: journal.AllLevels, Since: journal.Last1h, Limit: journal.DefaultLimit},
		input: ti,
		vp:    viewport.New(0, 0),
	}
}

func (t *Tab) Title() string { return "Logs" }

// Capturing is true while the level picker or a text input is open.
func (t *Tab) Capturing() bool {
	return t.mode == modeLevels || t.mode == modeUnit || t.mode == modeSearch
}

// Help lists the keys for the current mode.
func (t *Tab) Help() []core.KeyHelp {
	switch t.mode {
	case modeDetail:
		return []core.KeyHelp{{Key: "j/k ↑↓ pgup/pgdn", Desc: "scroll"}, {Key: "g/G", Desc: "top/bottom"}, {Key: "esc", Desc: "close details"}}
	case modeLevels:
		return []core.KeyHelp{{Key: "0-7", Desc: "toggle level"}, {Key: "a", Desc: "all"}, {Key: "p", Desc: "preset"}, {Key: "enter", Desc: "apply"}, {Key: "esc", Desc: "cancel"}}
	case modeUnit, modeSearch:
		return []core.KeyHelp{{Key: "enter", Desc: "apply (empty clears)"}, {Key: "esc", Desc: "cancel"}}
	}
	return []core.KeyHelp{
		{Key: "↑↓ j/k pgup/pgdn g/G", Desc: "move"},
		{Key: "enter", Desc: "details"},
		{Key: "/", Desc: "search"},
		{Key: "U", Desc: "unit"},
		{Key: "L", Desc: "pick levels (0-7)"},
		{Key: "+/-", Desc: "max level up/down"},
		{Key: "p", Desc: "level preset"},
		{Key: "s", Desc: "system/user"},
		{Key: "T", Desc: "time range"},
		{Key: "f", Desc: "follow"},
		{Key: "x", Desc: "clear unit+search"},
		{Key: "R", Desc: "re-run query"},
	}
}

// Init does nothing: the first query and the tick start once the tab is
// activated (see Activated).
func (t *Tab) Init() tea.Cmd { return nil }

// Activated runs when the tab becomes the active one: it counts as shown,
// starts the first query (or a follow poll) and restarts the tick, which
// stops on its own while the tab is hidden.
func (t *Tab) Activated() tea.Cmd {
	t.lastView = time.Now()
	return tea.Batch(t.maybeRun(), t.ensureTick())
}

// ensureTick starts the 1 s tick while the tab is visible and there is work
// for it (the first query or following).
func (t *Tab) ensureTick() tea.Cmd {
	if t.ticking || !t.visible() || (t.loaded && !t.follow) {
		return nil
	}
	t.ticking = true
	tab := t
	return tea.Tick(tickEvery, func(time.Time) tea.Msg { return tickMsg{tab: tab} })
}

func (t *Tab) visible() bool { return !t.lastView.IsZero() && time.Since(t.lastView) < visibleFor }

// Update handles results, ticks, broadcasts and (when active) keys.
func (t *Tab) Update(msg tea.Msg) tea.Cmd {
	switch m := msg.(type) {
	case resultMsg:
		if m.tab != t {
			return nil
		}
		return t.onResult(m)
	case tickMsg:
		if m.tab != t {
			return nil
		}
		t.ticking = false
		if !t.visible() {
			return nil // hidden: stop until Activated restarts it
		}
		return tea.Batch(t.maybeRun(), t.ensureTick())
	case core.RefreshMsg:
		if t.visible() {
			return t.runQuery()
		}
		return nil
	case core.ThemeChangedMsg:
		t.detailW = -1
		return nil
	case tea.KeyMsg:
		cmd := t.handleKey(m)
		if !t.loaded && !t.loading {
			cmd = tea.Batch(cmd, t.runQuery())
		}
		return cmd
	}
	if t.mode == modeUnit || t.mode == modeSearch {
		var cmd tea.Cmd
		t.input, cmd = t.input.Update(msg)
		return cmd
	}
	return nil
}

// maybeRun starts the first query or a follow poll while the tab is visible.
func (t *Tab) maybeRun() tea.Cmd {
	if !t.visible() {
		return nil
	}
	if !t.loaded {
		if !t.loading {
			return t.runQuery()
		}
		return nil
	}
	if t.follow && !t.loading && !t.polling && time.Since(t.lastPoll) >= followEvery-100*time.Millisecond {
		return t.poll()
	}
	return nil
}

// runQuery starts a full query for the current filters.
func (t *Tab) runQuery() tea.Cmd {
	t.gen++
	t.loading = true
	q := t.q
	q.AfterCursor = ""
	return t.fetch(q, false)
}

// poll fetches entries after the newest one we have.
func (t *Tab) poll() tea.Cmd {
	if len(t.raw) == 0 {
		t.lastPoll = time.Now()
		return t.runQuery()
	}
	t.polling = true
	t.lastPoll = time.Now()
	q := t.q
	q.AfterCursor = t.raw[len(t.raw)-1].Cursor
	return t.fetch(q, true)
}

func (t *Tab) fetch(q journal.Query, follow bool) tea.Cmd {
	tab, gen, run, key := t, t.gen, t.c.Run, q.ServerKey()
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), queryTimeout)
		defer cancel()
		start := time.Now()
		entries, warn, err := journal.Fetch(ctx, run, q)
		return resultMsg{tab: tab, gen: gen, follow: follow, key: key, entries: entries, warn: warn, err: err, took: time.Since(start)}
	}
}

func (t *Tab) onResult(m resultMsg) tea.Cmd {
	if m.follow {
		t.polling = false
		if m.gen != t.gen {
			return nil
		}
		if m.err != nil {
			t.err = m.err
			return nil
		}
		t.err = nil
		if m.warn != "" {
			t.warn = m.warn
		}
		if len(m.entries) == 0 {
			return nil
		}
		t.appendEntries(m.entries)
		if len(m.entries) >= t.limit() {
			t.lastPoll = time.Time{} // more are waiting: poll again on the next tick
		}
		return nil
	}
	if m.gen != t.gen {
		return nil
	}
	t.loading, t.loaded = false, true
	t.err, t.warn, t.took, t.at = m.err, m.warn, m.took, time.Now()
	if m.err == nil {
		t.raw = m.entries
		t.rawKey = m.key
		t.truncated = len(m.entries) >= t.limit()
		t.refilter()
		t.cur = len(t.rows) - 1
		t.clamp()
	}
	return t.ensureTick()
}

func (t *Tab) limit() int {
	if t.q.Limit <= 0 {
		return journal.DefaultLimit
	}
	return t.q.Limit
}

// appendEntries adds followed entries, trims to maxKeep and keeps the
// cursor pinned to the newest entry if it was at the bottom.
func (t *Tab) appendEntries(add []journal.Entry) {
	atBottom := len(t.rows) == 0 || t.cur >= len(t.rows)-1
	sel := t.selectedRaw()
	start := len(t.raw)
	t.raw = append(t.raw, add...)
	if drop := len(t.raw) - maxKeep; drop > 0 {
		t.raw = append([]journal.Entry(nil), t.raw[drop:]...)
		sel -= drop
		t.truncated = true
		t.refilter()
	} else {
		t.filterFrom(start)
	}
	if atBottom {
		t.cur = len(t.rows) - 1
	} else {
		t.cur = t.rowAtOrAfter(sel)
	}
	t.clamp()
}

// refilter recomputes rows from raw with the client-side filters.
func (t *Tab) refilter() {
	t.rows = t.rows[:0]
	t.filterFrom(0)
}

// filterFrom appends the matching raw indices from start on to rows.
func (t *Tab) filterFrom(start int) {
	lg := strings.ToLower(t.q.Grep)
	for i := start; i < len(t.raw); i++ {
		e := &t.raw[i]
		if t.q.Levels.Has(e.Priority) && (lg == "" || journal.MatchText(*e, lg)) {
			t.rows = append(t.rows, i)
		}
	}
}

func (t *Tab) selectedRaw() int {
	if t.cur < 0 || t.cur >= len(t.rows) {
		return -1
	}
	return t.rows[t.cur]
}

func (t *Tab) rowAtOrAfter(rawIdx int) int {
	return sort.SearchInts(t.rows, rawIdx)
}

func (t *Tab) clamp() {
	if t.cur >= len(t.rows) {
		t.cur = len(t.rows) - 1
	}
	if t.cur < 0 {
		t.cur = 0
	}
}

// apply re-runs the query when its server-side part changed, otherwise it
// only re-filters what is already loaded.
func (t *Tab) apply() tea.Cmd {
	if t.q.ServerKey() != t.rawKey || !t.loaded {
		return t.runQuery()
	}
	atBottom := len(t.rows) == 0 || t.cur >= len(t.rows)-1
	sel := t.selectedRaw()
	t.refilter()
	if atBottom || sel < 0 {
		t.cur = len(t.rows) - 1
	} else {
		t.cur = t.rowAtOrAfter(sel)
	}
	t.clamp()
	return nil
}

func (t *Tab) setFlash(s string) { t.flash, t.flashAt = s, time.Now() }

func (t *Tab) handleKey(k tea.KeyMsg) tea.Cmd {
	switch t.mode {
	case modeDetail:
		return t.detailKey(k)
	case modeLevels:
		return t.levelsKey(k)
	case modeUnit, modeSearch:
		return t.inputKey(k)
	}
	if t.navKey(k.String()) {
		return nil
	}
	switch k.String() {
	case "enter":
		if sel := t.selectedRaw(); sel >= 0 {
			t.mode, t.detail, t.detailW = modeDetail, t.raw[sel], -1
			t.vp.GotoTop()
		}
	case "L":
		t.mode, t.pending = modeLevels, t.q.Levels.Norm()
	case "+", "=":
		t.q.Levels = journal.UpTo(min(7, t.q.Levels.Max()+1))
		return t.apply()
	case "-", "_":
		t.q.Levels = journal.UpTo(max(0, t.q.Levels.Max()-1))
		return t.apply()
	case "p":
		t.q.Levels = nextPreset(t.q.Levels)
		return t.apply()
	case "s":
		if t.q.Scope == journal.System {
			t.q.Scope = journal.User
		} else {
			t.q.Scope = journal.System
		}
		return t.apply()
	case "T":
		t.q.Since = t.q.Since.Next()
		return t.apply()
	case "U":
		return t.openInput(modeUnit, "unit: ", t.q.Unit, "e.g. sshd.service (empty = any)")
	case "/":
		return t.openInput(modeSearch, "search: ", t.q.Grep, "text in message, identifier or unit")
	case "f":
		t.follow = !t.follow
		if t.follow {
			t.setFlash("follow on")
			t.lastPoll = time.Time{}
			t.cur = len(t.rows) - 1
			t.clamp()
			return tea.Batch(t.maybeRun(), t.ensureTick())
		}
		t.setFlash("follow off")
	case "x":
		if t.q.Unit == "" && t.q.Grep == "" {
			return nil
		}
		t.q.Unit, t.q.Grep = "", ""
		return t.apply()
	case "R":
		return t.runQuery()
	}
	return nil
}

func nextPreset(l journal.Levels) journal.Levels {
	l = l.Norm()
	for i, p := range presets {
		if p == l {
			return presets[(i+1)%len(presets)]
		}
	}
	return presets[0]
}

// navKey mirrors ui.Table navigation. It reports whether k was consumed.
func (t *Tab) navKey(k string) bool {
	page := max(1, t.page-1)
	switch k {
	case "up", "k":
		t.cur--
	case "down", "j":
		t.cur++
	case "pgup", "ctrl+u", "b":
		t.cur -= page
	case "pgdown", "ctrl+d", " ":
		t.cur += page
	case "home", "g":
		t.cur = 0
	case "end", "G":
		t.cur = len(t.rows) - 1
	default:
		return false
	}
	t.clamp()
	return true
}

func (t *Tab) levelsKey(k tea.KeyMsg) tea.Cmd {
	s := k.String()
	switch {
	case s == "esc":
		t.mode = modeList
	case s == "enter" || s == "L":
		t.mode = modeList
		t.q.Levels = t.pending
		return t.apply()
	case s == "a":
		t.pending = journal.AllLevels
	case s == "p":
		t.pending = nextPreset(t.pending)
	case len(s) == 1 && s[0] >= '0' && s[0] <= '7':
		next := t.pending.Toggle(int(s[0] - '0'))
		if next == 0 {
			t.setFlash("at least one level must stay selected")
			return nil
		}
		t.pending = next
	}
	return nil
}

func (t *Tab) openInput(m mode, prompt, value, placeholder string) tea.Cmd {
	t.mode = m
	t.input.Prompt = prompt
	t.input.Placeholder = placeholder
	t.input.SetValue(value)
	t.input.CursorEnd()
	return t.input.Focus()
}

func (t *Tab) inputKey(k tea.KeyMsg) tea.Cmd {
	switch k.String() {
	case "esc":
		t.input.Blur()
		t.mode = modeList
		return nil
	case "enter":
		v := strings.TrimSpace(t.input.Value())
		t.input.Blur()
		if t.mode == modeUnit {
			t.q.Unit = v
		} else {
			t.q.Grep = v
		}
		t.mode = modeList
		return t.apply()
	}
	var cmd tea.Cmd
	t.input, cmd = t.input.Update(k)
	return cmd
}

func (t *Tab) detailKey(k tea.KeyMsg) tea.Cmd {
	switch k.String() {
	case "esc", "enter", "backspace":
		t.mode = modeList
		return nil
	case "g", "home":
		t.vp.GotoTop()
		return nil
	case "G", "end":
		t.vp.GotoBottom()
		return nil
	}
	var cmd tea.Cmd
	t.vp, cmd = t.vp.Update(k)
	return cmd
}
