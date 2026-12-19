// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 UncleJS

package proc

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"os"
	"os/user"
	"path/filepath"
	"runtime"
	"strconv"
	"syscall"
	"time"
)

// identity keys a process by pid and start time, so a reused PID is a new
// process.
type identity struct {
	pid   int
	start uint64
}

// entry is the per-process state kept between samples.
type entry struct {
	name  string
	cmd   string
	ticks uint64
	gen   uint64
	cpu   float64 // last reported CPU%, kept when a sample is too soon after the last
}

// minElapsed is the shortest interval CPU% is computed over. A sample taken
// sooner (a manual refresh right after a poll) keeps the previous values and
// the older tick baseline, so one tick does not read as 33%.
const minElapsed = 500 * time.Millisecond

// Sampler reads the process table and keeps the previous tick counters. It
// is used from one goroutine at a time (the Poller never overlaps runs).
type Sampler struct {
	Root       string               // procfs root, default /proc
	ClkTck     float64              // USER_HZ, default 100
	PageSize   uint64               // default os.Getpagesize()
	LookupUser func(uid int) string // default: os/user with numeric fallback
	PrimeDelay time.Duration        // first-sample gap for CPU%, default 500ms

	dirUID func(path string) (int, bool) // owner of /proc/<pid>; default stat(2), overridden in tests

	have     bool
	prevAt   time.Time
	gen      uint64
	cache    map[identity]*entry
	users    map[int]string
	btime    int64
	numCPU   int
	memTotal uint64
	buf      []byte
}

// NewSampler returns a sampler for the given procfs root ("" = /proc).
func NewSampler(root string) *Sampler {
	if root == "" {
		root = DefaultRoot
	}
	return &Sampler{Root: root}
}

func (s *Sampler) init() {
	if s.ClkTck <= 0 {
		s.ClkTck = 100
	}
	if s.PageSize == 0 {
		s.PageSize = uint64(os.Getpagesize())
	}
	if s.LookupUser == nil {
		s.LookupUser = lookupUser
	}
	if s.dirUID == nil {
		s.dirUID = statUID
	}
	if s.cache == nil {
		s.cache = map[identity]*entry{}
		s.users = map[int]string{}
		s.buf = make([]byte, 4096)
	}
	if s.btime == 0 || s.numCPU == 0 {
		s.btime, s.numCPU = readProcStat(filepath.Join(s.Root, "stat"))
		if s.numCPU == 0 {
			s.numCPU = runtime.NumCPU()
		}
	}
	if s.memTotal == 0 {
		s.memTotal = readMemTotal(filepath.Join(s.Root, "meminfo"))
	}
}

// Sample returns the process table with CPU% since the previous call. The
// first call takes two readings PrimeDelay apart.
func (s *Sampler) Sample(ctx context.Context) (Snapshot, error) {
	if !s.have {
		if _, err := s.collect(time.Now()); err != nil {
			return Snapshot{}, err
		}
		d := s.PrimeDelay
		if d == 0 {
			d = 500 * time.Millisecond
		}
		if d > 0 {
			select {
			case <-ctx.Done():
				return Snapshot{}, ctx.Err()
			case <-time.After(d):
			}
		}
	}
	return s.collect(time.Now())
}

// collect does one pass over the process table at time now.
func (s *Sampler) collect(now time.Time) (Snapshot, error) {
	s.init()
	dir, err := os.Open(s.Root)
	if err != nil {
		return Snapshot{}, err
	}
	names, err := dir.Readdirnames(-1)
	dir.Close()
	if err != nil {
		return Snapshot{}, err
	}
	uptime := readUptime(filepath.Join(s.Root, "uptime"))
	elapsed := now.Sub(s.prevAt).Seconds()
	minEl := minElapsed
	if s.PrimeDelay > 0 && s.PrimeDelay < minEl {
		minEl = s.PrimeDelay
	}
	tooSoon := s.have && now.Sub(s.prevAt) < minEl
	maxCPU := float64(s.numCPU) * 100
	s.gen++

	snap := Snapshot{Procs: make([]Proc, 0, len(names)), NumCPU: s.numCPU, MemTotal: s.memTotal, At: now}
	pathBuf := make([]byte, 0, len(s.Root)+32)
	for _, name := range names {
		if !isPID(name) {
			continue
		}
		pathBuf = append(append(append(pathBuf[:0], s.Root...), '/'), name...)
		dirLen := len(pathBuf)
		pathBuf = append(pathBuf, "/stat"...)
		b, err := readInto(string(pathBuf), s.buf)
		if err != nil {
			continue // exited between readdir and read
		}
		f, ok := parseStat(b)
		if !ok {
			continue
		}
		pid, _ := strconv.Atoi(name)
		id := identity{pid, f.StartTick}
		e := s.cache[id]
		fresh := e == nil
		if fresh {
			e = &entry{}
			s.cache[id] = e
		}
		if fresh || string(f.Name) != e.name {
			// New process, or it exec'd since: refresh the cached strings.
			e.name = string(f.Name)
			pathBuf = append(pathBuf[:dirLen], "/cmdline"...)
			if cb, err := readInto(string(pathBuf), s.buf); err == nil {
				e.cmd = cmdlineString(cb)
			} else {
				e.cmd = ""
			}
		}
		uid := -1
		if u, ok := s.dirUID(string(pathBuf[:dirLen])); ok {
			uid = u
			if uid == 0 {
				// The kernel reports root as owner of non-dumpable
				// processes (ssh-agent, gpg-agent); ask status instead.
				// Not cached: a root process may setuid() later and
				// stay non-dumpable.
				pathBuf = append(pathBuf[:dirLen], "/status"...)
				if u, ok := readRealUID(string(pathBuf), s.buf); ok {
					uid = u
				}
			}
		}

		var cpu float64
		keepTicks := false
		switch {
		case tooSoon && !fresh && e.gen == s.gen-1:
			cpu, keepTicks = e.cpu, true
		case tooSoon && fresh:
			// No usable interval yet: report 0 and start the baseline here.
			// Dividing its lifetime ticks by a later short interval would
			// show a long-running process at full CPU.
		case !fresh && e.gen == s.gen-1:
			cpu = CPUPercent(e.ticks, f.Ticks, elapsed, s.ClkTck)
		case fresh && s.have:
			// Started since the previous sample: average over its lifetime.
			el := elapsed
			if age := uptime - float64(f.StartTick)/s.ClkTck; uptime > 0 && age < el {
				el = age
			}
			cpu = CPUPercent(0, f.Ticks, max(el, 0.1), s.ClkTck)
		}
		cpu = min(max(cpu, 0), maxCPU)
		e.cpu, e.gen = cpu, s.gen
		if !keepTicks {
			e.ticks = f.Ticks
		}

		rss := f.RSSPages * s.PageSize
		p := Proc{
			PID: pid, PPID: f.PPID, UID: uid, User: s.userName(uid), Name: e.name, Cmdline: e.cmd,
			State: f.State, Threads: f.Threads, CPU: cpu, RSS: rss, StartTick: f.StartTick,
		}
		if s.numCPU > 0 {
			p.CPUShare = cpu / float64(s.numCPU)
		}
		if s.memTotal > 0 {
			p.MemPct = float64(rss) / float64(s.memTotal) * 100
		}
		if s.btime > 0 {
			p.Start = time.Unix(s.btime, 0).Add(time.Duration(float64(f.StartTick) / s.ClkTck * float64(time.Second)))
		}
		snap.Procs = append(snap.Procs, p)
		snap.Threads += f.Threads
		if f.State == 'R' {
			snap.Running++
		}
	}
	for id, e := range s.cache {
		if e.gen != s.gen {
			delete(s.cache, id)
		}
	}
	snap.Total = len(snap.Procs)
	s.have = true
	if !tooSoon {
		s.prevAt = now
	}
	return snap, nil
}

func statUID(path string) (int, bool) {
	var st syscall.Stat_t
	if syscall.Stat(path, &st) != nil {
		return 0, false
	}
	return int(st.Uid), true
}

// readRealUID returns the real uid (first field of the Uid: line) from a
// /proc/<pid>/status file.
func readRealUID(path string, buf []byte) (int, bool) {
	b, err := readInto(path, buf)
	if err != nil {
		return 0, false
	}
	for _, l := range bytes.Split(b, []byte("\n")) {
		if rest, ok := bytes.CutPrefix(l, []byte("Uid:")); ok {
			if f := bytes.Fields(rest); len(f) > 0 {
				if v, err := strconv.Atoi(string(f[0])); err == nil {
					return v, true
				}
			}
			return 0, false
		}
	}
	return 0, false
}

func (s *Sampler) userName(uid int) string {
	if uid < 0 {
		return "-"
	}
	if n, ok := s.users[uid]; ok {
		return n
	}
	n := s.LookupUser(uid)
	s.users[uid] = n
	return n
}

func lookupUser(uid int) string {
	id := strconv.Itoa(uid)
	if u, err := user.LookupId(id); err == nil && u.Username != "" {
		return u.Username
	}
	return id
}

// readInto reads a small file into buf with raw syscalls (os.Open adds an
// fstat per file, which matters at ~1000 files per sample).
func readInto(path string, buf []byte) ([]byte, error) {
	fd, err := syscall.Open(path, syscall.O_RDONLY|syscall.O_CLOEXEC, 0)
	if err != nil {
		return nil, err
	}
	defer syscall.Close(fd)
	n := 0
	for n < len(buf) {
		m, err := syscall.Read(fd, buf[n:])
		if errors.Is(err, syscall.EINTR) {
			continue
		}
		if err != nil {
			return nil, err
		}
		if m == 0 {
			break
		}
		n += m
	}
	return buf[:n], nil
}

// readProcStat returns btime and the number of cpuN lines from /proc/stat.
func readProcStat(path string) (btime int64, ncpu int) {
	f, err := os.Open(path)
	if err != nil {
		return 0, 0
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64*1024), 1024*1024)
	for sc.Scan() {
		l := sc.Bytes()
		switch {
		case len(l) > 3 && bytes.HasPrefix(l, []byte("cpu")) && l[3] >= '0' && l[3] <= '9':
			ncpu++
		case bytes.HasPrefix(l, []byte("btime ")):
			btime, _ = strconv.ParseInt(string(bytes.TrimSpace(l[6:])), 10, 64)
		}
	}
	return btime, ncpu
}

// readMemTotal returns MemTotal from /proc/meminfo in bytes.
func readMemTotal(path string) uint64 {
	b, err := os.ReadFile(path)
	if err != nil {
		return 0
	}
	for _, l := range bytes.Split(b, []byte("\n")) {
		if rest, ok := bytes.CutPrefix(l, []byte("MemTotal:")); ok {
			f := bytes.Fields(rest)
			if len(f) > 0 {
				return atou(f[0]) * 1024
			}
		}
	}
	return 0
}

// readUptime returns /proc/uptime's first field in seconds (0 if unknown).
func readUptime(path string) float64 {
	b, err := os.ReadFile(path)
	if err != nil {
		return 0
	}
	f := bytes.Fields(b)
	if len(f) == 0 {
		return 0
	}
	v, _ := strconv.ParseFloat(string(f[0]), 64)
	return v
}

// Detail is extra per-process information read on demand for one PID.
type Detail struct {
	PID     int
	Cmdline string // full command line ("-" if unreadable or empty)
	Cwd     string // "-" if unreadable (other users' processes)
	Exe     string // "-" if unreadable
	Err     error  // set when the process is gone
}

// ReadDetail reads the full cmdline, cwd and exe of one process.
func ReadDetail(root string, pid int) Detail {
	if root == "" {
		root = DefaultRoot
	}
	dir := filepath.Join(root, strconv.Itoa(pid))
	d := Detail{PID: pid, Cmdline: "-", Cwd: "-", Exe: "-"}
	if _, err := os.Stat(dir); err != nil {
		d.Err = err
		return d
	}
	if b, err := os.ReadFile(filepath.Join(dir, "cmdline")); err == nil {
		if c := cmdlineString(b); c != "" {
			d.Cmdline = c
		}
	}
	if l, err := os.Readlink(filepath.Join(dir, "cwd")); err == nil {
		d.Cwd = l
	}
	if l, err := os.Readlink(filepath.Join(dir, "exe")); err == nil {
		d.Exe = l
	}
	return d
}
