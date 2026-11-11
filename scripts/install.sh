#!/usr/bin/env bash
# SPDX-License-Identifier: AGPL-3.0-or-later
# Copyright (C) 2026 UncleJS
source "$(dirname "${BASH_SOURCE[0]}")/common.sh"

usage_if_help "Usage: scripts/install.sh

Check prerequisites (rootless podman, systemd user session), install the
Quadlet build unit to $QUADLET_DIR, build the image in a container, copy the
ostui binary to $BIN and install the update-check timer units to
$SYSTEMD_USER_DIR. Run scripts/start.sh afterwards to enable the timer." "$@"

require_rootless_podman
require_user_systemd
log "prerequisites ok (rootless podman $(podman --version | awk '{print $3}'), systemd user session)"

build_and_extract
install_user_units
log "installed user units: ${USER_UNITS[*]}"

case ":$PATH:" in
*":$BIN_DIR:"*) ;;
*) warn "$BIN_DIR is not on your PATH; add it or run $BIN directly" ;;
esac
log "done. Next: scripts/start.sh (enables the background update timer), then run: ostui"
