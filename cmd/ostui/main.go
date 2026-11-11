// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 UncleJS

// Command ostui is a terminal dashboard for OS insights.
package main

import (
	"flag"
	"fmt"
	"os"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/UncleJS/tool_osTUI/internal/app"
	"github.com/UncleJS/tool_osTUI/internal/collect/cpu"
	"github.com/UncleJS/tool_osTUI/internal/collect/disk"
	"github.com/UncleJS/tool_osTUI/internal/collect/journal"
	"github.com/UncleJS/tool_osTUI/internal/collect/mem"
	netc "github.com/UncleJS/tool_osTUI/internal/collect/net"
	"github.com/UncleJS/tool_osTUI/internal/collect/podman"
	"github.com/UncleJS/tool_osTUI/internal/collect/power"
	"github.com/UncleJS/tool_osTUI/internal/collect/proc"
	"github.com/UncleJS/tool_osTUI/internal/collect/security"
	"github.com/UncleJS/tool_osTUI/internal/collect/sensors"
	"github.com/UncleJS/tool_osTUI/internal/collect/storage"
	"github.com/UncleJS/tool_osTUI/internal/collect/sysinfo"
	"github.com/UncleJS/tool_osTUI/internal/collect/systemd"
	"github.com/UncleJS/tool_osTUI/internal/collect/updates"
	"github.com/UncleJS/tool_osTUI/internal/core"
	"github.com/UncleJS/tool_osTUI/internal/execx"
	"github.com/UncleJS/tool_osTUI/internal/state"
	"github.com/UncleJS/tool_osTUI/internal/tabs/dashboard"
	"github.com/UncleJS/tool_osTUI/internal/tabs/logs"
	"github.com/UncleJS/tool_osTUI/internal/tabs/network"
	podmantab "github.com/UncleJS/tool_osTUI/internal/tabs/podman"
	"github.com/UncleJS/tool_osTUI/internal/tabs/processes"
	securitytab "github.com/UncleJS/tool_osTUI/internal/tabs/security"
	storagetab "github.com/UncleJS/tool_osTUI/internal/tabs/storage"
	systemdtab "github.com/UncleJS/tool_osTUI/internal/tabs/systemd"
	updatestab "github.com/UncleJS/tool_osTUI/internal/tabs/updates"
	"github.com/UncleJS/tool_osTUI/internal/ui"
)

var version = "dev"

func usage() {
	fmt.Fprintf(os.Stderr, `ostui %s — OS insights TUI

Usage:
  ostui                 start the dashboard
  ostui check-updates   check all update sources and save the result (for the timer)
  ostui --version       print the version

© 2026 UncleJS — Licensed under AGPL-3.0-or-later
`, version)
}

func main() {
	flag.Usage = usage
	showVersion := flag.Bool("version", false, "print version and exit")
	flag.Parse()
	if *showVersion {
		fmt.Println("ostui", version)
		return
	}

	c, err := newCtx()
	if err != nil {
		fmt.Fprintln(os.Stderr, "ostui:", err)
		os.Exit(1)
	}

	switch flag.Arg(0) {
	case "":
		if err := runTUI(c); err != nil {
			fmt.Fprintln(os.Stderr, "ostui:", err)
			os.Exit(1)
		}
	case "check-updates":
		os.Exit(checkUpdates(c))
	default:
		usage()
		os.Exit(2)
	}
}

func newCtx() (*core.Ctx, error) {
	paths, err := state.DefaultPaths()
	if err != nil {
		return nil, err
	}
	cfg, err := state.LoadConfig(paths)
	if err != nil {
		fmt.Fprintln(os.Stderr, "ostui: warning:", err, "(using defaults)")
	}
	th := ui.ByName(cfg.Theme)
	return &core.Ctx{
		Store: core.NewStore(), Theme: &th, Run: execx.OS{},
		Config: cfg, Paths: paths, Version: version,
	}, nil
}

func runTUI(c *core.Ctx) error {
	modules := []core.Component{
		sysinfo.NewModule(c),
		cpu.NewModule(c),
		mem.NewModule(c),
		disk.NewModule(c),
		updates.NewModule(c),
		journal.NewSummaryModule(c),
		proc.NewModule(c),
		netc.NewModule(c),
		podman.NewModule(c),
		systemd.NewModule(c),
		sensors.NewModule(c),
		power.NewModule(c),
		storage.NewModule(c),
		security.NewModule(c),
	}
	// Each tile opens its tab when clicked.
	tiles := []core.DashTile{
		onTab(updates.DashTile(c), "Updates"),
		onTab(systemd.DashTile(c), "systemd"),
		onTab(journal.DashTile(c), "Logs"),
		onTab(podman.DashTile(c), "Podman"),
		onTab(netc.DashTile(c), "Network"),
		onTab(proc.DashTile(c), "Processes"),
		onTab(sensors.DashTile(c), "Storage"),
		onTab(power.DashTile(c), "Storage"),
		onTab(storage.DashTile(c), "Storage"),
		onTab(security.DashTile(c), "Security"),
	}
	badges := []dashboard.HeaderBadge{
		systemd.RebootBadge(c),
	}

	tabs := []core.Tab{
		dashboard.New(c, tiles, badges),
		logs.NewTab(c),
		processes.NewTab(c),
		network.NewTab(c),
		podmantab.NewTab(c),
		systemdtab.NewTab(c),
		storagetab.NewTab(c),
		securitytab.NewTab(c),
		updatestab.NewTab(c),
	}
	opts := []tea.ProgramOption{tea.WithAltScreen()}
	if c.Config.MouseEnabled() {
		opts = append(opts, tea.WithMouseCellMotion())
	}
	_, err := tea.NewProgram(app.New(c, modules, tabs), opts...).Run()
	return err
}

func onTab(t core.DashTile, tab string) core.DashTile {
	t.Tab = tab
	return t
}

func checkUpdates(c *core.Ctx) int {
	return updates.RunCLI(c)
}
