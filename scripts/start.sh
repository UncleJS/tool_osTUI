#!/usr/bin/env bash
# SPDX-License-Identifier: AGPL-3.0-or-later
# Copyright (C) 2026 UncleJS
source "$(dirname "${BASH_SOURCE[0]}")/common.sh"

usage_if_help "Usage: scripts/start.sh

Enable and start the background update-check timer ($TIMER), then print how
to launch the TUI. ostui itself is interactive: run 'ostui' in a terminal." "$@"

require_user_systemd
[[ -x "$BIN" ]] || die "$BIN missing; run scripts/install.sh first"
[[ -f "$SYSTEMD_USER_DIR/$TIMER" ]] || die "$TIMER not installed; run scripts/install.sh first"
systemctl --user enable --now "$TIMER"
next="$(systemctl --user show "$TIMER" -p NextElapseUSecRealtime --value --timestamp=unix 2>/dev/null || true)"
if [[ "$next" == @* ]]; then
	next="$(date -u -d "$next" '+%Y-%m-%d %H:%M:%S') UTC"
else
	next="unknown"
fi
log "$TIMER active; next run: $next"
log "launch the dashboard with: ostui   (or $BIN)"
