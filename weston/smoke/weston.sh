#!/usr/bin/env bash
# Starts the compositor image once, headless, before it ships.
#
# Usage: weston.sh <image>
#
#   <image>  the full reference of the weston image, for example
#            ghcr.io/liken-sh/weston:20260928-1. The image must be
#            in the local Docker daemon.
#
# The compositor opens its backend, its renderer, its shell and its
# modules by file name, so a library the image does not contain shows
# up at the first start and at no earlier point. `go test` covers none
# of it. The headless backend needs no graphics card, so this runs on
# an ordinary runner, and it covers everything but the card: the
# backend, the EGL vendor, the DRI driver, the shell, and the
# operator's own controller module.
#
# The config states the shell and the module that display-operator
# writes into `weston.ini` (`westonConfig` in
# `display-operator/weston.go`). weston prints
# a "Loading module" line before it opens a file, whether or not the
# file is there, so the check greps the lines that only a loaded
# library prints. `ivi-shell` registers its layout API, and
# `liken-layout` reports the control socket it listens on. The module
# prints that line only after `ivi_layout_get_api` answers, so the
# second line proves both loads.
#
# The module puts its control socket in `/etc/weston`, which is the
# compositor pod's config volume, so the run gives it a writable tmpfs
# where the pod gives it an `emptyDir`.
set -euo pipefail

image=$1

# The image must hold the notices of the third-party software in it,
# as notices/check.sh describes. weston comes from its release, not
# from a Debian package, so its license and the SBOM record that names
# it for syft are named here.
"$(dirname "$0")/../../notices/check.sh" "$image" usr/share/doc/weston/COPYING \
	usr/share/doc/liken/weston.cdx.json

# The compositor must be the release that the Dockerfile pins.
version=$(sed -n 's/^ARG WESTON_VERSION=//p' "$(dirname "$0")/../Dockerfile")

work=$(mktemp -d)
container=
# shellcheck disable=SC2329  # the EXIT trap below calls it
cleanup() {
  if [ -n "$container" ]; then
    timeout -k 5 30 docker rm -f "$container" >/dev/null || true
  fi
  rm -rf "$work"
}
trap cleanup EXIT

printf '[core]\nshell=ivi-shell.so\nmodules=liken-layout.so\nrenderer=gl\nrequire-input=false\n' > "$work/weston.ini"
container=$(timeout -k 5 30 docker create --tmpfs /run --tmpfs /etc/weston \
  -e XDG_RUNTIME_DIR=/run \
  -v "$work/weston.ini:/weston.ini:ro" \
  "$image" \
  --backend=headless --config=/weston.ini --socket=release)

# Attach before Weston starts so a fast startup cannot outrun the
# reader. Stop Weston once the socket is listening and drain the log.
ready="liken-layout: the control socket is /etc/weston/layout.sock"
timeout -k 5 30 docker start -a "$container" 2>&1 | tee "$work/weston.log" |
  while IFS= read -r line; do
    printf '%s\n' "$line"
    if [[ "$line" == *"$ready"* ]]; then
      timeout -k 5 5 docker kill --signal=TERM "$container" >/dev/null
    fi
  done
grep -q "Using GL renderer" "$work/weston.log"
grep -q "Registered plugin API 'ivi_layout_api_v1'" "$work/weston.log"
grep -Fq "$ready" "$work/weston.log"
grep -q "weston $version$" "$work/weston.log"
