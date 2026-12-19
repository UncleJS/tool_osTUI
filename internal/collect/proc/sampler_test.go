// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 UncleJS

package proc

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func newRoot(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	os.WriteFile(filepath.Join(root, "stat"), []byte("cpu 1 1 1 1\ncpu0 1\ncpu1 1\nbtime 1000\n"), 0o644)
	os.WriteFile(filepath.Join(root, "meminfo"), []byte("MemTotal: 1000 kB\n"), 0o644)
	writeUptime(t, root, 100)
	return root
}

func TestTooSoonKeepsPreviousCPUAndBaseline(t *testing.T) {
	root := newRoot(t)
	writeProc(t, root, 10, "busy", 1000, 100)
	s := fixtureSampler(root)
	t0 := time.Unix(5000, 0)
	if _, err := s.collect(t0); err != nil {
		t.Fatal(err)
	}
	// 2s later: 200 ticks = 100%.
	writeProc(t, root, 10, "busy", 1200, 100)
	snap, _ := s.collect(t0.Add(2 * time.Second))
	if !near(snap.Procs[0].CPU, 100) {
		t.Fatalf("cpu %v", snap.Procs[0].CPU)
	}
	// 30ms later, one more tick: must not read as 33%; keeps 100.
	writeProc(t, root, 10, "busy", 1201, 100)
	snap, _ = s.collect(t0.Add(2*time.Second + 30*time.Millisecond))
	if !near(snap.Procs[0].CPU, 100) {
		t.Fatalf("too-soon cpu %v, want previous 100", snap.Procs[0].CPU)
	}
	// Next real sample measures from the older baseline: 100 ticks over 2s.
	writeProc(t, root, 10, "busy", 1300, 100)
	snap, _ = s.collect(t0.Add(4 * time.Second))
	if !near(snap.Procs[0].CPU, 50) {
		t.Fatalf("cpu %v, want 50", snap.Procs[0].CPU)
	}
}

func TestRealUIDForRootOwnedDir(t *testing.T) {
	root := newRoot(t)
	writeProc(t, root, 10, "ssh-agent", 5, 100)
	writeProc(t, root, 11, "realroot", 5, 100)
	status := func(pid, uid string) {
		body := "Name:\tx\nUmask:\t0022\nUid:\t" + uid + "\t" + uid + "\t" + uid + "\t" + uid + "\nGid:\t0\t0\t0\t0\n"
		if err := os.WriteFile(filepath.Join(root, pid, "status"), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	status("10", "1000")
	status("11", "0")
	s := fixtureSampler(root)
	s.dirUID = func(string) (int, bool) { return 0, true } // kernel says root for both
	snap, err := s.collect(time.Unix(5000, 0))
	if err != nil {
		t.Fatal(err)
	}
	by := map[int]Proc{}
	for _, p := range snap.Procs {
		by[p.PID] = p
	}
	if by[10].UID != 1000 || by[10].User != "u1000" {
		t.Fatalf("ssh-agent: %+v", by[10])
	}
	if by[11].UID != 0 {
		t.Fatalf("root: %+v", by[11])
	}
}

func TestReadRealUID(t *testing.T) {
	p := filepath.Join(t.TempDir(), "status")
	os.WriteFile(p, []byte("Name:\tx\nUid:\t1234\t0\t0\t0\n"), 0o644)
	if u, ok := readRealUID(p, make([]byte, 4096)); !ok || u != 1234 {
		t.Fatalf("uid %d %v", u, ok)
	}
	if _, ok := readRealUID(filepath.Join(t.TempDir(), "none"), make([]byte, 16)); ok {
		t.Fatal("missing file must fail")
	}
}
