#!/usr/bin/env bash
# Proves the recording-operator-control image before it ships.
#
# Usage: recording-operator-control.sh <image>
#
#   <image>  the full reference of an image in the local Docker daemon
#
# Outside of a pod there is no API server, so this proves that the program
# starts, and that it says so when nothing tells it where the server is.
set -euo pipefail

image=$1

# The image must hold the notices of the third-party software in it,
# as notices/check.sh describes.
"$(dirname "$0")/../../notices/check.sh" "$image" \
  usr/share/doc/rust/COPYRIGHT-library.html \
  usr/share/doc/libc6-dev/copyright \
  usr/share/doc/liken/studio-control.packages

docker run --rm --network none --read-only --cap-drop ALL "$image" --help

for command in follow-clock control; do
  if said=$(docker run --rm --network none --read-only --cap-drop ALL \
    --env RECORDER_NAME=practice --env POD_NAMESPACE=music "$image" "$command" 2>&1); then
    echo "$command ended well without an API server: $said" >&2
    exit 1
  fi
  echo "$said"
  grep -q '^studio-control: ' <<<"$said"
done
