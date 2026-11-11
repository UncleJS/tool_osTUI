// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 UncleJS

//go:build !linux

package systemd

import "time"

// monoNow is unavailable off Linux; monotonic timer deadlines are skipped.
func monoNow() time.Duration { return 0 }
