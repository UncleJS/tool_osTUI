// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 UncleJS

package podman

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/UncleJS/tool_osTUI/internal/ui"
)

// unixTS accepts a unix-seconds number or an RFC 3339 string (podman has
// used both over the years). Zero and negative values (podman reports
// 0001-01-01 as -62135596800) become the zero time.
type unixTS struct{ time.Time }

func (u *unixTS) UnmarshalJSON(b []byte) error {
	s := strings.Trim(string(b), `"`)
	if s == "" || s == "null" {
		return nil
	}
	if n, err := strconv.ParseInt(s, 10, 64); err == nil {
		if n > 0 {
			u.Time = time.Unix(n, 0)
		}
		return nil
	}
	t, err := time.Parse(time.RFC3339Nano, s)
	if err != nil {
		return nil // unknown format: leave zero rather than failing the whole list
	}
	if t.Year() > 1 {
		u.Time = t
	}
	return nil
}

type psJSON struct {
	ID        string            `json:"Id"`
	Names     []string          `json:"Names"`
	Image     string            `json:"Image"`
	ImageID   string            `json:"ImageID"`
	Command   []string          `json:"Command"`
	Created   unixTS            `json:"Created"`
	StartedAt unixTS            `json:"StartedAt"`
	ExitedAt  unixTS            `json:"ExitedAt"`
	ExitCode  int               `json:"ExitCode"`
	State     string            `json:"State"`
	Status    string            `json:"Status"`
	Pod       string            `json:"Pod"`
	PodName   string            `json:"PodName"`
	IsInfra   bool              `json:"IsInfra"`
	Labels    map[string]string `json:"Labels"`
	Mounts    []string          `json:"Mounts"`
	Restarts  int               `json:"Restarts"`
	Ports     []struct {
		HostIP        string `json:"host_ip"`
		ContainerPort int    `json:"container_port"`
		HostPort      int    `json:"host_port"`
		Range         int    `json:"range"`
		Protocol      string `json:"protocol"`
	} `json:"Ports"`
}

// ParseContainers parses `podman ps -a --format json`.
func ParseContainers(b []byte) ([]Container, error) {
	var raw []psJSON
	if len(bytes.TrimSpace(b)) == 0 {
		return nil, nil
	}
	if err := json.Unmarshal(b, &raw); err != nil {
		return nil, fmt.Errorf("podman ps: %w", err)
	}
	out := make([]Container, 0, len(raw))
	for _, r := range raw {
		// Display strings are sanitized (ui.Sanitize): image names,
		// commands and mount paths are free text that can carry escapes.
		c := Container{
			ID: r.ID, Image: ui.Sanitize(r.Image), ImageID: r.ImageID, Command: ui.SanitizeAll(r.Command),
			State: strings.ToLower(ui.Sanitize(r.State)), Status: ui.Sanitize(r.Status), Health: healthFromStatus(r.Status),
			PodID: r.Pod, PodName: ui.Sanitize(r.PodName), Infra: r.IsInfra, Labels: r.Labels, Mounts: ui.SanitizeAll(r.Mounts),
			Created: r.Created.Time, Started: r.StartedAt.Time, Exited: r.ExitedAt.Time,
			ExitCode: r.ExitCode, Restarts: r.Restarts,
		}
		if len(r.Names) > 0 {
			c.Name = ui.Sanitize(r.Names[0])
		}
		for _, p := range r.Ports {
			c.Ports = append(c.Ports, Port{HostIP: p.HostIP, HostPort: p.HostPort, ContainerPort: p.ContainerPort, Range: max(1, p.Range), Protocol: p.Protocol})
		}
		out = append(out, c)
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].PodID != out[j].PodID {
			return out[i].PodID < out[j].PodID
		}
		return out[i].Name < out[j].Name
	})
	return out, nil
}

// healthFromStatus extracts "healthy", "unhealthy" or "starting" from a
// status such as "Up 14 hours (healthy)".
func healthFromStatus(s string) string {
	i := strings.LastIndex(s, "(")
	j := strings.LastIndex(s, ")")
	if i < 0 || j < i {
		return ""
	}
	h := strings.ToLower(strings.TrimSpace(s[i+1 : j]))
	h = strings.TrimPrefix(h, "health: ")
	switch h {
	case "healthy", "unhealthy", "starting":
		return h
	}
	return ""
}

type podJSON struct {
	ID         string `json:"Id"`
	Name       string `json:"Name"`
	Status     string `json:"Status"`
	Created    unixTS `json:"Created"`
	InfraID    string `json:"InfraId"`
	Containers []struct {
		ID     string `json:"Id"`
		Names  string `json:"Names"`
		Status string `json:"Status"`
	} `json:"Containers"`
}

// ParsePods parses `podman pod ps --format json`.
func ParsePods(b []byte) ([]Pod, error) {
	var raw []podJSON
	if len(bytes.TrimSpace(b)) == 0 {
		return nil, nil
	}
	if err := json.Unmarshal(b, &raw); err != nil {
		return nil, fmt.Errorf("podman pod ps: %w", err)
	}
	out := make([]Pod, 0, len(raw))
	for _, r := range raw {
		p := Pod{ID: r.ID, Name: ui.Sanitize(r.Name), Status: ui.Sanitize(r.Status), Created: r.Created.Time, InfraID: r.InfraID, Containers: len(r.Containers)}
		for _, c := range r.Containers {
			if strings.EqualFold(c.Status, "running") {
				p.Running++
			}
		}
		out = append(out, p)
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

type imageJSON struct {
	ID         string   `json:"Id"`
	Names      []string `json:"Names"`
	Size       int64    `json:"Size"`
	Created    unixTS   `json:"Created"`
	Dangling   bool     `json:"Dangling"`
	Containers int      `json:"Containers"`
}

// ParseImages parses `podman images --format json`. Podman lists an image
// once per tag (with every name each time), so entries are de-duplicated
// by ID. Newest first; dangling images sort last.
func ParseImages(b []byte) ([]Image, error) {
	var raw []imageJSON
	if len(bytes.TrimSpace(b)) == 0 {
		return nil, nil
	}
	if err := json.Unmarshal(b, &raw); err != nil {
		return nil, fmt.Errorf("podman images: %w", err)
	}
	seen := map[string]bool{}
	out := make([]Image, 0, len(raw))
	for _, r := range raw {
		if seen[r.ID] {
			continue
		}
		seen[r.ID] = true
		out = append(out, Image{ID: r.ID, Names: ui.SanitizeAll(r.Names), Size: uint64(max(0, r.Size)), Created: r.Created.Time,
			Dangling: r.Dangling || len(r.Names) == 0, Containers: r.Containers})
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Dangling != out[j].Dangling {
			return !out[i].Dangling
		}
		return out[i].Created.After(out[j].Created)
	})
	return out, nil
}

type dfJSON struct {
	Type           string `json:"Type"`
	Total          int    `json:"Total"`
	Active         int    `json:"Active"`
	RawSize        int64  `json:"RawSize"`
	RawReclaimable int64  `json:"RawReclaimable"`
}

// ParseDiskUsage parses `podman system df --format json`.
func ParseDiskUsage(b []byte) ([]DiskUsage, error) {
	var raw []dfJSON
	if err := json.Unmarshal(b, &raw); err != nil {
		return nil, fmt.Errorf("podman system df: %w", err)
	}
	out := make([]DiskUsage, 0, len(raw))
	for _, r := range raw {
		out = append(out, DiskUsage{Type: r.Type, Total: r.Total, Active: r.Active,
			Size: uint64(max(0, r.RawSize)), Reclaimable: uint64(max(0, r.RawReclaimable))})
	}
	return out, nil
}

// Stat is one raw `podman stats` sample.
type Stat struct {
	ID         string  `json:"ContainerID"`
	Name       string  `json:"Name"`
	CPU        float64 `json:"CPU"` // average since start, as podman reports it
	CPUNano    uint64  `json:"CPUNano"`
	SystemNano uint64  `json:"SystemNano"`
	MemUsage   uint64  `json:"MemUsage"`
	MemLimit   uint64  `json:"MemLimit"`
	MemPerc    float64 `json:"MemPerc"`
	PIDs       uint64  `json:"PIDs"`
}

// ParseStats parses `podman stats --no-stream --format {{json .}}` (one JSON
// object per line, raw numbers). A JSON array is accepted too.
func ParseStats(b []byte) ([]Stat, error) {
	b = bytes.TrimSpace(b)
	if len(b) == 0 {
		return nil, nil
	}
	if b[0] == '[' {
		var out []Stat
		if err := json.Unmarshal(b, &out); err != nil {
			return nil, fmt.Errorf("podman stats: %w", err)
		}
		for i := range out {
			out[i].Name = ui.Sanitize(out[i].Name)
		}
		return out, nil
	}
	var out []Stat
	sc := bufio.NewScanner(bytes.NewReader(b))
	sc.Buffer(make([]byte, 64*1024), 4*1024*1024)
	for sc.Scan() {
		line := bytes.TrimSpace(sc.Bytes())
		if len(line) == 0 {
			continue
		}
		var s Stat
		if err := json.Unmarshal(line, &s); err != nil {
			return nil, fmt.Errorf("podman stats: %w", err)
		}
		s.Name = ui.Sanitize(s.Name)
		out = append(out, s)
	}
	return out, sc.Err()
}
