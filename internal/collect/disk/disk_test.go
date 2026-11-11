// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 UncleJS

package disk

import (
	"reflect"
	"testing"

	gdisk "github.com/shirou/gopsutil/v4/disk"
)

func TestGroupMergesBtrfsAndDropsVirtual(t *testing.T) {
	parts := []gdisk.PartitionStat{
		{Device: "/dev/nvme0n1p3", Mountpoint: "/home", Fstype: "btrfs"},
		{Device: "/dev/nvme0n1p3", Mountpoint: "/", Fstype: "btrfs"},
		{Device: "/dev/nvme0n1p2", Mountpoint: "/boot", Fstype: "ext4"},
		{Device: "/dev/nvme0n1p1", Mountpoint: "/boot/efi", Fstype: "vfat"},
		{Device: "tmpfs", Mountpoint: "/tmp", Fstype: "tmpfs"},
		{Device: "overlay", Mountpoint: "/x", Fstype: "overlay"},
		{Device: "/dev/nvme0n1p3", Mountpoint: "/home/u/.local/share/containers/storage/btrfs", Fstype: "btrfs"},
	}
	got := Group(parts)
	if len(got) != 3 {
		t.Fatalf("got %d mounts: %+v", len(got), got)
	}
	if !reflect.DeepEqual(got[0].Mountpoints, []string{"/", "/home"}) {
		t.Fatalf("btrfs merge = %v", got[0].Mountpoints)
	}
	if got[1].Mountpoints[0] != "/boot" || got[2].Mountpoints[0] != "/boot/efi" {
		t.Fatalf("order = %+v", got)
	}
}
