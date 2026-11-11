// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 UncleJS

// Package mem collects RAM and swap usage.
package mem

import (
	"context"

	gmem "github.com/shirou/gopsutil/v4/mem"

	"github.com/UncleJS/tool_osTUI/internal/core"
)

// Key is the store key.
const Key = "mem"

// Snapshot is RAM/swap usage in bytes. Used = Total - Available (like `free`).
type Snapshot struct {
	Total, Used, Available, Cached, Buffers uint64
	UsedPct                                 float64
	SwapTotal, SwapUsed                     uint64
	SwapPct                                 float64
	History                                 []float64 // recent UsedPct
}

// Sampler keeps a short usage history.
type Sampler struct{ hist []float64 }

// Sample reads current memory usage.
func (s *Sampler) Sample(ctx context.Context) (Snapshot, error) {
	vm, err := gmem.VirtualMemoryWithContext(ctx)
	if err != nil {
		return Snapshot{}, err
	}
	out := Snapshot{
		Total: vm.Total, Available: vm.Available, Cached: vm.Cached, Buffers: vm.Buffers,
	}
	if vm.Total > vm.Available {
		out.Used = vm.Total - vm.Available
	}
	if vm.Total > 0 {
		out.UsedPct = 100 * float64(out.Used) / float64(vm.Total)
	}
	if sw, err := gmem.SwapMemoryWithContext(ctx); err == nil {
		out.SwapTotal, out.SwapUsed, out.SwapPct = sw.Total, sw.Used, sw.UsedPercent
	}
	s.hist = append(s.hist, out.UsedPct)
	if len(s.hist) > 240 {
		s.hist = s.hist[len(s.hist)-240:]
	}
	out.History = append([]float64(nil), s.hist...)
	return out, nil
}

// NewModule polls memory on the fast interval.
func NewModule(c *core.Ctx) core.Component {
	s := &Sampler{}
	return &core.Poller[Snapshot]{Key: Key, Every: core.Seconds(c.Config.Refresh.Fast), Store: c.Store, Fn: s.Sample}
}
