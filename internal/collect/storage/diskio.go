// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 UncleJS

package storage

import (
	"bufio"
	"bytes"
	"os"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

// HistoryLen is how many I/O samples are kept for sparklines.
const HistoryLen = 120

// DiskStat is one raw /proc/diskstats line (cumulative counters).
type DiskStat struct {
	Name                     string
	Reads, Writes            uint64 // completed I/Os
	ReadSectors, WriteSector uint64 // 512-byte sectors
	IOTicks                  uint64 // ms spent doing I/O
}

// DiskIO is the rate of one whole disk between two samples.
type DiskIO struct {
	Name         string
	ReadBps      float64
	WriteBps     float64
	ReadIOPS     float64
	WriteIOPS    float64
	Util         float64   // 0-100 from io_ticks
	ReadHistory  []float64 // bytes/s, oldest first
	WriteHistory []float64
}

// ParseDiskstats parses /proc/diskstats.
func ParseDiskstats(b []byte) []DiskStat {
	var out []DiskStat
	sc := bufio.NewScanner(bytes.NewReader(b))
	for sc.Scan() {
		f := strings.Fields(sc.Text())
		if len(f) < 14 {
			continue
		}
		n := func(i int) uint64 { v, _ := strconv.ParseUint(f[i], 10, 64); return v }
		out = append(out, DiskStat{
			Name: f[2], Reads: n(3), ReadSectors: n(5), Writes: n(7), WriteSector: n(9), IOTicks: n(12),
		})
	}
	return out
}

var (
	skipPrefixes = []string{"loop", "ram", "zram", "dm-", "md", "sr", "fd", "nbd", "zd"}
	wholeDiskRe  = regexp.MustCompile(`^(nvme\d+n\d+|mmcblk\d+|[shv]d[a-z]+|xvd[a-z]+)$`)
)

// IsWholeDisk reports whether name is a physical whole disk. sysBlock is the
// set of entries in /sys/block (which lists whole devices only); when nil, a
// name pattern is used instead.
func IsWholeDisk(name string, sysBlock map[string]bool) bool {
	for _, p := range skipPrefixes {
		if strings.HasPrefix(name, p) {
			return false
		}
	}
	if sysBlock != nil {
		return sysBlock[name]
	}
	return wholeDiskRe.MatchString(name)
}

func listSysBlock(dir string) map[string]bool {
	ents, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	m := make(map[string]bool, len(ents))
	for _, e := range ents {
		m[e.Name()] = true
	}
	return m
}

// ioSampler computes per-disk rates from consecutive diskstats readings.
type ioSampler struct {
	prev   map[string]DiskStat
	prevAt time.Time
	hist   map[string]*[2][]float64
	totR   []float64
	totW   []float64
}

func pushHist(h []float64, v float64) []float64 {
	h = append(h, v)
	if len(h) > HistoryLen {
		h = h[len(h)-HistoryLen:]
	}
	return h
}

// sample returns rates since the previous call (nil on the first call).
func (s *ioSampler) sample(stats []DiskStat, sysBlock map[string]bool, now time.Time) (disks []DiskIO, totR, totW []float64) {
	if s.hist == nil {
		s.hist = map[string]*[2][]float64{}
	}
	cur := map[string]DiskStat{}
	for _, st := range stats {
		if IsWholeDisk(st.Name, sysBlock) {
			cur[st.Name] = st
		}
	}
	dt := now.Sub(s.prevAt).Seconds()
	if s.prev != nil && dt > 0 {
		var sumR, sumW float64
		for name, c := range cur {
			p, ok := s.prev[name]
			if !ok {
				continue
			}
			d := DiskIO{
				Name:      name,
				ReadBps:   float64(delta(c.ReadSectors, p.ReadSectors)) * 512 / dt,
				WriteBps:  float64(delta(c.WriteSector, p.WriteSector)) * 512 / dt,
				ReadIOPS:  float64(delta(c.Reads, p.Reads)) / dt,
				WriteIOPS: float64(delta(c.Writes, p.Writes)) / dt,
				Util:      min(100, float64(delta(c.IOTicks, p.IOTicks))/(dt*1000)*100),
			}
			h := s.hist[name]
			if h == nil {
				h = &[2][]float64{}
				s.hist[name] = h
			}
			h[0], h[1] = pushHist(h[0], d.ReadBps), pushHist(h[1], d.WriteBps)
			d.ReadHistory = append([]float64(nil), h[0]...)
			d.WriteHistory = append([]float64(nil), h[1]...)
			sumR += d.ReadBps
			sumW += d.WriteBps
			disks = append(disks, d)
		}
		s.totR, s.totW = pushHist(s.totR, sumR), pushHist(s.totW, sumW)
	}
	for name := range s.hist {
		if _, ok := cur[name]; !ok {
			delete(s.hist, name)
		}
	}
	sort.Slice(disks, func(i, j int) bool { return disks[i].Name < disks[j].Name })
	s.prev, s.prevAt = cur, now
	return disks, append([]float64(nil), s.totR...), append([]float64(nil), s.totW...)
}

func delta(a, b uint64) uint64 {
	if a < b { // counter reset
		return 0
	}
	return a - b
}
