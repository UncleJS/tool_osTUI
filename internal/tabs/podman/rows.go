// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 UncleJS

package podmantab

import (
	"fmt"
	"strings"
	"time"

	"github.com/UncleJS/tool_osTUI/internal/collect/podman"
	"github.com/UncleJS/tool_osTUI/internal/timefmt"
	"github.com/UncleJS/tool_osTUI/internal/ui"
)

// shortImage drops the default registry prefixes for the table; the detail
// pane shows the full reference.
func shortImage(s string) string {
	for _, p := range []string{"docker.io/library/", "docker.io/"} {
		if strings.HasPrefix(s, p) {
			return s[len(p):]
		}
	}
	return s
}

// stateCell is the coloured state: health wins over "running", exited
// containers show their exit code when it is non-zero.
func stateCell(th *ui.Theme, c podman.Container) string {
	switch {
	case c.Health == "unhealthy":
		return th.C(th.Crit).Bold(true).Render("unhealthy")
	case c.Failed():
		if c.State == "dead" {
			return th.C(th.Crit).Bold(true).Render("dead")
		}
		return th.C(th.Crit).Bold(true).Render(fmt.Sprintf("exit %d", c.ExitCode))
	case c.Health == "starting":
		return th.C(th.Warn).Render("starting")
	case c.Running() && c.Health == "healthy":
		return th.C(th.Ok).Render("healthy")
	case c.Running():
		return th.C(th.Ok).Render("running")
	case c.State == "paused" || c.State == "created" || c.State == "restarting":
		return th.C(th.Warn).Render(c.State)
	default:
		return th.Dim(c.State)
	}
}

func healthCell(th *ui.Theme, h string) string {
	switch h {
	case "healthy":
		return th.C(th.Ok).Render(h)
	case "unhealthy":
		return th.C(th.Crit).Bold(true).Render(h)
	case "":
		return th.Dim("-")
	default:
		return th.C(th.Warn).Render(h)
	}
}

// upCell is "up 3h 12m" for running containers, "5m ago" for exited ones.
func upCell(th *ui.Theme, c podman.Container, now time.Time) string {
	switch {
	case c.Running() && !c.Started.IsZero():
		d := now.Sub(c.Started)
		if d < 0 {
			d = 0
		}
		return th.S().Render(timefmt.Duration(d))
	case !c.Exited.IsZero():
		return th.Dim(timefmt.Ago(now, c.Exited))
	default:
		return th.Dim("-")
	}
}

// containerRows renders the container table. podPorts maps a pod ID to its
// infra container's ports; members whose ports match show "pod" instead.
func containerRows(th *ui.Theme, cs []podman.Container, podPorts map[string]string, w int, now time.Time) ([]ui.Column, [][]string) {
	wide, mid := w >= 110, w >= 80
	cols := []ui.Column{{Title: "NAME"}}
	if mid {
		cols = append(cols, ui.Column{Title: "POD", Width: 16}, ui.Column{Title: "IMAGE"})
	}
	cols = append(cols,
		ui.Column{Title: "STATE", Width: 9},
		ui.Column{Title: "CPU%", Width: 6, Right: true},
		ui.Column{Title: "MEM", Width: 9, Right: true},
	)
	if mid {
		cols = append(cols, ui.Column{Title: "UP", Width: 8})
	}
	if wide {
		cols = append(cols, ui.Column{Title: "PORTS"})
	}
	rows := make([][]string, 0, len(cs))
	for _, c := range cs {
		cpu, mem := th.Dim("-"), th.Dim("-")
		if c.HasStats && c.Running() {
			cpu = th.C(th.Level(c.CPU)).Render(fmt.Sprintf("%.1f", c.CPU))
			mem = th.S().Render(ui.Bytes(c.Mem))
		}
		row := []string{th.S().Render(c.Name)}
		if mid {
			pod := th.Dim("-")
			if c.PodName != "" {
				pod = th.C(th.Info).Render(c.PodName)
			}
			row = append(row, pod, th.Dim(shortImage(c.Image)))
		}
		row = append(row, stateCell(th, c), cpu, mem)
		if mid {
			row = append(row, upCell(th, c, now))
		}
		if wide {
			ports := th.Dim(orDash(c.PortsString()))
			if pp, ok := podPorts[c.PodID]; ok && pp != "" && pp == c.PortsString() {
				// Pod members share the pod's network; its ports are listed
				// once, in the Pods view.
				ports = th.Dim("pod")
			}
			row = append(row, ports)
		}
		rows = append(rows, row)
	}
	return cols, rows
}

func podRows(th *ui.Theme, ps []podman.Pod, ports map[string]string, w int, now time.Time) ([]ui.Column, [][]string) {
	mid, wide := w >= 70, w >= 100
	cols := []ui.Column{
		{Title: "NAME"},
		{Title: "STATUS", Width: 9},
		{Title: "RUNNING", Width: 7, Right: true},
	}
	if mid {
		cols = append(cols, ui.Column{Title: "CREATED", Width: 19}, ui.Column{Title: "AGE", Width: 8})
	}
	cols = append(cols, ui.Column{Title: "ID", Width: 12})
	if wide {
		cols = append(cols, ui.Column{Title: "PORTS"})
	}
	rows := make([][]string, 0, len(ps))
	for _, p := range ps {
		st := strings.ToLower(p.Status)
		var stCell string
		switch {
		case st == "running" && p.Running == p.Containers:
			stCell = th.C(th.Ok).Render(st)
		case st == "running" || st == "degraded":
			stCell = th.C(th.Warn).Render(st)
		case st == "error" || st == "dead":
			stCell = th.C(th.Crit).Bold(true).Render(st)
		default:
			stCell = th.Dim(st)
		}
		run := fmt.Sprintf("%d/%d", p.Running, p.Containers)
		runCell := th.S().Render(run)
		if p.Running < p.Containers {
			runCell = th.C(th.Warn).Render(run)
		}
		row := []string{th.S().Render(p.Name), stCell, runCell}
		if mid {
			age, created := "-", "-"
			if !p.Created.IsZero() {
				age = timefmt.Duration(max(0, now.Sub(p.Created)))
				created = timefmt.Local(p.Created)
			}
			row = append(row, th.Dim(created), th.Dim(age))
		}
		row = append(row, th.Dim(shortID(p.ID)))
		if wide {
			row = append(row, th.Dim(orDash(ports[p.ID])))
		}
		rows = append(rows, row)
	}
	return cols, rows
}

func imageRows(th *ui.Theme, is []podman.Image, w int, now time.Time) ([]ui.Column, [][]string) {
	mid := w >= 70
	cols := []ui.Column{
		{Title: "IMAGE"},
		{Title: "ID", Width: 12},
		{Title: "SIZE", Width: 10, Right: true},
		{Title: "USED", Width: 4, Right: true},
	}
	if mid {
		cols = append(cols, ui.Column{Title: "CREATED", Width: 19}, ui.Column{Title: "AGE", Width: 8})
	}
	rows := make([][]string, 0, len(is))
	for _, im := range is {
		name := th.S().Render(shortImage(im.Name()))
		if len(im.Names) > 1 {
			name += th.Dim(fmt.Sprintf(" +%d tags", len(im.Names)-1))
		}
		if im.Dangling {
			name = th.C(th.Warn).Render(im.Name()) + th.Dim(" dangling")
		}
		used := th.Dim("0")
		if im.Containers > 0 {
			used = th.S().Render(fmt.Sprint(im.Containers))
		}
		row := []string{name, th.Dim(shortID(im.ID)), th.S().Render(ui.Bytes(im.Size)), used}
		if mid {
			age := "-"
			if !im.Created.IsZero() {
				age = timefmt.Duration(max(0, now.Sub(im.Created)))
			}
			row = append(row, th.Dim(timefmt.Local(im.Created)), th.Dim(age))
		}
		rows = append(rows, row)
	}
	return cols, rows
}
