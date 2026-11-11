#!/usr/bin/env bash
# SPDX-License-Identifier: AGPL-3.0-or-later
# Copyright (C) 2026 UncleJS
source "$(dirname "${BASH_SOURCE[0]}")/common.sh"

usage_if_help "Usage: scripts/stop.sh

Stop and disable the background update-check timer ($TIMER) and its service.
Quit an open ostui TUI with q." "$@"

require_user_systemd
for u in "$TIMER" "$TIMER_SERVICE"; do
	if systemctl --user cat "$u" >/dev/null 2>&1; then
		systemctl --user disable --now "$u" >/dev/null 2>&1 || systemctl --user stop "$u" || true
	fi
done
log "stopped $TIMER"
