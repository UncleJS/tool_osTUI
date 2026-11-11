// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 UncleJS

// Package disk collects filesystem utilisation for real (block-backed) mounts.
package disk

import (
	"context"
	"sort"
	"strings"

	gdisk "github.com/shirou/gopsutil/v4/disk"

	"github.com/UncleJS/tool_osTUI/internal/core"
)

// Key is the store key.
const Key = "disk"

// Mount is one filesystem. Btrfs subvolumes on the same device are merged.
type Mount struct {
	Mountpoints []string // first is the shortest
	Device      string
	Fstype      string
	Total, Used uint64
	Free        uint64
	UsedPct     float64
}

// Snapshot lists filesystems sorted by primary mountpoint.
type Snapshot struct{ Mounts []Mount }

var realFS = map[string]bool{
	"ext2": true, "ext3": true, "ext4": true, "xfs": true, "btrfs": true, "vfat": true,
	"exfat": true, "f2fs": true, "ntfs": true, "ntfs3": true, "fuseblk": true, "zfs": true,
	"bcachefs": true,
}

// Group filters partitions to real filesystems and merges duplicate devices.
func Group(parts []gdisk.PartitionStat) []Mount {
	byDev := map[string]*Mount{}
	var order []string
	for _, p := range parts {
		if !realFS[p.Fstype] || strings.HasPrefix(p.Mountpoint, "/var/lib/containers") ||
			strings.Contains(p.Mountpoint, "/.local/share/containers/") {
			continue
		}
		key := p.Device + "|" + p.Fstype
		m, ok := byDev[key]
		if !ok {
			m = &Mount{Device: p.Device, Fstype: p.Fstype}
			byDev[key] = m
			order = append(order, key)
		}
		m.Mountpoints = append(m.Mountpoints, p.Mountpoint)
	}
	out := make([]Mount, 0, len(order))
	for _, k := range order {
		m := byDev[k]
		sort.Slice(m.Mountpoints, func(i, j int) bool {
			if len(m.Mountpoints[i]) != len(m.Mountpoints[j]) {
				return len(m.Mountpoints[i]) < len(m.Mountpoints[j])
			}
			return m.Mountpoints[i] < m.Mountpoints[j]
		})
		out = append(out, *m)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Mountpoints[0] < out[j].Mountpoints[0] })
	return out
}

// Collect lists real filesystems with their usage.
func Collect(ctx context.Context) (Snapshot, error) {
	parts, err := gdisk.PartitionsWithContext(ctx, false)
	if err != nil {
		return Snapshot{}, err
	}
	mounts := Group(parts)
	for i := range mounts {
		u, err := gdisk.UsageWithContext(ctx, mounts[i].Mountpoints[0])
		if err != nil {
			continue
		}
		mounts[i].Total, mounts[i].Used, mounts[i].Free, mounts[i].UsedPct = u.Total, u.Used, u.Free, u.UsedPercent
	}
	return Snapshot{Mounts: mounts}, nil
}

// NewModule polls disks on the medium interval.
func NewModule(c *core.Ctx) core.Component {
	return &core.Poller[Snapshot]{Key: Key, Every: core.Seconds(c.Config.Refresh.Medium), Store: c.Store, Fn: Collect}
}
