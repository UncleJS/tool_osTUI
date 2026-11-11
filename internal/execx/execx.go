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
	"os/exec"
	"strings"
	"sync"
)

// ErrNotInstalled is returned when the command is not on PATH.
var ErrNotInstalled = errors.New("not installed")

// Result is the outcome of one command.
type Result struct {
	Stdout   []byte
	Stderr   []byte
	ExitCode int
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
type OS struct{}

// Run implements Runner.
func (OS) Run(ctx context.Context, name string, args ...string) (Result, error) {
	if _, err := exec.LookPath(name); err != nil {
		return Result{}, fmt.Errorf("%s: %w", name, ErrNotInstalled)
	}
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Env = append(cmd.Environ(), "LC_ALL=C", "LANG=C", "NO_COLOR=1")
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	err := cmd.Run()
	res := Result{Stdout: out.Bytes(), Stderr: errb.Bytes()}
	if ctx.Err() != nil {
		return res, fmt.Errorf("%s: %w", name, ctx.Err())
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

// LookPath implements Runner: a binary "exists" if any registered command uses it.
func (f *Fake) LookPath(name string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	for k := range f.Results {
		if k == name || strings.HasPrefix(k, name+" ") {
			return true
		}
	}
	return false
}
