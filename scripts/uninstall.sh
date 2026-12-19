#!/usr/bin/env bash
# SPDX-License-Identifier: AGPL-3.0-or-later
# Copyright (C) 2026 UncleJS
source "$(dirname "${BASH_SOURCE[0]}")/common.sh"

HELP="Usage: scripts/uninstall.sh [--purge] [--remove-quadlets]

Stop the timer and remove everything ostui needed to build and run:
user units ($TIMER, $TIMER_SERVICE), the binary $BIN, ostui containers,
all ostui images including intermediate layers, and the pulled base image
$GO_IMAGE (unless something else still uses it).

Kept by default:
  $APP_STATE_DIR, $APP_CONFIG_DIR   (removed by --purge)
  $QUADLET_DIR/ostui.build          (removed by --remove-quadlets)

  --purge            also delete ostui state and config (update history, theme)
  --remove-quadlets  also delete the Quadlet unit(s) and daemon-reload

Ends with a leftover check; exits non-zero if anything from ostui remains."
usage_if_help "$HELP" "$@"

PURGE=0
REMOVE_QUADLETS=0
for a in "$@"; do
	case "$a" in
	--purge) PURGE=1 ;;
	--remove-quadlets) REMOVE_QUADLETS=1 ;;
	*) die "unknown option: $a (see --help)" ;;
	esac
done

require_rootless_podman
KEPT=()

# 1. systemd user units
for u in "$TIMER" "$TIMER_SERVICE" "$BUILD_SERVICE"; do
	systemctl --user disable --now "$u" >/dev/null 2>&1 || systemctl --user stop "$u" >/dev/null 2>&1 || true
done
for u in "${USER_UNITS[@]}"; do
	rm -f "$SYSTEMD_USER_DIR/$u"
done
rm -f "$SYSTEMD_USER_DIR/timers.target.wants/$TIMER"
systemctl --user daemon-reload
systemctl --user reset-failed "$TIMER" "$TIMER_SERVICE" "$BUILD_SERVICE" >/dev/null 2>&1 || true
log "removed user units: ${USER_UNITS[*]}"

# 2. binary
rm -f "$BIN" "$BIN.tmp"
log "removed $BIN"

# 3. containers (including buildah working containers left by aborted builds)
mapfile -t ctrs < <({
	podman ps -a -q --filter "label=$LABEL"
	podman ps -a -q --external --filter "label=$LABEL" 2>/dev/null
	for n in "$EXTRACT_CTR" "$TIDY_CTR"; do podman ps -a -q --filter "name=^$n\$"; done
} | sort -u)
if ((${#ctrs[@]})); then
	podman rm -f "${ctrs[@]}" >/dev/null
	log "removed ${#ctrs[@]} container(s)"
fi

# 4. images: final, test, tidy and every labelled intermediate layer
for img in "$IMAGE" "$TEST_IMAGE" "$TIDY_IMAGE" "$VULN_IMAGE"; do
	podman rmi -f --ignore "$img" >/dev/null 2>&1 || true
done
for _ in 1 2 3; do
	mapfile -t imgs < <(podman images -a -q --filter "label=$LABEL" | sort -u)
	((${#imgs[@]})) || break
	podman rmi -f "${imgs[@]}" >/dev/null 2>&1 || true
done
podman image prune -f --filter "label=$LABEL" >/dev/null 2>&1 || true
log "removed ostui images and build layers"

# 5. pulled base image, unless still used
if podman image exists "$GO_IMAGE"; then
	if [[ -n "$(podman ps -a -q --filter "ancestor=$GO_IMAGE")" ]]; then
		KEPT+=("$GO_IMAGE (used by other containers)")
	elif podman rmi "$GO_IMAGE" >/dev/null 2>&1; then
		log "removed base image $GO_IMAGE"
	else
		KEPT+=("$GO_IMAGE (other images depend on it)")
	fi
fi

# 6. state/config
if ((PURGE)); then
	rm -rf "$APP_STATE_DIR" "$APP_CONFIG_DIR"
	log "purged $APP_STATE_DIR and $APP_CONFIG_DIR"
else
	[[ -e "$APP_STATE_DIR" ]] && KEPT+=("$APP_STATE_DIR (use --purge)")
	[[ -e "$APP_CONFIG_DIR" ]] && KEPT+=("$APP_CONFIG_DIR (use --purge)")
fi

# 7. Quadlet units
if ((REMOVE_QUADLETS)); then
	for u in "${QUADLET_UNITS[@]}"; do rm -f "$QUADLET_DIR/$u" "$QUADLET_DIR/$u.tmp"; done
	systemctl --user daemon-reload
	systemctl --user reset-failed "$BUILD_SERVICE" >/dev/null 2>&1 || true
	log "removed Quadlet units: ${QUADLET_UNITS[*]}"
else
	for u in "${QUADLET_UNITS[@]}"; do
		[[ -e "$QUADLET_DIR/$u" ]] && KEPT+=("$QUADLET_DIR/$u (use --remove-quadlets)")
	done
fi

# 8. leftover check
LEFT=()
add_left() { [[ -n "$2" ]] && LEFT+=("$1: $(echo "$2" | tr '\n' ' ')"); return 0; }
add_left containers "$(podman ps -a --external --format '{{.Names}}' --filter "label=$LABEL" 2>/dev/null; podman ps -a --format '{{.Names}}' --filter name=ostui)"
add_left pods "$(podman pod ls -q --filter name=ostui)"
add_left images "$(podman images -a --format '{{.ID}} {{.Repository}}:{{.Tag}}' --filter "label=$LABEL"; podman images --format '{{.Repository}}:{{.Tag}}' --filter reference='localhost/ostui*')"
add_left volumes "$(podman volume ls -q --filter name=ostui; podman volume ls -q --filter "label=$LABEL")"
add_left networks "$(podman network ls -q --filter name=ostui; podman network ls -q --filter "label=$LABEL")"
add_left secrets "$(podman secret ls --format '{{.Name}}' --filter name=ostui)"
for u in "${USER_UNITS[@]}"; do [[ -e "$SYSTEMD_USER_DIR/$u" ]] && LEFT+=("unit: $SYSTEMD_USER_DIR/$u"); done
[[ -e "$BIN" ]] && LEFT+=("file: $BIN")
if ((REMOVE_QUADLETS)); then
	for u in "${QUADLET_UNITS[@]}"; do [[ -e "$QUADLET_DIR/$u" ]] && LEFT+=("quadlet: $QUADLET_DIR/$u"); done
fi
if ((PURGE)); then
	for d in "$APP_STATE_DIR" "$APP_CONFIG_DIR"; do [[ -e "$d" ]] && LEFT+=("dir: $d"); done
fi

for k in "${KEPT[@]}"; do log "kept: $k"; done
if ((${#LEFT[@]})); then
	for l in "${LEFT[@]}"; do warn "leftover $l"; done
	die "uninstall incomplete: ${#LEFT[@]} leftover item(s)"
fi
log "uninstall complete, no leftovers found"
