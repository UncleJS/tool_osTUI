#!/usr/bin/env bash
# SPDX-License-Identifier: AGPL-3.0-or-later
# Copyright (C) 2026 UncleJS
source "$(dirname "${BASH_SOURCE[0]}")/common.sh"

usage_if_help "Usage: scripts/restart.sh

Stop, then start the update-check timer (calls stop.sh and start.sh)." "$@"

"$REPO_ROOT/scripts/stop.sh"
"$REPO_ROOT/scripts/start.sh"
