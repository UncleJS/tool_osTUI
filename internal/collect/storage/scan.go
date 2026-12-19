// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 UncleJS

package storage

import (
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	tea "github.com/charmbracelet/bubbletea"
)

// ScanTop is how many entries a scan keeps.
const ScanTop = 15

// DirSize is one immediate child of the scanned root.
type DirSize struct {
	Name    string
	Path    string
	IsDir   bool
	Size    uint64 // allocated bytes (like du)
	Files   int
	Skipped int // unreadable entries below it
}

// ScanProgress is the live state of a running scan.
type ScanProgress struct {
	Done, Total int    // immediate children finished / total
	Current     string // child being scanned
	Bytes       uint64
	Files       int64
	Elapsed     time.Duration
}

// ScanResult is a finished (or cancelled) scan.
type ScanResult struct {
	Root     string
	Top      []DirSize // largest first, at most ScanTop
	Children int       // immediate children seen
	Total    uint64
	Files    int64
	Skipped  int // unreadable paths
	Started  time.Time
	Duration time.Duration
	Canceled bool
	Err      error // root unreadable
}

// ScanProgressMsg reports progress for scan ID.
type ScanProgressMsg struct {
	ID       int
	Progress ScanProgress
}

// ScanDoneMsg delivers the final result for scan ID.
type ScanDoneMsg struct {
	ID     int
	Result ScanResult
}

// Scan is one running "biggest directories" scan. Create it with NewScan,
// run Start as a tea.Cmd, and keep re-issuing Wait after every
// ScanProgressMsg until ScanDoneMsg arrives. Cancel stops it early.
type Scan struct {
	ID   int
	Root string
	// Interval between progress messages (default 150ms).
	Interval time.Duration

	ctx    context.Context
	cancel context.CancelFunc
	once   sync.Once
	done   chan struct{}
	result ScanResult

	mu      sync.Mutex
	start   time.Time // when the worker started; zero before
	current string
	doneN   int
	totalN  int
	bytes   atomic.Uint64
	files   atomic.Int64
}

// NewScan prepares a scan of the immediate children of root.
func NewScan(id int, root string) *Scan {
	ctx, cancel := context.WithCancel(context.Background())
	return &Scan{ID: id, Root: root, ctx: ctx, cancel: cancel, done: make(chan struct{}), Interval: 150 * time.Millisecond}
}

// Start launches the worker and waits for the first message.
func (s *Scan) Start() tea.Cmd {
	return func() tea.Msg {
		s.once.Do(func() {
			go func() {
				s.result = s.run()
				close(s.done)
			}()
		})
		return s.Wait()()
	}
}

// Wait returns the next progress message, or the result once finished.
func (s *Scan) Wait() tea.Cmd {
	return func() tea.Msg {
		iv := s.Interval
		if iv <= 0 {
			iv = 150 * time.Millisecond
		}
		t := time.NewTimer(iv)
		defer t.Stop()
		select {
		case <-s.done:
			return ScanDoneMsg{ID: s.ID, Result: s.result}
		case <-t.C:
			return ScanProgressMsg{ID: s.ID, Progress: s.Progress()}
		}
	}
}

// Cancel stops the scan; a ScanDoneMsg with Canceled follows.
func (s *Scan) Cancel() { s.cancel() }

// Progress snapshots the running state.
func (s *Scan) Progress() ScanProgress {
	s.mu.Lock()
	p := ScanProgress{Done: s.doneN, Total: s.totalN, Current: s.current}
	start := s.start
	s.mu.Unlock()
	p.Bytes, p.Files = s.bytes.Load(), s.files.Load()
	if !start.IsZero() {
		p.Elapsed = time.Since(start)
	}
	return p
}

// RunScan scans synchronously (used by tests and Scan).
func RunScan(ctx context.Context, root string) ScanResult {
	s := NewScan(0, root)
	s.ctx = ctx
	return s.run()
}

func (s *Scan) run() (res ScanResult) {
	start := time.Now() // measured from when the worker runs, not NewScan
	s.mu.Lock()
	s.start = start
	s.mu.Unlock()
	res = ScanResult{Root: s.Root, Started: start}
	defer func() { res.Duration = time.Since(start) }()
	rootInfo, err := os.Lstat(s.Root)
	if err != nil {
		res.Err = err
		return res
	}
	rootDev, haveDev := devOf(rootInfo)
	ents, err := os.ReadDir(s.Root)
	if err != nil {
		res.Err = err
		return res
	}
	s.mu.Lock()
	s.totalN = len(ents)
	s.mu.Unlock()
	res.Children = len(ents)
	seen := map[[2]uint64]bool{} // hard links counted once
	var all []DirSize
	for _, e := range ents {
		if s.ctx.Err() != nil {
			res.Canceled = true
			break
		}
		p := filepath.Join(s.Root, e.Name())
		s.mu.Lock()
		s.current = e.Name()
		s.mu.Unlock()
		d := DirSize{Name: e.Name(), Path: p, IsDir: e.IsDir()}
		if e.Type()&fs.ModeSymlink != 0 {
			s.finishOne()
			continue // not followed, not counted
		}
		if e.IsDir() {
			s.walk(p, rootDev, haveDev, seen, &d)
		} else if info, err := e.Info(); err == nil {
			d.Size, d.Files = allocated(info, seen), 1
			s.bytes.Add(d.Size)
			s.files.Add(1)
		} else {
			d.Skipped++
		}
		if s.ctx.Err() != nil {
			res.Canceled = true
		}
		res.Total += d.Size
		res.Skipped += d.Skipped
		all = append(all, d)
		s.finishOne()
	}
	res.Files = s.files.Load()
	sort.Slice(all, func(i, j int) bool {
		if all[i].Size != all[j].Size {
			return all[i].Size > all[j].Size
		}
		return all[i].Name < all[j].Name
	})
	if len(all) > ScanTop {
		all = all[:ScanTop]
	}
	res.Top = all
	return res
}

func (s *Scan) finishOne() {
	s.mu.Lock()
	s.doneN++
	s.mu.Unlock()
}

// walk sums a directory tree, staying on one filesystem and skipping
// unreadable paths. It checks for cancellation every 256 entries.
func (s *Scan) walk(dir string, rootDev uint64, haveDev bool, seen map[[2]uint64]bool, d *DirSize) {
	n := 0
	_ = filepath.WalkDir(dir, func(p string, e fs.DirEntry, err error) error {
		if n++; n%256 == 0 && s.ctx.Err() != nil {
			return filepath.SkipAll
		}
		if err != nil {
			d.Skipped++
			if e != nil && e.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if e.Type()&fs.ModeSymlink != 0 {
			return nil
		}
		info, err := e.Info()
		if err != nil {
			d.Skipped++
			return nil
		}
		if e.IsDir() && haveDev {
			if dev, ok := devOf(info); ok && dev != rootDev {
				return filepath.SkipDir
			}
		}
		sz := allocated(info, seen)
		d.Size += sz
		s.bytes.Add(sz)
		if !e.IsDir() {
			d.Files++
			s.files.Add(1)
		}
		return nil
	})
}

func devOf(info fs.FileInfo) (uint64, bool) {
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return 0, false
	}
	return uint64(st.Dev), true
}

// allocated returns on-disk bytes (blocks×512), falling back to the size.
// Files with several hard links are only counted the first time.
func allocated(info fs.FileInfo, seen map[[2]uint64]bool) uint64 {
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return uint64(max(0, info.Size()))
	}
	if !info.IsDir() && st.Nlink > 1 {
		k := [2]uint64{uint64(st.Dev), uint64(st.Ino)}
		if seen[k] {
			return 0
		}
		seen[k] = true
	}
	return uint64(st.Blocks) * 512
}
