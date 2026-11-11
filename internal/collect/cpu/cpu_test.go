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
