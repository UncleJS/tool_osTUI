// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 UncleJS

// Package execx runs external commands with timeouts behind an interface so
// collectors can be tested with recorded fixtures.
package execx

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"sync"
	"syscall"
	"time"
)

// ErrNotInstalled is returned when the command is not on PATH.
var ErrNotInstalled = errors.New("not installed")

// Output caps: anything a command writes beyond these is discarded (the
// command keeps running) and Result.Truncated is set.
const (
	MaxStdout = 16 << 20
	MaxStderr = 1 << 20
)

// WaitDelay is how long Run waits for a command's output pipes to close
// after it was killed or exited (a background grandchild may hold them).
const WaitDelay = 2 * time.Second

// Result is the outcome of one command.
type Result struct {
	Stdout   []byte
	Stderr   []byte
	ExitCode int
	// Truncated is set when stdout or stderr exceeded MaxStdout/MaxStderr
	// and was cut. Parsers see a prefix of the output: line-based ones
	// still work, JSON ones fail with a parse error.
	Truncated bool
}

// capWriter keeps the first max bytes written and silently drops the rest,
// so the writer never blocks the command.
type capWriter struct {
	buf       bytes.Buffer
	max       int
	truncated bool
}

func (w *capWriter) Write(p []byte) (int, error) {
	if room := w.max - w.buf.Len(); room < len(p) {
		w.truncated = true
		if room > 0 {
			w.buf.Write(p[:room])
		}
		return len(p), nil
	}
	return w.buf.Write(p)
}

// Runner runs commands. Implementations must be safe for concurrent use.
//
// Run returns an error only when the command could not run at all (not
// installed, context expired, …). A non-zero exit is reported via
// Result.ExitCode with a nil error, because several tools (dnf check-update)
// use exit codes to carry data.
type Runner interface {
	Run(ctx context.Context, name string, args ...string) (Result, error)
	LookPath(name string) bool
}

// OS runs real processes. Commands get LC_ALL=C for parseable output.
// Each command runs in its own process group; when the context ends the
// whole group is killed, so children it spawned cannot keep Run blocked.
type OS struct{}

// Run implements Runner.
func (OS) Run(ctx context.Context, name string, args ...string) (Result, error) {
	if _, err := exec.LookPath(name); err != nil {
		return Result{}, fmt.Errorf("%s: %w", name, ErrNotInstalled)
	}
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Env = append(cmd.Environ(), "LC_ALL=C", "LANG=C", "NO_COLOR=1")
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		// Negative pid: the process group led by the command.
		if err := syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL); err != nil {
			if errors.Is(err, syscall.ESRCH) {
				return os.ErrProcessDone
			}
			return err
		}
		return nil
	}
	cmd.WaitDelay = WaitDelay
	out, errb := &capWriter{max: MaxStdout}, &capWriter{max: MaxStderr}
	cmd.Stdout, cmd.Stderr = out, errb
	err := cmd.Run()
	res := Result{Stdout: out.buf.Bytes(), Stderr: errb.buf.Bytes(), Truncated: out.truncated || errb.truncated}
	if ctx.Err() != nil {
		return res, fmt.Errorf("%s: %w", name, ctx.Err())
	}
	if errors.Is(err, exec.ErrWaitDelay) {
		// The command exited successfully but something it left running
		// still held its output open; keep what was read, which may be
		// incomplete.
		res.Truncated = true
		return res, nil
	}
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		res.ExitCode = ee.ExitCode()
		return res, nil
	}
	if err != nil {
		return res, fmt.Errorf("%s: %w", name, err)
	}
	return res, nil
}

// LookPath reports whether name is on PATH.
func (OS) LookPath(name string) bool {
	_, err := exec.LookPath(name)
	return err == nil
}

// Fake returns canned results keyed by the full command line
// ("name arg1 arg2"). Unknown commands return ErrNotInstalled.
type Fake struct {
	mu      sync.Mutex
	Results map[string]Result
	Errors  map[string]error
	Calls   []string
}

// NewFake returns an empty Fake.
func NewFake() *Fake {
	return &Fake{Results: map[string]Result{}, Errors: map[string]error{}}
}

// Set registers stdout and exit code for a command line.
func (f *Fake) Set(cmdline string, stdout string, exit int) *Fake {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.Results[cmdline] = Result{Stdout: []byte(stdout), ExitCode: exit}
	return f
}

// Run implements Runner.
func (f *Fake) Run(_ context.Context, name string, args ...string) (Result, error) {
	key := strings.TrimSpace(name + " " + strings.Join(args, " "))
	f.mu.Lock()
	defer f.mu.Unlock()
	f.Calls = append(f.Calls, key)
	if err, ok := f.Errors[key]; ok {
		return Result{}, err
	}
	if r, ok := f.Results[key]; ok {
		return r, nil
	}
	return Result{}, fmt.Errorf("%s: %w", name, ErrNotInstalled)
}

// LookPath implements Runner: a binary "exists" if any registered command
// (in Results or Errors) uses it, as with OS, where a command that fails to
// run is still on PATH. An Errors entry wrapping ErrNotInstalled does not
// count.
func (f *Fake) LookPath(name string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	uses := func(k string) bool { return k == name || strings.HasPrefix(k, name+" ") }
	for k := range f.Results {
		if uses(k) {
			return true
		}
	}
	for k, err := range f.Errors {
		if uses(k) && !errors.Is(err, ErrNotInstalled) {
			return true
		}
	}
	return false
}
