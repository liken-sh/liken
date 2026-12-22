#!/usr/bin/env bash
#
# Report which catalog files the images are built from, and whether
# upstream has published newer ones.
#
# Greg Aker publishes the files of celestial-solver's catalog in a
# folder on Dropbox. They have no version number and no checksum, and a
# new build of a file replaces the old one under the same name. So the
# version is made of two things that upstream does say:
#
#   - The Gaia release, from the page of celestial's documentation that
#     links to the folder.
#   - The date of the newest upload. Dropbox sends no Last-Modified
#     header. Its ETag starts with the time of the upload in
#     microseconds since 1970, which is not documented. On 2026-12-22 it
#     matched the times in the folder's own listing. When the ETag has
#     another form, the report shows that the latest is unknown.
#
# A folder on Dropbox has no channel, so both channel columns print `-`.
#
# --bump downloads all three files, 8.7 GB, computes the digest of each,
# and writes it into pin.toml and the Dockerfile. Upstream signs nothing
# and publishes no digest, so a digest says only which bytes Dropbox
# served to the person who ran the bump.
#
# A new Gaia release gets a new folder and new links. The bump stops
# then, and a person first writes the new links into pin.toml and the
# Dockerfile.
#
# Usage:
#   celestial/star-catalog/latest.sh          report the pin and the newest files
#   celestial/star-catalog/latest.sh --bump   write the newest files into
#                                             pin.toml, package.toml,
#                                             and the Dockerfile

set -euo pipefail

here="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
# shellcheck source-path=SCRIPTDIR source=../../toolchains/pin.sh
source "$here/../../toolchains/pin.sh"

page="https://raw.githubusercontent.com/gaker/celestial/main/book/src/catalog/get-a-catalog.md"
entries=(catalog-small catalog-standard catalog-full)

# uploaded <url>: print the UTC date of the file's upload, as YYYYMMDD.
uploaded() {
    local microseconds
    microseconds="$(http -fLI "$1" | tr -d '\r' |
        sed -nE 's/^etag: "?([0-9]{16})n"?$/\1/Ip' | tail -1)"
    [[ -n "$microseconds" ]] || return 1
    date -u -d "@${microseconds%??????}" +%Y%m%d
}

# newest: print the version of the files that upstream serves now.
newest() {
    local release dates="" entry date
    release="$(fetch_text "$page" | grep -oE 'Gaia DR[0-9]+' | sort -V | tail -1)" || return 1
    for entry in "${entries[@]}"; do
        date="$(uploaded "$(pin_value "$entry" url)")" || return 1
        dates+="$date"$'\n'
    done
    release="${release#Gaia }"
    echo "gaia_${release,,}.$(sort <<<"$dates" | tail -1)"
}

pinned="$(pin_value catalog-small version)"
latest="$(newest)" || latest=""

row star-catalog "$pinned" "$latest" - - - "newest upload of the catalogs of celestial-solver"

[[ "${1:-}" == "--bump" ]] || exit 0

bump_needed "the star catalog" "$pinned" "$latest" || exit 0

release="${latest#gaia_}"
release="${release%.*}"
release="${release^^}"
for entry in "${entries[@]}"; do
    [[ "$(pin_value "$entry" url)" == */Gaia-"$release"/* ]] ||
        fail "upstream now publishes Gaia $release, and the url of [$entry] in pin.toml is for another release; write the new links of all three files into pin.toml and the Dockerfile, and run this again"
done

# Compute every digest before the first write, so a download that fails
# leaves the pin as it was. curl continues a transfer that broke from the
# bytes that it has, because the largest file is 6.2 GB.
work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT
declare -A digests
for entry in "${entries[@]}"; do
    echo "downloading $entry" >&2
    http -fL --retry 5 --retry-all-errors --max-time 7200 -C - \
        -o "$work/$entry" "$(pin_value "$entry" url)" ||
        fail "the download of $entry stopped"
    # The file starts with CCAT and the version of its format, which is
    # little-endian. The solver refuses a file in another format.
    [[ "$(head -c 8 "$work/$entry" | od -An -tx1 | tr -d ' ')" == 4343415402000000 ]] ||
        fail "$entry is not a catalog of format version 2, the version that package.toml names"
    digests[$entry]="$(sha256sum "$work/$entry" | cut -d' ' -f1)"
    rm "$work/$entry"
done

for entry in "${entries[@]}"; do
    url="$(pin_value "$entry" url)"
    digest="${digests[$entry]}"
    pinned_digest="$(pin_value "$entry" sha256)"
    grep -q "sha256:$pinned_digest" "$here/Dockerfile" ||
        fail "the Dockerfile does not fetch $entry.bin by the digest in pin.toml, $pinned_digest"
    sed -i "s/sha256:$pinned_digest/sha256:$digest/" "$here/Dockerfile"
    set_pin "$entry" "$latest" "$url" "$digest" "$(generic_purl "$entry" "$latest" "$url" "$digest")"
done
set_toml "$here/package.toml" package version "\"$latest\""
set_toml "$here/package.toml" package revision 1
set_toml "$here/package.toml" package.upstream gaia "\"$release\""
bumped star-catalog "$pinned" "$latest"
echo "the digests are of this bump's own download; upstream signs nothing and publishes no digest"
next_step "make workflows at the top of the repository, and compare data/NOTICE and README.md with celestial's page on the catalog"
