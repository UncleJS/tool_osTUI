// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 UncleJS

package podman

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/UncleJS/tool_osTUI/internal/execx"
	"github.com/UncleJS/tool_osTUI/internal/ui"
)

// Mount is one mount from `podman container inspect`.
type Mount struct {
	Type        string // volume, bind, tmpfs, …
	Name        string // volume name
	Source      string
	Destination string
	RW          bool
}

// String renders "volume data -> /var/lib/mysql (rw)".
func (m Mount) String() string {
	src := m.Name
	if src == "" {
		src = m.Source
	}
	mode := "ro"
	if m.RW {
		mode = "rw"
	}
	return fmt.Sprintf("%s %s -> %s (%s)", m.Type, src, m.Destination, mode)
}

// Detail is the subset of `podman container inspect` the detail pane shows.
// Environment variables are deliberately not read (they often hold secrets).
type Detail struct {
	ID, Name, ImageName string
	Path                string
	Args                []string
	Entrypoint, Cmd     []string
	WorkingDir, User    string
	Mounts              []Mount
	Labels              int
	RestartCount        int
	Created, Started    time.Time
	Finished            time.Time
	Health              string
	FailingStreak       int
	StateError          string
}

// CommandLine renders the full command (path + args).
func (d Detail) CommandLine() string {
	parts := append([]string{d.Path}, d.Args...)
	return strings.TrimSpace(strings.Join(parts, " "))
}

type inspectJSON struct {
	ID           string `json:"Id"`
	Name         string `json:"Name"`
	ImageName    string `json:"ImageName"`
	Path         string `json:"Path"`
	Args         []string
	Created      string `json:"Created"`
	RestartCount int    `json:"RestartCount"`
	State        struct {
		Error      string `json:"Error"`
		StartedAt  string `json:"StartedAt"`
		FinishedAt string `json:"FinishedAt"`
		Health     *struct {
			Status        string `json:"Status"`
			FailingStreak int    `json:"FailingStreak"`
		} `json:"Health"`
	} `json:"State"`
	Config struct {
		Cmd        []string          `json:"Cmd"`
		Entrypoint json.RawMessage   `json:"Entrypoint"` // string or []string
		Labels     map[string]string `json:"Labels"`
		WorkingDir string            `json:"WorkingDir"`
		User       string            `json:"User"`
	} `json:"Config"`
	Mounts []struct {
		Type        string `json:"Type"`
		Name        string `json:"Name"`
		Source      string `json:"Source"`
		Destination string `json:"Destination"`
		RW          bool   `json:"RW"`
	} `json:"Mounts"`
}

func parseTime(s string) time.Time {
	t, err := time.Parse(time.RFC3339Nano, s)
	if err != nil || t.Year() <= 1 {
		return time.Time{}
	}
	return t
}

// ParseInspect parses `podman container inspect <id> --format json`.
func ParseInspect(b []byte) (Detail, error) {
	var raw []inspectJSON
	if err := json.Unmarshal(b, &raw); err != nil {
		return Detail{}, fmt.Errorf("podman inspect: %w", err)
	}
	if len(raw) == 0 {
		return Detail{}, fmt.Errorf("podman inspect: no such container")
	}
	r := raw[0]
	d := Detail{
		ID: r.ID, Name: ui.Sanitize(r.Name), ImageName: ui.Sanitize(r.ImageName), Path: ui.Sanitize(r.Path), Args: ui.SanitizeAll(r.Args),
		Cmd: ui.SanitizeAll(r.Config.Cmd), WorkingDir: ui.Sanitize(r.Config.WorkingDir), User: ui.Sanitize(r.Config.User),
		Labels: len(r.Config.Labels), RestartCount: r.RestartCount, StateError: ui.Sanitize(r.State.Error),
		Created: parseTime(r.Created), Started: parseTime(r.State.StartedAt), Finished: parseTime(r.State.FinishedAt),
	}
	if len(r.Config.Entrypoint) > 0 {
		var list []string
		var one string
		if json.Unmarshal(r.Config.Entrypoint, &list) == nil {
			d.Entrypoint = ui.SanitizeAll(list)
		} else if json.Unmarshal(r.Config.Entrypoint, &one) == nil && one != "" {
			d.Entrypoint = []string{ui.Sanitize(one)}
		}
	}
	if r.State.Health != nil {
		d.Health, d.FailingStreak = ui.Sanitize(r.State.Health.Status), r.State.Health.FailingStreak
	}
	for _, m := range r.Mounts {
		d.Mounts = append(d.Mounts, Mount{Type: ui.Sanitize(m.Type), Name: ui.Sanitize(m.Name), Source: ui.Sanitize(m.Source), Destination: ui.Sanitize(m.Destination), RW: m.RW})
	}
	return d, nil
}

// Inspect runs `podman container inspect` for one container.
func Inspect(ctx context.Context, r execx.Runner, id string) (Detail, error) {
	res, err := r.Run(ctx, "podman", "container", "inspect", id, "--format", "json")
	if err != nil {
		return Detail{}, err
	}
	if res.ExitCode != 0 {
		msg := ui.Sanitize(strings.TrimSpace(string(res.Stderr)))
		if msg == "" {
			msg = fmt.Sprintf("exit status %d", res.ExitCode)
		}
		return Detail{}, fmt.Errorf("podman inspect: %s", msg)
	}
	return ParseInspect(res.Stdout)
}
