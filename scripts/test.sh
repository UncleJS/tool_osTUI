#!/usr/bin/env bash
# SPDX-License-Identifier: AGPL-3.0-or-later
# Copyright (C) 2026 UncleJS
source "$(dirname "${BASH_SOURCE[0]}")/common.sh"

usage_if_help "Usage: scripts/test.sh [package-pattern …]

Run the gofmt check, go vet and go test inside a container (Containerfile
target 'builder'). Defaults to ./... ; pass patterns such as
./internal/collect/updates/... to test only those packages.
Set OSTUI_TEST_TAG=<name> to use a separate image tag (parallel runs).
Nothing runs on the host." "$@"

require_rootless_podman
PKGS="${*:-./...}"
TAG="$TEST_IMAGE"
[[ -n "${OSTUI_TEST_TAG:-}" ]] && TAG="localhost/ostui-test-${OSTUI_TEST_TAG}:latest"
log "running gofmt check + vet + tests for: $PKGS"
podman build --target builder --label "$LABEL" --build-arg "VERSION=$(app_version)" \
	--build-arg "PKGS=$PKGS" -t "$TAG" -f Containerfile .
log "tests passed"
prune_dangling
