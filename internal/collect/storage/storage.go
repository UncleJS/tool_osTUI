// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 UncleJS

// Package storage collects per-disk I/O rates (/proc/diskstats), drive health
// (UDisks2 over D-Bus), btrfs allocation (/sys/fs/btrfs) and, on demand, the
// biggest directories in $HOME.
package storage

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/UncleJS/tool_osTUI/internal/core"
	"github.com/UncleJS/tool_osTUI/internal/ui"
)

// Key is the store key.
const Key = "storage"

// HealthEvery is how often UDisks2 is queried.
const HealthEvery = 5 * time.Minute

// Snapshot is one storage sample.
type Snapshot struct {
	Disks        []DiskIO
	TotalRead    float64 // bytes/s over all whole disks
	TotalWrite   float64
	ReadHistory  []float64
	WriteHistory []float64
	IOErr        string

	Btrfs    []BtrfsFS
	BtrfsErr string

	Health Health // At is zero until the first UDisks2 read
}

// Collector gathers the storage snapshot. Paths default to the real system.
type Collector struct {
	ProcRoot    string // default /proc
	SysBlock    string // default /sys/block
	BtrfsRoot   string // default /sys/fs/btrfs
	UDisks      UDisks
	HealthEvery time.Duration
	// FirstDelay separates the two readings of the first sample (default 500ms).
	FirstDelay time.Duration

	io     ioSampler
	have   bool
	health Health
	force  atomic.Bool
}

// ForceHealth makes the next collection re-read UDisks2.
func (c *Collector) ForceHealth() { c.force.Store(true) }

func or(s, def string) string {
	if s == "" {
		return def
	}
	return s
}

func (c *Collector) readIO() ([]DiskStat, map[string]bool, error) {
	b, err := os.ReadFile(filepath.Join(or(c.ProcRoot, "/proc"), "diskstats"))
	if err != nil {
		return nil, nil, err
	}
	return ParseDiskstats(b), listSysBlock(or(c.SysBlock, "/sys/block")), nil
}

// Collect samples I/O and btrfs every call and UDisks2 when due.
func (c *Collector) Collect(ctx context.Context) (Snapshot, error) {
	var s Snapshot
	stats, sysBlock, err := c.readIO()
	if err == nil && !c.have {
		c.io.sample(stats, sysBlock, time.Now())
		c.have = true
		delay := c.FirstDelay
		if delay <= 0 {
			delay = 500 * time.Millisecond
		}
		select {
		case <-ctx.Done():
			return s, ctx.Err()
		case <-time.After(delay):
		}
		stats, sysBlock, err = c.readIO()
	}
	if err != nil {
		s.IOErr = err.Error()
	} else {
		s.Disks, s.ReadHistory, s.WriteHistory = c.io.sample(stats, sysBlock, time.Now())
		for _, d := range s.Disks {
			s.TotalRead += d.ReadBps
			s.TotalWrite += d.WriteBps
		}
	}

	if s.Btrfs, err = ReadBtrfs(or(c.BtrfsRoot, DefaultBtrfsRoot), or(c.SysBlock, "/sys/block")); err != nil {
		s.BtrfsErr = err.Error()
	}

	every := c.HealthEvery
	if every <= 0 {
		every = HealthEvery
	}
	if c.force.Swap(false) || c.health.At.IsZero() || time.Since(c.health.At) >= every {
		if c.UDisks == nil {
			c.health = Health{Err: NotAvailable, At: time.Now()}
		} else {
			c.health = ReadHealth(ctx, c.UDisks)
		}
	}
	s.Health = c.health
	return s, nil
}

type module struct {
	poller *core.Poller[Snapshot]
	col    *Collector
}

func (m *module) Init() tea.Cmd { return m.poller.Init() }

func (m *module) Update(msg tea.Msg) tea.Cmd {
	if _, ok := msg.(core.RefreshMsg); ok {
		m.col.ForceHealth()
	}
	return m.poller.Update(msg)
}

// NewModule polls I/O on the medium interval and UDisks2 every 5 minutes
// (and on refresh).
func NewModule(c *core.Ctx) core.Component {
	col := &Collector{UDisks: DBusUDisks{}}
	return &module{col: col, poller: &core.Poller[Snapshot]{
		Key: Key, Every: core.Seconds(c.Config.Refresh.Medium), Timeout: 20 * time.Second, Store: c.Store, Fn: col.Collect,
	}}
}

// HealthColor maps a health string to a theme colour.
func HealthColor(th *ui.Theme, h string) lipgloss.Color {
	switch h {
	case HealthOK:
		return th.Ok
	case HealthWarn, HealthFailing:
		return th.Crit
	}
	return th.Muted
}

// DriveName is the short device name ("nvme0n1"), or the model.
func DriveName(d Drive) string {
	if d.Device != "" {
		return strings.TrimPrefix(d.Device, "/dev/")
	}
	if d.Model != "" {
		return d.Model
	}
	return filepath.Base(d.Path)
}

// DriveSummary is a one-line health summary such as
// "nvme0n1 OK · 10% used · 41°C".
func DriveSummary(th *ui.Theme, d Drive) string {
	parts := []string{th.S().Render(DriveName(d)) + " " + th.C(HealthColor(th, d.Health)).Bold(d.Health != HealthOK).Render(d.Health)}
	if d.PercentUsed >= 0 {
		parts = append(parts, th.C(th.Level(float64(d.PercentUsed))).Render(fmt.Sprintf("%d%% used", d.PercentUsed)))
	}
	if d.TempC > 0 {
		parts = append(parts, th.Dim(fmt.Sprintf("%.0f°C", d.TempC)))
	}
	if d.Health != HealthOK && len(d.Warnings) > 0 {
		parts = append(parts, th.C(th.Crit).Render(d.Warnings[0]))
	}
	return strings.Join(parts, th.Dim(" · "))
}

// DashTile shows the total read/write rate, a sparkline and drive health.
func DashTile(c *core.Ctx) core.DashTile {
	return core.DashTile{Title: "Disk I/O & health", Body: func(w, h int) string { return TileBody(c, w, h) }}
}

// TileBody renders the dashboard tile body.
func TileBody(c *core.Ctx, w, h int) string {
	th := c.Theme
	it, ok := core.Get[Snapshot](c.Store, Key)
	if !ok {
		return ui.FitBlock(th.Dim("sampling…"), w, h)
	}
	s := it.Value
	var lines []string
	if s.IOErr != "" {
		lines = append(lines, th.C(th.Crit).Render("I/O: "+s.IOErr))
	} else {
		lines = append(lines, th.Dim("R ")+th.C(th.Info).Render(ui.Rate(s.TotalRead))+th.Dim("  W ")+th.C(th.Accent).Render(ui.Rate(s.TotalWrite)))
		sum := make([]float64, len(s.ReadHistory))
		for i := range sum {
			sum[i] = s.ReadHistory[i]
			if i < len(s.WriteHistory) {
				sum[i] += s.WriteHistory[i]
			}
		}
		lines = append(lines, ui.Sparkline(th, sum, w, 0, th.Info))
	}
	switch {
	case s.Health.At.IsZero():
		lines = append(lines, th.Dim("health: reading…"))
	case s.Health.Err != "":
		lines = append(lines, th.Dim("health: "+s.Health.Err))
	case len(s.Health.Drives) == 0:
		lines = append(lines, th.Dim("health: no drives"))
	default:
		for _, d := range s.Health.Drives {
			lines = append(lines, DriveSummary(th, d))
		}
	}
	return ui.FitBlock(strings.Join(lines, "\n"), w, h)
}
