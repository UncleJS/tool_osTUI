// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 UncleJS

// Package podman collects the user's rootless podman containers, pods,
// images, live stats and disk usage through the podman CLI.
//
// Containers and pods refresh on every poll (Medium interval). Stats only
// run while something is running; images and `system df` refresh on a
// slower internal schedule.
package podman

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync/atomic"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/UncleJS/tool_osTUI/internal/core"
	"github.com/UncleJS/tool_osTUI/internal/execx"
	"github.com/UncleJS/tool_osTUI/internal/ui"
)

// Key is the store key.
const Key = "podman"

// Port is one published port mapping.
type Port struct {
	HostIP        string
	HostPort      int
	ContainerPort int
	Range         int
	Protocol      string
}

// String renders "127.0.0.1:8080->80/tcp" (podman style).
func (p Port) String() string {
	rng := func(n int) string {
		if p.Range > 1 {
			return fmt.Sprintf("%d-%d", n, n+p.Range-1)
		}
		return fmt.Sprint(n)
	}
	proto := p.Protocol
	if proto == "" {
		proto = "tcp"
	}
	if p.HostPort == 0 {
		return rng(p.ContainerPort) + "/" + proto
	}
	host := rng(p.HostPort)
	if p.HostIP != "" && p.HostIP != "0.0.0.0" {
		host = p.HostIP + ":" + host
	}
	return host + "->" + rng(p.ContainerPort) + "/" + proto
}

// Container is one container from `podman ps -a`, plus live stats.
type Container struct {
	ID, Name, Image, ImageID string
	Command                  []string
	State                    string // running, exited, created, paused, …
	Status                   string // podman's human status, e.g. "Up 14 hours (healthy)"
	Health                   string // healthy, unhealthy, starting or ""
	PodID, PodName           string
	Infra                    bool
	Labels                   map[string]string
	Mounts                   []string // destinations
	Ports                    []Port
	Created, Started, Exited time.Time
	ExitCode                 int
	Restarts                 int

	// Live stats; HasStats is false until a stats sample covered it.
	HasStats bool
	CPU      float64 // percent of one core (may exceed 100)
	Mem      uint64
	MemLimit uint64
	MemPct   float64
	PIDs     uint64
}

// Running reports State == running.
func (c Container) Running() bool { return c.State == "running" }

// Failed reports a container that exited non-zero or died.
func (c Container) Failed() bool {
	return (c.State == "exited" || c.State == "stopped") && c.ExitCode != 0 || c.State == "dead"
}

// PortsString joins the port mappings.
func (c Container) PortsString() string {
	parts := make([]string, 0, len(c.Ports))
	for _, p := range c.Ports {
		parts = append(parts, p.String())
	}
	return strings.Join(parts, ", ")
}

// Pod is one pod from `podman pod ps`.
type Pod struct {
	ID, Name, Status string
	InfraID          string
	Created          time.Time
	Containers       int
	Running          int
}

// Image is one image from `podman images`.
type Image struct {
	ID         string
	Names      []string // repo:tag; empty for dangling images
	Size       uint64
	Created    time.Time
	Dangling   bool
	Containers int
}

// Name returns the first repo:tag or "<none>".
func (i Image) Name() string {
	if len(i.Names) == 0 {
		return "<none>"
	}
	return i.Names[0]
}

// DiskUsage is one row of `podman system df`.
type DiskUsage struct {
	Type          string // Images, Containers, Local Volumes
	Total, Active int
	Size          uint64
	Reclaimable   uint64
}

// Snapshot is the podman state.
type Snapshot struct {
	Containers []Container
	Pods       []Pod
	Images     []Image
	Disk       []DiskUsage

	StatsAt, ImagesAt, DiskAt time.Time
	// Partial errors: the previous values are kept next to them.
	PodsErr, StatsErr, ImagesErr, DiskErr string
}

func (s Snapshot) empty() bool {
	return len(s.Containers) == 0 && len(s.Pods) == 0 && len(s.Images) == 0 && len(s.Disk) == 0
}

// Counts summarises the non-infra containers.
type Counts struct {
	Total, Running, Exited, Failed, Unhealthy, Paused, Infra int
}

// Counts returns container counts (infra containers counted separately).
func (s Snapshot) Counts() Counts {
	var n Counts
	for _, c := range s.Containers {
		if c.Infra {
			n.Infra++
			continue
		}
		n.Total++
		switch {
		case c.Running():
			n.Running++
		case c.State == "paused":
			n.Paused++
		case c.State == "exited" || c.State == "stopped" || c.State == "dead":
			n.Exited++
		}
		if c.Failed() {
			n.Failed++
		}
		if c.Health == "unhealthy" {
			n.Unhealthy++
		}
	}
	return n
}

// Dangling returns the number and total size of dangling images.
func (s Snapshot) Dangling() (int, uint64) {
	var n int
	var sz uint64
	for _, i := range s.Images {
		if i.Dangling {
			n++
			sz += i.Size
		}
	}
	return n, sz
}

// DiskRow returns the system df row of the given type.
func (s Snapshot) DiskRow(typ string) (DiskUsage, bool) {
	for _, d := range s.Disk {
		if d.Type == typ {
			return d, true
		}
	}
	return DiskUsage{}, false
}

// Collector gathers snapshots. It is used from one goroutine at a time
// (the Poller never overlaps collections); only force is touched from the
// update loop, hence atomic.
type Collector struct {
	Run       execx.Runner
	SlowEvery time.Duration // images + system df; default 60s
	Now       func() time.Time

	force   atomic.Bool
	prev    Snapshot
	have    bool
	prevCPU map[string][2]uint64 // id -> CPUNano, SystemNano
}

// Force makes the next collection refresh the slow parts too.
func (c *Collector) Force() { c.force.Store(true) }

func (c *Collector) now() time.Time {
	if c.Now != nil {
		return c.Now()
	}
	return time.Now()
}

func (c *Collector) run(ctx context.Context, args ...string) ([]byte, error) {
	res, err := c.Run.Run(ctx, "podman", args...)
	if err != nil {
		return nil, err
	}
	if res.ExitCode != 0 {
		msg := strings.TrimSpace(string(res.Stderr))
		if i := strings.IndexByte(msg, '\n'); i >= 0 {
			msg = msg[:i]
		}
		msg = ui.Sanitize(msg)
		if msg == "" {
			msg = fmt.Sprintf("exit status %d", res.ExitCode)
		}
		return nil, fmt.Errorf("podman %s: %s", args[0], msg)
	}
	return res.Stdout, nil
}

// Collect takes one snapshot. It fails only when `podman ps` fails; the
// other parts record their errors in the snapshot and keep old values.
func (c *Collector) Collect(ctx context.Context) (Snapshot, error) {
	now := c.now()
	force := c.force.Swap(false)
	out, err := c.run(ctx, "ps", "-a", "--format", "json")
	if err != nil {
		return Snapshot{}, err
	}
	ctrs, err := ParseContainers(out)
	if err != nil {
		return Snapshot{}, err
	}
	snap := c.prev
	snap.Containers = ctrs

	if out, err := c.run(ctx, "pod", "ps", "--format", "json"); err != nil {
		snap.PodsErr = err.Error()
	} else if pods, err := ParsePods(out); err != nil {
		snap.PodsErr = err.Error()
	} else {
		snap.Pods, snap.PodsErr = pods, ""
	}
	podNames := map[string]string{}
	for _, p := range snap.Pods {
		podNames[p.ID] = p.Name
	}
	running := 0
	for i := range snap.Containers {
		ct := &snap.Containers[i]
		if ct.PodName == "" && ct.PodID != "" {
			ct.PodName = podNames[ct.PodID]
		}
		if ct.Running() {
			running++
		}
	}

	if running > 0 {
		c.stats(ctx, &snap, now)
	} else {
		snap.StatsErr = ""
		c.prevCPU = nil
	}

	slow := c.SlowEvery
	if slow <= 0 {
		slow = 60 * time.Second
	}
	if force || !c.have || now.Sub(snap.ImagesAt) >= slow {
		if out, err := c.run(ctx, "images", "--format", "json"); err != nil {
			snap.ImagesErr = err.Error()
		} else if imgs, err := ParseImages(out); err != nil {
			snap.ImagesErr = err.Error()
		} else {
			snap.Images, snap.ImagesErr = imgs, ""
		}
		snap.ImagesAt = now
	}
	if force || !c.have || now.Sub(snap.DiskAt) >= slow {
		if out, err := c.run(ctx, "system", "df", "--format", "json"); err != nil {
			snap.DiskErr = err.Error()
		} else if df, err := ParseDiskUsage(out); err != nil {
			snap.DiskErr = err.Error()
		} else {
			snap.Disk, snap.DiskErr = df, ""
		}
		snap.DiskAt = now
	}

	// Every slice in snap is replaced, never mutated, by later
	// collections, so sharing them with c.prev is safe.
	c.prev, c.have = snap, true
	return snap, nil
}

// stats runs `podman stats` and merges live CPU/memory into snap. CPU% is
// computed from the CPUNano/SystemNano delta since the previous sample;
// the first sample falls back to podman's average since start.
func (c *Collector) stats(ctx context.Context, snap *Snapshot, now time.Time) {
	out, err := c.run(ctx, "stats", "--no-stream", "--format", "{{json .}}")
	var stats []Stat
	if err == nil {
		stats, err = ParseStats(out)
	}
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
			err = fmt.Errorf("podman stats: timed out")
		}
		snap.StatsErr = err.Error()
		// Keep showing the last good sample next to the error.
		old := make(map[string]Container, len(c.prev.Containers))
		for _, o := range c.prev.Containers {
			old[o.ID] = o
		}
		for i := range snap.Containers {
			ct := &snap.Containers[i]
			if o, ok := old[ct.ID]; ok && o.HasStats && ct.Running() {
				ct.HasStats, ct.CPU, ct.Mem, ct.MemLimit, ct.MemPct, ct.PIDs = true, o.CPU, o.Mem, o.MemLimit, o.MemPct, o.PIDs
			}
		}
		return
	}
	byID := make(map[string]Stat, len(stats))
	next := make(map[string][2]uint64, len(stats))
	for _, s := range stats {
		byID[s.ID] = s
		next[s.ID] = [2]uint64{s.CPUNano, s.SystemNano}
	}
	for i := range snap.Containers {
		ct := &snap.Containers[i]
		s, ok := byID[ct.ID]
		if !ok || !ct.Running() {
			continue
		}
		ct.HasStats = true
		ct.CPU = s.CPU
		if p, ok := c.prevCPU[ct.ID]; ok && s.SystemNano > p[1] && s.CPUNano >= p[0] {
			ct.CPU = 100 * float64(s.CPUNano-p[0]) / float64(s.SystemNano-p[1])
		}
		ct.Mem, ct.MemLimit, ct.MemPct, ct.PIDs = s.MemUsage, s.MemLimit, s.MemPerc, s.PIDs
	}
	c.prevCPU = next
	snap.StatsAt, snap.StatsErr = now, ""
}

// SortedContainers returns the containers ordered for display: running
// first, then by pod name and container name.
func SortedContainers(cs []Container) []Container {
	out := append([]Container(nil), cs...)
	rank := func(c Container) int {
		switch {
		case c.Failed() || c.Health == "unhealthy":
			return 0
		case c.Running():
			return 1
		default:
			return 2
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if rank(a) != rank(b) {
			return rank(a) < rank(b)
		}
		if a.PodName != b.PodName {
			return a.PodName < b.PodName
		}
		return a.Name < b.Name
	})
	return out
}

type module struct {
	p   *core.Poller[Snapshot]
	col *Collector
}

func (m *module) Init() tea.Cmd { return m.p.Init() }

func (m *module) Update(msg tea.Msg) tea.Cmd {
	if _, ok := msg.(core.RefreshMsg); ok {
		m.col.Force()
	}
	return m.p.Update(msg)
}

// NewModule polls podman on the Medium interval.
func NewModule(c *core.Ctx) core.Component {
	col := &Collector{Run: c.Run}
	return &module{col: col, p: &core.Poller[Snapshot]{
		Key: Key, Every: core.Seconds(c.Config.Refresh.Medium), Timeout: 30 * time.Second,
		Store: c.Store, Fn: col.Collect,
	}}
}
