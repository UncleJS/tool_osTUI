#!/usr/bin/env bash
# SPDX-License-Identifier: AGPL-3.0-or-later
# Copyright (C) 2026 UncleJS
source "$(dirname "${BASH_SOURCE[0]}")/common.sh"

usage_if_help "Usage: scripts/tidy.sh [--update]

Developer helper: run gofmt -w and go mod tidy inside a container (target
'tidy') and copy the formatted sources plus go.mod/go.sum back into the repo.

  --update   first upgrade every module to its latest minor/patch release
             (go get -u ./...), then tidy." "$@"

UPDATE=""
for a in "$@"; do
	case "$a" in
	--update) UPDATE=1 ;;
	*) die "unknown argument: $a (see --help)" ;;
	esac
done

require_rootless_podman
podman build --target tidy --label "$LABEL" --build-arg "UPDATE=$UPDATE" \
	-t "$TIDY_IMAGE" -f Containerfile .
podman rm -f --ignore "$TIDY_CTR" >/dev/null
podman create --name "$TIDY_CTR" --label "$LABEL" "$TIDY_IMAGE" >/dev/null
trap 'podman rm -f --ignore "$TIDY_CTR" >/dev/null' EXIT
podman cp "$TIDY_CTR:/src/go.mod" go.mod
podman cp "$TIDY_CTR:/src/go.sum" go.sum
for d in cmd internal; do
	podman cp "$TIDY_CTR:/src/$d/." "$d/"
done
log "go.mod, go.sum and gofmt'd sources updated"
prune_dangling
