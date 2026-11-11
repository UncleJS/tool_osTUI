#!/usr/bin/env bash
# SPDX-License-Identifier: AGPL-3.0-or-later
# Copyright (C) 2026 UncleJS
source "$(dirname "${BASH_SOURCE[0]}")/common.sh"

usage_if_help "Usage: scripts/build.sh

Rebuild the ostui image (vet + tests + build run inside the container via the
Quadlet unit $BUILD_SERVICE) and re-copy the binary to $BIN." "$@"

require_rootless_podman
require_user_systemd
build_and_extract
