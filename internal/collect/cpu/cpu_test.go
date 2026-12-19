// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 UncleJS

package cpu

import (
	"math"
	"testing"

	gcpu "github.com/shirou/gopsutil/v4/cpu"
)

func TestBusy(t *testing.T) {
	a := gcpu.TimesStat{User: 100, System: 50, Idle: 800, Iowait: 50}
	b := gcpu.TimesStat{User: 160, System: 70, Idle: 810, Iowait: 60}
	// dt = 100, idle delta = 20 → 80% busy
	if got := Busy(a, b); math.Abs(got-80) > 1e-9 {
		t.Fatalf("Busy = %v", got)
	}
	if got := Busy(b, a); got != 0 {
		t.Fatalf("counter reset should give 0, got %v", got)
	}
}

func TestPerCoreMatchesByName(t *testing.T) {
	prev := map[string]gcpu.TimesStat{
		"cpu0": {User: 0, Idle: 100},
		"cpu1": {User: 0, Idle: 100},
		"cpu2": {User: 0, Idle: 100},
	}
	// cpu1 went offline: cpu2 is now at index 1 and must still be compared
	// with its own previous counters, not cpu1's.
	cores := []gcpu.TimesStat{
		{CPU: "cpu0", User: 0, Idle: 200},   // idle
		{CPU: "cpu2", User: 100, Idle: 100}, // fully busy
		{CPU: "cpu9", User: 50, Idle: 50},   // new: no baseline
	}
	got := perCore(prev, cores)
	if len(got) != 3 || got[0] != 0 || math.Abs(got[1]-100) > 1e-9 || got[2] != 0 {
		t.Fatalf("perCore = %v", got)
	}
}
