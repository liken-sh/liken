#!/usr/bin/env bash
#
# Report the celestial-solver that this directory pins, and the newest
# release on crates.io.
#
# The crate has no package repository between the project and liken, so the
# channel columns print `-`. Under the rule in root plan 83, the pin
# follows the newest release.
#
# --bump takes the version and the checksum from the index of crates.io,
# which is where cargo takes the checksum of every other crate. The project
# signs nothing, so the digest rests on the HTTPS connection alone.
#
# Usage:
#   celestial-solver/latest.sh          report the pin and the newest release
#   celestial-solver/latest.sh --bump   write the newest release into VERSION
#                                       and pin.toml

set -euo pipefail

here="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
# shellcheck source-path=SCRIPTDIR source=../../../toolchains/pin.sh
source "$here/../../../toolchains/pin.sh"

require_tools jq

pinned="$(cat "$here/VERSION")"
# The index has one line of JSON for each release, oldest first.
release="$(fetch_text https://index.crates.io/ce/le/celestial-solver |
    jq -c 'select(.yanked | not) | select(.vers | contains("-") | not)' | tail -1)" || release=""
latest="$(jq -r '.vers // empty' <<<"$release")"

row celestial-solver "$pinned" "$latest" - - - "newest release on crates.io"

[[ "${1:-}" == "--bump" ]] || exit 0

bump_needed celestial-solver "$pinned" "$latest" || exit 0

digest="$(jq -r '.cksum // empty' <<<"$release")"
[[ "$digest" =~ ^[0-9a-f]{64}$ ]] || fail "the index of crates.io has no checksum for $latest"
echo "$latest" >"$here/VERSION"
set_pin celestial-solver "$latest" \
    "https://static.crates.io/crates/celestial-solver/celestial-solver-$latest.crate" \
    "$digest" "pkg:cargo/celestial-solver@$latest"
bumped celestial-solver "$pinned" "$latest"
echo "the checksum came from the index of crates.io; the project signs nothing"
next_step "if the release solves a list of stars, delete this directory. If not,"
echo "write the same version for every celestial crate in ../Cargo.toml, run"
echo "fetch.sh, repair the patches if one fails, and run make test"
