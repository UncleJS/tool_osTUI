#!/usr/bin/env bash
# SPDX-License-Identifier: AGPL-3.0-or-later
# Copyright (C) 2026 UncleJS
#
# Shared names and helpers for the lifecycle scripts. Source it; don't run it.

set -euo pipefail

REPO_ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$REPO_ROOT"

PROJECT="ostui"
LABEL="io.ostui.project=ostui"

IMAGE="localhost/ostui:latest"
TEST_IMAGE="localhost/ostui-test:latest"
TIDY_IMAGE="localhost/ostui-tidy:latest"
VULN_IMAGE="localhost/ostui-vulncheck:latest"
# Keep in sync with ARG GO_IMAGE in the Containerfile.
GO_IMAGE="docker.io/library/golang:1.27.5-alpine"
EXTRACT_CTR="ostui-extract"
TIDY_CTR="ostui-tidy"

CONFIG_HOME="${XDG_CONFIG_HOME:-$HOME/.config}"
QUADLET_DIR="$CONFIG_HOME/containers/systemd"
QUADLET_UNITS=(ostui.build)
BUILD_SERVICE="ostui-build.service"

SYSTEMD_USER_DIR="$CONFIG_HOME/systemd/user"
USER_UNITS=(ostui-updates.service ostui-updates.timer)
TIMER="ostui-updates.timer"
TIMER_SERVICE="ostui-updates.service"

BIN_DIR="$HOME/.local/bin"
BIN="$BIN_DIR/ostui"
APP_CONFIG_DIR="$CONFIG_HOME/ostui"
APP_STATE_DIR="${XDG_STATE_HOME:-$HOME/.local/state}/ostui"

ts() { date -u '+%Y-%m-%d %H:%M:%S'; } # log output is UTC
log() { printf '%s [%s] %s\n' "$(ts)" "$(basename "$0" .sh)" "$*"; }
warn() { printf '%s [%s] WARN: %s\n' "$(ts)" "$(basename "$0" .sh)" "$*" >&2; }
die() { printf '%s [%s] ERROR: %s\n' "$(ts)" "$(basename "$0" .sh)" "$*" >&2; exit 1; }

# Remove dangling (untagged, unused) images carrying the project label, i.e.
# superseded builds. Tagged images and their layers (the build cache) stay.
prune_dangling() {
	podman image prune -f --filter "label=$LABEL" >/dev/null 2>&1 || true
}

app_version() {
	git -C "$REPO_ROOT" describe --tags --always --dirty 2>/dev/null || echo dev
}

# usage_if_help "<text>" "$@" prints text and exits 0 on -h/--help.
usage_if_help() {
	local text="$1"
	shift
	for a in "$@"; do
		case "$a" in -h | --help) printf '%s\n' "$text"; exit 0 ;; esac
	done
}

require_rootless_podman() {
	command -v podman >/dev/null || die "podman not found"
	[[ "$(id -u)" != 0 ]] || die "run as your normal user, not root"
	[[ "$(podman info --format '{{.Host.Security.Rootless}}' 2>/dev/null)" == "true" ]] ||
		die "podman is not running rootless"
}

require_user_systemd() {
	systemctl --user show-environment >/dev/null 2>&1 || die "no systemd user session (systemctl --user unavailable)"
}

# Render and install the Quadlet build unit with the repo path and version.
install_quadlets() {
	mkdir -p "$QUADLET_DIR"
	local u
	for u in "${QUADLET_UNITS[@]}"; do
		sed -e "s|@REPO_DIR@|$REPO_ROOT|g" -e "s|@VERSION@|$(app_version)|g" \
			"$REPO_ROOT/quadlet/$u" >"$QUADLET_DIR/$u.tmp"
		mv "$QUADLET_DIR/$u.tmp" "$QUADLET_DIR/$u"
	done
	systemctl --user daemon-reload
}

install_user_units() {
	mkdir -p "$SYSTEMD_USER_DIR"
	local u
	for u in "${USER_UNITS[@]}"; do
		install -m 0644 "$REPO_ROOT/systemd/$u" "$SYSTEMD_USER_DIR/$u"
	done
	systemctl --user daemon-reload
}

# Build the image through the Quadlet unit, then copy the binary to ~/.local/bin.
build_and_extract() {
	install_quadlets
	log "building $IMAGE via $BUILD_SERVICE (version $(app_version))…"
	if ! systemctl --user restart "$BUILD_SERVICE"; then
		journalctl --user -u "$BUILD_SERVICE" -n 80 --no-pager -o cat >&2 || true
		die "image build failed (journalctl --user -u $BUILD_SERVICE)"
	fi
	podman rm -f --ignore "$EXTRACT_CTR" >/dev/null
	podman create --name "$EXTRACT_CTR" --label "$LABEL" "$IMAGE" >/dev/null
	mkdir -p "$BIN_DIR"
	trap 'podman rm -f --ignore "$EXTRACT_CTR" >/dev/null' RETURN
	podman cp "$EXTRACT_CTR:/ostui" "$BIN.tmp"
	chmod 0755 "$BIN.tmp"
	mv "$BIN.tmp" "$BIN"
	log "installed $BIN ($("$BIN" --version))"
	prune_dangling
}
