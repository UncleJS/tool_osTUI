// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 UncleJS

// Package cpu samples total and per-core CPU utilisation from /proc/stat deltas.
package cpu

import (
	"context"
	"time"

	gcpu "github.com/shirou/gopsutil/v4/cpu"

	"github.com/UncleJS/tool_osTUI/internal/core"
)

// Key is the store key.
const Key = "cpu"

// HistoryLen is how many total-utilisation samples are kept for sparklines.
const HistoryLen = 240

// Snapshot is one CPU sample.
type Snapshot struct {
	Model   string
	Total   float64   // 0-100
	PerCore []float64 // 0-100, index = logical CPU
	History []float64 // recent Total values, oldest first
}

// Sampler keeps the previous counters between samples. It is used from one
// goroutine at a time (the Poller never overlaps collections).
type Sampler struct {
	prevTotal gcpu.TimesStat
	prevCores map[string]gcpu.TimesStat // keyed by TimesStat.CPU ("cpu0"…)
	have      bool
	hist      []float64
	model     string
	modelDone bool // /proc/cpuinfo was read once; do not retry every tick
}

// Sample reads counters and returns utilisation since the previous call.
// The first call takes two readings 250ms apart.
func (s *Sampler) Sample(ctx context.Context) (Snapshot, error) {
	if s.model == "" && !s.modelDone {
		if info, err := gcpu.InfoWithContext(ctx); err == nil {
			s.modelDone = true
			if len(info) > 0 {
				s.model = info[0].ModelName
			}
		}
	}
	if !s.have {
		if err := s.read(ctx, nil); err != nil {
			return Snapshot{}, err
		}
		select {
		case <-ctx.Done():
			return Snapshot{}, ctx.Err()
		case <-time.After(250 * time.Millisecond):
		}
	}
	var snap Snapshot
	if err := s.read(ctx, &snap); err != nil {
		return Snapshot{}, err
	}
	s.hist = append(s.hist, snap.Total)
	if len(s.hist) > HistoryLen {
		s.hist = s.hist[len(s.hist)-HistoryLen:]
	}
	snap.History = append([]float64(nil), s.hist...)
	snap.Model = s.model
	return snap, nil
}

func (s *Sampler) read(ctx context.Context, out *Snapshot) error {
	tot, err := gcpu.TimesWithContext(ctx, false)
	if err != nil {
		return err
	}
	cores, err := gcpu.TimesWithContext(ctx, true)
	if err != nil {
		return err
	}
	if out != nil && s.have && len(tot) > 0 {
		out.Total = Busy(s.prevTotal, tot[0])
		out.PerCore = perCore(s.prevCores, cores)
	}
	if len(tot) > 0 {
		s.prevTotal = tot[0]
	}
	s.prevCores = make(map[string]gcpu.TimesStat, len(cores))
	for _, c := range cores {
		s.prevCores[c.CPU] = c
	}
	s.have = true
	return nil
}

// perCore matches cores to the previous readings by CPU name (not slice
// position, which shifts when CPUs go offline or come online).
func perCore(prev map[string]gcpu.TimesStat, cores []gcpu.TimesStat) []float64 {
	out := make([]float64, len(cores))
	for i, c := range cores {
		if p, ok := prev[c.CPU]; ok {
			out[i] = Busy(p, c)
		}
	}
	return out
}

// Busy returns utilisation (0-100) between two counter readings.
// Guest time is already included in User/Nice on Linux, so it is not added.
func Busy(a, b gcpu.TimesStat) float64 {
	total := func(t gcpu.TimesStat) float64 {
		return t.User + t.Nice + t.System + t.Idle + t.Iowait + t.Irq + t.Softirq + t.Steal
	}
	idle := func(t gcpu.TimesStat) float64 { return t.Idle + t.Iowait }
	dt := total(b) - total(a)
	if dt <= 0 {
		return 0
	}
	pct := 100 * (1 - (idle(b)-idle(a))/dt)
	if pct < 0 {
		return 0
	}
	if pct > 100 {
		return 100
	}
	return pct
}

// NewModule polls the CPU on the fast interval.
func NewModule(c *core.Ctx) core.Component {
	s := &Sampler{}
	return &core.Poller[Snapshot]{Key: Key, Every: core.Seconds(c.Config.Refresh.Fast), Store: c.Store, Fn: s.Sample}
}
