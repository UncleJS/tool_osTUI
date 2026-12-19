// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 UncleJS

package execx

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestOSRunExitCode(t *testing.T) {
	res, err := OS{}.Run(context.Background(), "sh", "-c", "echo out; echo err >&2; exit 3")
	if err != nil {
		t.Fatal(err)
	}
	if res.ExitCode != 3 || strings.TrimSpace(string(res.Stdout)) != "out" || strings.TrimSpace(string(res.Stderr)) != "err" || res.Truncated {
		t.Fatalf("%+v", res)
	}
}

func TestOSRunNotInstalled(t *testing.T) {
	if _, err := (OS{}).Run(context.Background(), "ostui-no-such-command"); !errors.Is(err, ErrNotInstalled) {
		t.Fatalf("err = %v", err)
	}
}

// A grandchild holding the stdout pipe must not keep Run blocked after the
// timeout: the whole process group is killed.
func TestOSRunTimeoutKillsGrandchild(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	start := time.Now()
	_, err := OS{}.Run(ctx, "sh", "-c", "sleep 30 & sleep 30")
	if took := time.Since(start); took > 5*time.Second {
		t.Fatalf("Run took %v", took)
	}
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err = %v", err)
	}
}

// The leader exits but leaves a background child holding stdout: Run
// returns after WaitDelay with the output read so far.
func TestOSRunLeaderExitsChildHoldsPipe(t *testing.T) {
	start := time.Now()
	res, err := OS{}.Run(context.Background(), "sh", "-c", "echo hi; sleep 30 &")
	if took := time.Since(start); took > WaitDelay+3*time.Second {
		t.Fatalf("Run took %v", took)
	}
	if err != nil || strings.TrimSpace(string(res.Stdout)) != "hi" {
		t.Fatalf("%+v %v", res, err)
	}
}

func TestOSRunOutputCap(t *testing.T) {
	// MaxStdout + 1 MiB of output.
	n := MaxStdout/(1<<20) + 1
	res, err := OS{}.Run(context.Background(), "sh", "-c",
		"i=0; while [ $i -lt "+strconv.Itoa(n)+" ]; do head -c 1048576 /dev/zero; i=$((i+1)); done")
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Stdout) != MaxStdout || !res.Truncated || res.ExitCode != 0 {
		t.Fatalf("len %d truncated %v exit %d", len(res.Stdout), res.Truncated, res.ExitCode)
	}
}

func TestCapWriter(t *testing.T) {
	w := &capWriter{max: 5}
	for _, p := range []string{"abc", "defg", "h"} {
		if n, err := w.Write([]byte(p)); n != len(p) || err != nil {
			t.Fatalf("write %q: %d %v", p, n, err)
		}
	}
	if w.buf.String() != "abcde" || !w.truncated {
		t.Fatalf("%q %v", w.buf.String(), w.truncated)
	}
}

func TestFakeLookPath(t *testing.T) {
	f := NewFake().Set("dnf check-update", "", 100)
	f.Errors["podman ps"] = errors.New("boom")
	f.Errors["flatpak list"] = ErrNotInstalled
	for name, want := range map[string]bool{"dnf": true, "podman": true, "flatpak": false, "fwupdmgr": false, "dn": false} {
		if got := f.LookPath(name); got != want {
			t.Errorf("LookPath(%q) = %v, want %v", name, got, want)
		}
	}
}
