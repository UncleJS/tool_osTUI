// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 UncleJS

package storage

import (
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

// DefaultBtrfsRoot is where btrfs exposes per-filesystem allocation.
const DefaultBtrfsRoot = "/sys/fs/btrfs"

// BtrfsAlloc is one block-group type (data, metadata, system).
type BtrfsAlloc struct {
	Type      string
	Profile   string // single, dup, raid1…
	Total     uint64 // allocated to this type (logical)
	Used      uint64 // used within the allocation
	DiskTotal uint64 // raw bytes on devices (dup/raid count twice)
}

// UsedPct is Used/Total in percent.
func (a BtrfsAlloc) UsedPct() float64 {
	if a.Total == 0 {
		return 0
	}
	return 100 * float64(a.Used) / float64(a.Total)
}

// RawRatio is DiskTotal/Total: 1 for single, 2 for dup/raid1, 0 if unknown.
func (a BtrfsAlloc) RawRatio() float64 {
	if a.Total == 0 || a.DiskTotal == 0 {
		return 0
	}
	return float64(a.DiskTotal) / float64(a.Total)
}

// BtrfsFS is one mounted btrfs filesystem.
type BtrfsFS struct {
	UUID         string
	Label        string
	Devices      []string
	DeviceLabels []string // display names parallel to Devices ("nvme0n1p3 (LUKS)" for dm-0)
	DeviceSize   uint64   // sum of member device sizes
	Allocs       []BtrfsAlloc
	Unallocated  uint64 // DeviceSize minus raw allocation, 0 if unknown
	Used         uint64 // logical bytes used across all block-group types
	FreeEst      uint64 // free space in data chunks plus unallocated space usable for data
}

var btrfsProfiles = []string{"single", "dup", "raid0", "raid1", "raid1c3", "raid1c4", "raid10", "raid5", "raid6"}

// ReadBtrfs reads every filesystem under root (/sys/fs/btrfs). Missing root
// means no btrfs. sysBlock (/sys/block) resolves device-mapper members to the
// disk underneath.
func ReadBtrfs(root, sysBlock string) ([]BtrfsFS, error) {
	ents, err := os.ReadDir(root)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	var out []BtrfsFS
	for _, e := range ents {
		dir := filepath.Join(root, e.Name())
		if _, err := os.Stat(filepath.Join(dir, "allocation")); err != nil {
			continue // "features" and friends
		}
		fs := BtrfsFS{UUID: e.Name(), Label: readStr(filepath.Join(dir, "label"))}
		if devs, err := os.ReadDir(filepath.Join(dir, "devices")); err == nil {
			for _, d := range devs {
				fs.Devices = append(fs.Devices, d.Name())
				fs.DeviceLabels = append(fs.DeviceLabels, deviceLabel(sysBlock, d.Name()))
				if n, ok := readUint(filepath.Join(dir, "devices", d.Name(), "size")); ok {
					fs.DeviceSize += n * 512
				}
			}
		}
		var raw uint64
		for _, t := range []string{"data", "metadata", "system"} {
			ad := filepath.Join(dir, "allocation", t)
			total, ok := readUint(filepath.Join(ad, "total_bytes"))
			if !ok {
				continue
			}
			a := BtrfsAlloc{Type: t, Total: total}
			a.Used, _ = readUint(filepath.Join(ad, "bytes_used"))
			a.DiskTotal, _ = readUint(filepath.Join(ad, "disk_total"))
			for _, p := range btrfsProfiles {
				if st, err := os.Stat(filepath.Join(ad, p)); err == nil && st.IsDir() {
					a.Profile = p
					break
				}
			}
			raw += a.DiskTotal
			fs.Used += a.Used
			fs.Allocs = append(fs.Allocs, a)
		}
		if fs.DeviceSize > raw && raw > 0 {
			fs.Unallocated = fs.DeviceSize - raw
		}
		fs.FreeEst = freeEstimate(fs)
		out = append(out, fs)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Label != out[j].Label {
			return out[i].Label < out[j].Label
		}
		return out[i].UUID < out[j].UUID
	})
	return out, nil
}

// freeEstimate is roughly what df reports as available: the unused part of
// the data chunks plus unallocated space, divided by the data profile's copy
// count.
func freeEstimate(fs BtrfsFS) uint64 {
	for _, a := range fs.Allocs {
		if a.Type != "data" {
			continue
		}
		var free uint64
		if a.Total > a.Used {
			free = a.Total - a.Used
		}
		ratio := a.RawRatio()
		if ratio < 1 {
			ratio = 1
		}
		return free + uint64(float64(fs.Unallocated)/ratio)
	}
	return fs.Unallocated
}

// deviceLabel names a btrfs member for display. A device-mapper node with a
// single slave shows that slave, tagged "LUKS" for dm-crypt and "dm" otherwise.
func deviceLabel(sysBlock, name string) string {
	if sysBlock == "" {
		return name
	}
	dir := filepath.Join(sysBlock, name)
	if _, err := os.Stat(filepath.Join(dir, "dm")); err != nil {
		return name
	}
	slaves, err := os.ReadDir(filepath.Join(dir, "slaves"))
	if err != nil || len(slaves) != 1 {
		return name
	}
	kind := "dm"
	if strings.HasPrefix(readStr(filepath.Join(dir, "dm", "uuid")), "CRYPT-") {
		kind = "LUKS"
	}
	return slaves[0].Name() + " (" + kind + ")"
}

func readStr(p string) string {
	b, err := os.ReadFile(p)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

func readUint(p string) (uint64, bool) {
	v, err := strconv.ParseUint(readStr(p), 10, 64)
	return v, err == nil
}
