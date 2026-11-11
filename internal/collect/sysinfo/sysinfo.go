// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 UncleJS

// Package sysinfo collects the header strip: host, OS, kernel, uptime, load.
package sysinfo

import (
	"bufio"
	"context"
	"os"
	"strings"
	"time"

	"github.com/shirou/gopsutil/v4/host"
	"github.com/shirou/gopsutil/v4/load"

	"github.com/UncleJS/tool_osTUI/internal/core"
)

// Key is the store key.
const Key = "sysinfo"

// Snapshot is the system summary.
type Snapshot struct {
	Hostname string
	OS       string // PRETTY_NAME from os-release
	Kernel   string
	Arch     string
	Uptime   time.Duration
	BootTime time.Time
	Load1    float64
	Load5    float64
	Load15   float64
	Procs    uint64
}

// Collect gathers a Snapshot.
func Collect(ctx context.Context) (Snapshot, error) {
	var s Snapshot
	hi, err := host.InfoWithContext(ctx)
	if err != nil {
		return s, err
	}
	s.Hostname = hi.Hostname
	s.Kernel = hi.KernelVersion
	s.Arch = hi.KernelArch
	s.Uptime = time.Duration(hi.Uptime) * time.Second
	s.BootTime = time.Unix(int64(hi.BootTime), 0)
	s.Procs = hi.Procs
	s.OS = prettyName("/etc/os-release")
	if s.OS == "" {
		s.OS = strings.TrimSpace(hi.Platform + " " + hi.PlatformVersion)
	}
	if la, err := load.AvgWithContext(ctx); err == nil {
		s.Load1, s.Load5, s.Load15 = la.Load1, la.Load5, la.Load15
	}
	return s, nil
}

func prettyName(path string) string {
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		if v, ok := strings.CutPrefix(sc.Text(), "PRETTY_NAME="); ok {
			return strings.Trim(v, `"'`)
		}
	}
	return ""
}

// NewModule polls sysinfo on the medium interval.
func NewModule(c *core.Ctx) core.Component {
	return &core.Poller[Snapshot]{Key: Key, Every: core.Seconds(c.Config.Refresh.Medium), Store: c.Store, Fn: Collect}
}
