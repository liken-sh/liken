#!/usr/bin/env bash
#
# Download buildroot, the build system of the static programs, at the
# commit that userland/VERSION names.
#
# buildroot builds the programs, their musl cross-compiler, and every
# library they link from source tarballs, and its .hash files pin each
# tarball. So this pin covers every byte of the build except two: the
# builder image, which toolchains/images.toml pins by digest, and the
# SPDX schema below. build.sh explains the build.
#
# The pin is a commit on buildroot's master branch, not a release.
# buildroot releases every three months and then takes only fixes, so
# master is where a new upstream release of a program arrives first.
# GitHub serves the commit as a tarball that `git archive` writes, and
# nothing upstream signs or checksums it, so latest.sh --bump computes
# the digest from its own download.
#
# utils/generate-cyclonedx writes the CycloneDX SBOM. It reads the SPDX
# license list of the CycloneDX schema version that the script names,
# and it downloads that file when the download directory has none. This
# script puts the pinned file there first, so the SBOM step reads no
# unpinned byte.
#
# Usage:
#   userland/fetch.sh                  download and verify buildroot
#                                      and the SPDX schema
#   userland/fetch.sh --sources-only   download and verify buildroot
#                                      alone, for the source mirror
#
# The tarball lands in userland/cache/buildroot/, and the schema in
# userland/cache/dl/cyclonedx/, the download directory that build.sh
# gives buildroot.

set -euo pipefail

here="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
# shellcheck source-path=SCRIPTDIR source=../../toolchains/pin.sh
source "$here/../../toolchains/pin.sh"

require_tools sha256sum tar

commit="$(cat "$here/VERSION")"

declare -A buildroot_sha256=(
    ["688582e3c604c578e7a667f3d268f7a1b2e021a4"]="20c7bb17ff8d0c416e33372d509d759d8c7e41a5ef1c2580b132b2eccac701a3"
    ["f03bf9545cbc2171441668b6c8ec352bd3f17e33"]="49120ce64e18139cc993108eeeef545b3fb5a8f84939e58ff5bd64222d5dafb6"
    ["8356a8176db13e65dc528ae6f448e4ab2a643996"]="4e56a643f5364d20f153b5e12998a81831128548df94850a0fc2ac1d4ae5024f"
    ["b7cf45d3cbfa91c5e4ee752d6b827331db8ed287"]="b553dae9d8df2f43e6c97021165e4bf913829fdf84a06507644792501e44d6ca"
    ["cd21c00a15fa8c95acb1884d32eacc26d243a38b"]="0ba07b33f9a3a9ae8550004ddc0ae3a9935dc95241b3d2a5e87f01ae649073ac"
    ["c1490f289c129c12de1249074eac765dee1a5d9d"]="34923d316a19c4acbffc8fffa2281a99e9f6666c43b3bfe1c06c2c491cdff262"
    ["ccdd1ca4aac11d913f10eb071d7c15d5fbede9a4"]="336913f25e7d307b596d812ebd4a806c7813bee32c71effa24319a9bd4f75635"
)
tarball="$here/cache/buildroot/buildroot-$commit.tar.gz"
fetch_verified "https://github.com/buildroot/buildroot/archive/$commit.tar.gz" \
    "${buildroot_sha256[$commit]:-}" "$tarball"

[[ "${1:-}" != "--sources-only" ]] || exit 0

# The schema version is the default that the pinned generate-cyclonedx
# names, so a buildroot bump that moves it needs a new line here, and
# latest.sh --bump writes it.
declare -A spdx_schema_sha256=(
    ["1.6.2"]="c41917196639055e9f9670811bac23ef777732144f3ff5a2f39686f61580dbe6"
)
schema_version="$(tar -xzOf "$tarball" "buildroot-$commit/utils/generate-cyclonedx" |
    sed -n 's/^DEFAULT_CYCLONEDX_VERSION = "\(.*\)"$/\1/p')"
[[ -n "$schema_version" ]] || fail "utils/generate-cyclonedx names no DEFAULT_CYCLONEDX_VERSION"
fetch_verified "https://raw.githubusercontent.com/CycloneDX/specification/$schema_version/schema/spdx.schema.json" \
    "${spdx_schema_sha256[$schema_version]:-}" "$here/cache/dl/cyclonedx/spdx-$schema_version.schema.json"
