#!/usr/bin/env bash
# SPDX-License-Identifier: AGPL-3.0-or-later
# Copyright (C) 2026 UncleJS
source "$(dirname "${BASH_SOURCE[0]}")/common.sh"

usage_if_help "Usage: scripts/vulncheck.sh

Run govulncheck ./... inside a container (Containerfile target 'vulncheck').
Fails if a known vulnerability is reachable from the code. Needs network
access to vuln.go.dev. Nothing runs on the host." "$@"

require_rootless_podman
log "running govulncheck"
podman build --no-cache --target vulncheck --label "$LABEL" -t "$VULN_IMAGE" -f Containerfile .
log "no reachable vulnerabilities"
prune_dangling
