# ostui

[![License: AGPL v3](https://img.shields.io/badge/License-AGPL_v3-blue.svg)](LICENSE)
[![Go](https://img.shields.io/badge/Go-1.27-00ADD8?logo=go&logoColor=white)](go.mod)
[![Bubble Tea](https://img.shields.io/badge/TUI-Bubble_Tea-ff69b4)](https://github.com/charmbracelet/bubbletea)
[![Podman](https://img.shields.io/badge/build-Podman_%2B_Quadlet-892CA0?logo=podman&logoColor=white)](quadlet/ostui.build)
[![Platform](https://img.shields.io/badge/platform-Fedora_Linux-51A2DA?logo=fedora&logoColor=white)](https://fedoraproject.org)

A terminal dashboard for your own Fedora/RHEL machine: updates, CPU, memory, disks,
logs, processes, network, Podman, systemd, storage health, sensors and security
signals in one place. It only reads local state and never uses `sudo`; anything
that needs root shows `n/a (needs privilege)`.

## Table of Contents

- [Features](#features)
- [Requirements](#requirements)
- [Install](#install)
- [Usage](#usage)
  - [Global keys](#global-keys)
  - [Tabs](#tabs)
  - [Tab keys](#tab-keys)
  - [Mouse](#mouse)
  - [Background update checks](#background-update-checks)
- [Configuration and state](#configuration-and-state)
- [Lifecycle scripts](#lifecycle-scripts)
- [Development](#development)
- [Project layout](#project-layout)
- [License](#license)

## Features

- **Dashboard**: host, Fedora release, kernel, uptime, load and a "reboot
  needed" badge; per-core CPU bars with a history sparkline; RAM and swap;
  disk usage per filesystem (btrfs subvolumes merged); tiles for updates,
  journal errors, systemd, Podman, network, processes, sensors, power, disk
  I/O and security.
- **Updates**: dnf (with security advisories), Flatpak, firmware (fwupd) and
  Podman auto-update images, with the time of the last check. Checks run on
  start when the last one is older than 6 hours, on `u`, and from a user timer.
- **Logs**: journal reader with per-level filters, system/user scope, unit,
  time range, text search, follow mode and a detail view.
- **Processes**, **Network**, **Podman**, **systemd**, **Storage** and
  **Security** views (see [Tabs](#tabs)).
- Dark theme by default, light theme on `T`, saved in the config file.
- Times are shown in local time as `yyyy-MM-dd HH:mm:ss`; stored timestamps
  are UTC.

[↑ Back to TOC](#table-of-contents)

## Requirements

- Fedora Linux (developed on Fedora 44 Workstation).
- Rootless `podman` and a systemd user session (to build and for the timer).
- Optional, read at runtime when present: `dnf`, `flatpak`, `fwupdmgr`,
  `podman`, `journalctl`, `systemd-analyze`, UDisks2, UPower /
  power-profiles-daemon, firewalld.

Nothing is compiled or installed on the host: the binary is built in a
container and copied to `~/.local/bin/ostui`. It runs on the host because it
has to read the host's `/proc`, `/sys`, journal and D-Bus.

[↑ Back to TOC](#table-of-contents)

## Install

```bash
scripts/install.sh     # build in a container, install ~/.local/bin/ostui and the timer units
scripts/start.sh       # enable the background update-check timer
ostui                  # launch the dashboard
```

Make sure `~/.local/bin` is on your `PATH`.

[↑ Back to TOC](#table-of-contents)

## Usage

```text
ostui                 start the TUI
ostui check-updates   run all update checks headless and save the result
ostui --version       print the version
```

### Global keys

| Key | Action |
|-----|--------|
| `1`–`9`, `tab` / `shift+tab`, `l` / `h` | switch tab |
| `r` | refresh the current data |
| `u` | check for updates now |
| `T` | toggle dark / light theme (on Processes and Logs, `T` keeps its tab meaning) |
| `?` | help (shows the keys of the active tab) |
| `q`, `ctrl+c` | quit |

While a text input is focused (for example after `/`), keys go to the input;
`enter` applies and `esc` cancels.

[↑ Back to TOC](#table-of-contents)

### Tabs

| # | Tab | Shows |
|---|-----|-------|
| 1 | Dashboard | system header, CPU, memory, disks and summary tiles |
| 2 | Logs | journal entries filtered by level, scope, unit, time and text |
| 3 | Processes | sortable, filterable process table with a detail pane |
| 4 | Network | interfaces with rates, online/DNS status, listening ports |
| 5 | Podman | containers, pods, images and disk usage (rootless) |
| 6 | systemd | failed units, timers, boot time, reboot needed |
| 7 | Storage | disk I/O, drive health, btrfs allocation, biggest dirs in `$HOME`, sensors and power |
| 8 | Security | SELinux mode, AVC denials, failed logins, firewalld zones |
| 9 | Updates | every pending update per source, last check and errors |

Press `?` in a tab to see its own keys; they are also listed below.

[↑ Back to TOC](#table-of-contents)

### Tab keys

| Tab | Keys |
|-----|------|
| Logs | `enter` details · `/` search · `U` unit · `L` pick levels (`0`–`7` toggle, `a` all) · `+` / `-` max level · `p` level preset · `s` system/user · `T` time range · `f` follow · `x` clear unit and search · `R` re-run query |
| Processes | `c` / `m` / `p` / `n` sort by CPU, memory, PID, name (again: reverse) · `/` filter · `T` tree view · `enter` details |
| Network | `i` / `o` focus interfaces or ports · `/` filter ports |
| Podman | `c` / `p` / `i` containers, pods, images · `/` filter · `enter` container details |
| systemd | `f` / `t` / `b` failed units, timers, boot blame · `s` scope all/system/user · `a` show/hide healthcheck timers · `enter` journal of the unit |
| Storage | `s` scan `$HOME` for the biggest directories · `esc` cancel the scan · `r` refresh (re-reads drive health) |
| Security | `a` / `f` / `z` / `w` focus AVC denials, failed logins, zones, last logins · `enter` details · `r` re-check now |
| Updates | `a` / `d` / `f` / `w` / `c` all, dnf, flatpak, firmware, containers · `/` filter · `u` check now |

Tables scroll with `↑` `↓`, `j` `k`, `pgup` `pgdn` (and `g` / `G` in Logs);
`esc` closes a detail pane or clears a filter.

[↑ Back to TOC](#table-of-contents)

### Mouse

- Click a tab in the tab bar to switch to it.
- Click a dashboard tile to open its tab (CPU and memory open Processes,
  disks open Storage, and so on).
- Click a table or list row to select it; click the selected row again to
  open its details (same as `enter`). In tabs with several tables, the
  first click focuses the table.
- Click a key hint in the footer to press that key (`c/m/p/n` sends the key
  you click on).
- The wheel scrolls the table under the pointer.
- While the mouse is on, the terminal sends drags to ostui: hold `Shift` to
  select and copy text.
- Turn it off with `mouse = false` in `~/.config/ostui/config.toml`.

[↑ Back to TOC](#table-of-contents)

### Background update checks

`ostui-updates.timer` (a systemd **user** timer) runs `ostui check-updates`
every 6 hours, so the dashboard shows fresh counts even when the TUI was not
open. Check it with:

```bash
systemctl --user list-timers ostui-updates.timer
journalctl --user -u ostui-updates.service
```

[↑ Back to TOC](#table-of-contents)

## Configuration and state

| File | Content |
|------|---------|
| `~/.config/ostui/config.toml` | theme, `mouse` (default `true`), update-check interval (hours) and refresh intervals (seconds) |
| `~/.local/state/ostui/updates.json` | last update-check results; timestamps in UTC (`…_UTC` fields, ISO 8601 with `Z`) |

The TUI shows local time. Log output (`ostui check-updates`, the
lifecycle scripts) uses the same `yyyy-MM-dd HH:mm:ss` layout in UTC.

A missing config file means defaults. An invalid one is reported and the
defaults are used.

[↑ Back to TOC](#table-of-contents)

## Lifecycle scripts

All scripts live in `scripts/`, use `set -euo pipefail`, accept `-h` /
`--help`, work from any directory and are safe to re-run. They only call
`podman` and `systemctl --user`; builds and tests run in containers. Shared
names are in `scripts/common.sh`.

| Script | Does |
|--------|------|
| `install.sh` | Checks rootless podman and the systemd user session, installs the Quadlet build unit (`quadlet/ostui.build`) to `~/.config/containers/systemd/`, runs `daemon-reload`, builds the image, copies the binary to `~/.local/bin/ostui` and installs the timer units to `~/.config/systemd/user/`. |
| `build.sh` | Rebuilds the image and re-extracts the binary, then prunes superseded (dangling) ostui images. |
| `start.sh` | Enables and starts `ostui-updates.timer`, then prints how to launch the TUI. |
| `stop.sh` | Disables and stops the timer. |
| `restart.sh` | Runs `stop.sh`, then `start.sh`. |
| `uninstall.sh` | Stops and removes the timer and service units, the binary, all containers and images labelled `io.ostui.project=ostui`, the build cache and the Go base image if nothing else uses it. Keeps state, config and the Quadlet unit unless asked. |
| `test.sh` | Runs the gofmt check, `go vet` and `go test` in a container. Optional package patterns limit the run. Prunes superseded ostui images afterwards. |
| `fmt.sh` | Runs `gofmt -w` in a container on the given directories and copies them back. |
| `tidy.sh` | Runs `gofmt` and `go mod tidy` in a container and copies the results back. `--update` first upgrades every module to its latest minor/patch release. |
| `vulncheck.sh` | Runs `govulncheck ./...` in a container and fails if a known vulnerability is reachable. |

`uninstall.sh` flags, which can be combined:

| Flag | Also removes |
|------|--------------|
| `--purge` | `~/.local/state/ostui` and `~/.config/ostui` |
| `--remove-quadlets` | the Quadlet unit in `~/.config/containers/systemd/`, then `daemon-reload` |

`scripts/uninstall.sh --purge --remove-quadlets` leaves nothing behind except
the repo checkout. It ends with a leftover check and exits non-zero if
anything remains.

[↑ Back to TOC](#table-of-contents)

## Development

```bash
scripts/test.sh                                   # everything
scripts/test.sh ./internal/collect/updates/...    # one package tree
scripts/fmt.sh internal/tabs/logs                 # format a directory
scripts/tidy.sh --update                          # upgrade Go modules
scripts/vulncheck.sh                              # check for known vulnerabilities
scripts/build.sh                                  # rebuild and reinstall the binary
```

Collectors run external commands through `internal/execx`, so tests use
recorded fixtures (`testdata/`) and a fake runner instead of the real system.
Every view is tested to render exactly the requested width and height.

[↑ Back to TOC](#table-of-contents)

## Project layout

```text
cmd/ostui/          entry point: TUI, check-updates, --version
internal/app/       root model, tab routing, global keys, help, footer
internal/core/      shared context, store, poller, tab and tile interfaces
internal/ui/        theme, widgets (bars, sparklines, tiles), table
internal/collect/   one package per data source
internal/tabs/      one package per tab
internal/execx/     command runner and fake
internal/state/     config and state files
internal/timefmt/   local display and UTC storage formats
quadlet/            Quadlet build unit
systemd/            update-check user service and timer
scripts/            lifecycle scripts
```

[↑ Back to TOC](#table-of-contents)

## License

Copyright (C) 2026 UncleJS. This program is free software: you can
redistribute it and/or modify it under the terms of the GNU Affero General
Public License as published by the Free Software Foundation, either version 3
of the License, or (at your option) any later version.

This program is distributed in the hope that it will be useful, but WITHOUT
ANY WARRANTY; without even the implied warranty of MERCHANTABILITY or FITNESS
FOR A PARTICULAR PURPOSE. See the [LICENSE](LICENSE) file for details.

[↑ Back to TOC](#table-of-contents)

---

© 2026 UncleJS — Licensed under [AGPL-3.0-or-later](https://www.gnu.org/licenses/agpl-3.0.txt)
