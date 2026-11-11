#!/usr/bin/env bash
# SPDX-License-Identifier: AGPL-3.0-or-later
# Copyright (C) 2026 UncleJS
source "$(dirname "${BASH_SOURCE[0]}")/common.sh"

usage_if_help "Usage: scripts/fmt.sh <dir> [dir …]

Developer helper: run gofmt -w on the given repo directories inside a
container (target 'fmt') and copy only those directories back.
Example: scripts/fmt.sh internal/tabs/logs internal/collect/journal" "$@"

(($#)) || die "give at least one directory (see --help)"
require_rootless_podman
for d in "$@"; do
	[[ -d "$d" && "$d" != /* && "$d" != *..* ]] || die "not a repo-relative directory: $d"
done
suffix="$(printf '%s' "$*" | md5sum | cut -c1-8)"
img="localhost/ostui-fmt-$suffix:latest"
ctr="ostui-fmt-$suffix"
podman build -q --target fmt --label "$LABEL" --build-arg "DIRS=$*" -t "$img" -f Containerfile . >/dev/null
podman rm -f --ignore "$ctr" >/dev/null
podman create --name "$ctr" --label "$LABEL" "$img" >/dev/null
trap 'podman rm -f --ignore "$ctr" >/dev/null; podman rmi -f --ignore "$img" >/dev/null 2>&1 || true' EXIT
for d in "$@"; do
	podman cp "$ctr:/src/$d/." "$d/"
done
log "formatted: $*"
