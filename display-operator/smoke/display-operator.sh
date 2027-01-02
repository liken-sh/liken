#!/usr/bin/env bash
# Checks the display-operator image before CI publishes it: that
# /display-compositor runs on the libraries of the weston image, and that
# weston accepts the arguments that it gets from it.
#
# Usage: display-operator.sh <image>
#
#   <image>  the full reference of the display-operator image in the
#            local Docker daemon, for example
#            ghcr.io/liken-sh/display-operator:2026.10.02-001
#
# The runner has no graphics card, so an empty file stands for the card.
# weston starts, doesn't find a card, and ends, and the container has to
# end with weston's status. weston/smoke/weston.sh runs weston itself for
# longer, with the headless backend.
set -euo pipefail

image=$1

"$(dirname "$0")/../../notices/check.sh" "$image" \
  usr/share/doc/go/LICENSE usr/share/doc/rust/COPYRIGHT-library.html

work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
mkdir "$work/dri"
: > "$work/dri/card0"
printf '[core]\nshell=ivi-shell.so\nrequire-input=false\n' > "$work/weston.ini"

code=0
timeout -k 5 60 docker run --rm \
  -v "$work/dri:/dev/dri:ro" \
  --tmpfs /etc/weston -v "$work/weston.ini:/etc/weston/weston.ini:ro" \
  --entrypoint /display-compositor "$image" > "$work/log" 2>&1 || code=$?
cat "$work/log"

# check TEXT fails when no line of the log has the text.
check() {
  grep -Fq -- "$1" "$work/log" || { echo "the log does not say: $1"; exit 1; }
}
check 'display.liken.sh: starting the compositor on card0'
check '/usr/bin/weston --backend=drm --drm-device=card0 --config=/etc/weston/weston.ini --socket=wayland-0'
check 'and the operator did not request the restart, so its container exits'
if grep -F 'cannot be preloaded' "$work/log"; then
  echo "the image has no library for hotplug events at the path that weston gets"
  exit 1
fi
[ "$code" = 1 ] || { echo "the container ended with $code, not with weston's 1"; exit 1; }
