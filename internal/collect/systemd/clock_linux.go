// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 UncleJS

//go:build linux

package systemd

import (
	"syscall"
	"time"
	"unsafe"
)

// monoNow returns CLOCK_MONOTONIC, the clock systemd's *Monotonic timer
// properties use (it stops during suspend, unlike /proc/uptime). The
// syscall package has no ClockGettime wrapper, hence the raw call.
func monoNow() time.Duration {
	const clockMonotonic = 1
	var ts syscall.Timespec
	if _, _, e := syscall.Syscall(syscall.SYS_CLOCK_GETTIME, clockMonotonic, uintptr(unsafe.Pointer(&ts)), 0); e != 0 {
		return 0
	}
	return time.Duration(ts.Nano())
}
