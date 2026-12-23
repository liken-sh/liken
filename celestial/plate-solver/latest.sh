#!/usr/bin/env bash
#
# Report the release of celestial-solver that the fork in Cargo.toml is
# based on, and the newest release on crates.io.
#
# plate-solver and sky take the celestial crates from a commit of a fork,
# until a release has the changes that plans/00-design.md describes. The
# report of toolchains/latest.sh reads only the crates that have an exact
# version, so this row is the one that shows a new release.
#
# The crate has no package repository between the project and liken, so the
# channel columns print `-`. No program can tell whether a release has the
# changes, so there is no --bump.
#
# Usage:
#   celestial/plate-solver/latest.sh          report the pin and the newest release

set -euo pipefail

here="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
# shellcheck source-path=SCRIPTDIR source=../../toolchains/pin.sh
source "$here/../../toolchains/pin.sh"

require_tools jq

pinned="$(grep -A1 -x 'name = "celestial-solver"' "$here/Cargo.lock" | sed -n 's/^version = "\(.*\)"$/\1/p')"
# The index has one line of JSON for each release, oldest first.
latest="$(fetch_text https://index.crates.io/ce/le/celestial-solver |
    jq -r 'select(.yanked | not) | .vers | select(contains("-") | not)' | tail -1)" || latest=""

row celestial-solver "$pinned" "$latest" - - - \
    "newest release on crates.io; the pin is a fork of it, for sky too"

[[ "${1:-}" != "--bump" ]] ||
    fail "read plans/00-design.md: if the release has the fork's changes, write its version for each celestial crate here and in ../sky"
