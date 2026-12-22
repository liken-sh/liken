#!/usr/bin/env bash
#
# Download the source of the celestial-solver crate and apply two patches
# to it. When a release has both changes, delete this directory and the
# [patch.crates-io] table of Cargo.toml.
#
# star-list.patch adds the function solve_stars. The published crate solves
# an image and nothing else. plate-solver finds the stars itself, a part of
# the frame at a time, so its solve starts from a list of stars.
#
# one-star-once.patch fixes a fault. The published crate counts every
# detection near one star of the catalog as evidence for a match, so a list
# with several detections of each star can match any part of the sky.
#
# Cargo checks no digest of a crate that it takes from a directory, so this
# script checks the digest in pin.toml, which is the checksum that the
# index of crates.io has.
#
# Usage:
#   celestial-solver/fetch.sh
#
# The patched source is in celestial-solver/source/, and the download is
# cached in celestial-solver/cache/. A second run changes nothing, so cargo
# doesn't build the crate again.

set -euo pipefail

here="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
# shellcheck source-path=SCRIPTDIR source=../../../toolchains/pin.sh
source "$here/../../../toolchains/pin.sh"

require_tools patch sha256sum tar

version="$(cat "$here/VERSION")"
crate="$here/cache/celestial-solver-$version.crate"
out="$here/source"

fetch_pinned celestial-solver "$version" "$crate"

patches=("$here/star-list.patch" "$here/one-star-once.patch")
inputs="$(cat "$crate" "${patches[@]}" | sha256sum | cut -d' ' -f1)"
if [[ "$(cat "$out/.inputs" 2>/dev/null || true)" == "$inputs" ]]; then
    exit 0
fi

rm -rf "$out" "$out.partial"
mkdir -p "$out.partial"
tar -xzf "$crate" -C "$out.partial" --strip-components=1
for change in "${patches[@]}"; do
    patch --quiet --strip=2 --directory="$out.partial" <"$change"
done
echo "$inputs" >"$out.partial/.inputs"
mv "$out.partial" "$out"
echo "celestial-solver $version with its patches in $out"
