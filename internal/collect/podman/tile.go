// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 UncleJS

package podman

import (
	"errors"
	"fmt"
	"strings"

	"github.com/charmbracelet/x/ansi"

	"github.com/UncleJS/tool_osTUI/internal/core"
	"github.com/UncleJS/tool_osTUI/internal/execx"
	"github.com/UncleJS/tool_osTUI/internal/ui"
)

// DashTile is the dashboard summary tile.
func DashTile(c *core.Ctx) core.DashTile {
	return core.DashTile{Title: "Podman", Body: func(w, h int) string { return tileBody(c, w, h) }}
}

func tileBody(c *core.Ctx, w, h int) string {
	th := c.Theme
	it, ok := core.Get[Snapshot](c.Store, Key)
	if !ok {
		return ui.FitBlock(th.Dim("collecting…"), w, h)
	}
	if it.Err != nil && it.Value.empty() {
		msg := it.Err.Error()
		if errors.Is(it.Err, execx.ErrNotInstalled) {
			msg = "podman not installed"
		}
		return ui.FitBlock(th.C(th.Crit).Render(msg), w, h)
	}
	s := it.Value
	n := s.Counts()
	num := func(v int, crit bool) string {
		if crit && v > 0 {
			return th.C(th.Crit).Bold(true).Render(fmt.Sprint(v))
		}
		return th.S().Render(fmt.Sprint(v))
	}
	sep := th.Dim(" · ")
	lines := []string{
		th.C(th.Ok).Render(fmt.Sprint(n.Running)) + th.Dim(" running") + sep + num(n.Exited, false) + th.Dim(" exited"),
		num(n.Failed, true) + th.Dim(" failed") + sep + num(n.Unhealthy, true) + th.Dim(" unhealthy"),
		num(len(s.Pods), false) + th.Dim(" pods") + sep + num(len(s.Images), false) + th.Dim(" images"),
	}
	dn, dsz := s.Dangling()
	recl := dsz
	if d, ok := s.DiskRow("Images"); ok {
		recl = d.Reclaimable
	}
	dang := th.S().Render("0") + th.Dim(" dangling")
	if dn > 0 {
		dang = th.C(th.Warn).Render(fmt.Sprint(dn)) + th.Dim(" dangling")
	}
	if recl > 0 {
		long := dang + sep + th.S().Render(ui.Bytes(recl)) + th.Dim(" reclaimable")
		if ansi.StringWidth(long) > w {
			long = dang + sep + th.S().Render(ui.Bytes(recl)) + th.Dim(" recl.")
		}
		dang = long
	}
	lines = append(lines, dang)
	var errs []string
	if it.Err != nil {
		errs = append(errs, it.Err.Error())
	}
	for _, e := range []string{s.StatsErr, s.ImagesErr, s.DiskErr} {
		if e != "" {
			errs = append(errs, e)
		}
	}
	if len(errs) > 0 {
		// Errors matter more than the reclaimable line.
		if len(lines) >= h && h > 0 {
			lines = lines[:h-1]
		}
		lines = append(lines, th.C(th.Crit).Render(strings.Join(errs, "; ")))
	}
	return ui.FitBlock(strings.Join(lines, "\n"), w, h)
}
