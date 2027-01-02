#!/usr/bin/env bash
# Checks the media-operator-sidecar image before it is published.
#
# Usage: media-operator-sidecar.sh <image>
#
#   <image>  the full reference of the image in the local Docker daemon
#
# The check has no broker and no mpv. So it starts each mode with an address that is
# none, which a program reads after it has started and read its environment. The unit
# tests cover the rest.
set -euo pipefail

image=$1

# notices/check.sh checks that the image has the license notices of its
# third-party software.
"$(dirname "$0")/../../notices/check.sh" "$image" \
  usr/share/doc/rust/COPYRIGHT-library.html

for mode in command remote; do
  output=$(docker run --rm --network none --env MEDIA_BUS_ADDRESS=nowhere \
    --env MEDIA_REMOTE_NAMESPACE=house --env MEDIA_REMOTE_NAME=sofa \
    "$image" "$mode" 2>&1) && status=0 || status=$?
  echo "$output"
  [ "$status" = 1 ] && [[ "$output" == *"reading MEDIA_BUS_ADDRESS"* ]] \
    || { echo "/media-sidecar $mode did not read its environment"; exit 1; }
done
