#!/usr/bin/env bash
# Proves the recording-operator-screen image before it ships.
#
# Usage: recording-operator-screen.sh <image>
#
#   <image>  the full reference of an image in the local Docker daemon
#
# --help opens no window, so this proves that the program starts and not
# that it draws.
set -euo pipefail

image=$1

# The image must hold the notices of the third-party software in it,
# as notices/check.sh describes.
"$(dirname "$0")/../../notices/check.sh" "$image" \
  usr/share/doc/rust/COPYRIGHT-library.html \
  usr/share/doc/noto-sans/LICENSE.md \
  usr/share/doc/fonts/copyright \
  usr/share/doc/liken/fonts.cdx.json

docker run --rm "$image" --help
