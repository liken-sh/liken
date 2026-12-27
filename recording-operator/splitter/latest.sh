#!/usr/bin/env bash
#
# Reports the OpenVINO runtime that the splitter's image has, and the
# newest release.
#
# Intel builds an archive of each release for each Ubuntu release, such as
# ubuntu26, and that name is the pin's channel. The image runs on the
# Debian of the bases, so the newest Ubuntu's archive is the newest
# channel. storage.openvinotoolkit.org/filetree.json lists the archives.
# Intel publishes a .sha256 file for each one, and no signature, so the
# digest rests on the HTTPS connection alone. The titles image of
# library-operator pins the same archive, and its latest.sh moves that one.
#
# Usage:
#   recording-operator/splitter/latest.sh          report the pin
#   recording-operator/splitter/latest.sh --bump   write the newest release
set -euo pipefail

here="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
# shellcheck source-path=SCRIPTDIR source=../../toolchains/pin.sh
source "$here/../../toolchains/pin.sh"
dockerfile="$here/Dockerfile"

work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT

url="$(grep -oE 'https://[^ ]*/openvino_toolkit_[^ ]*\.tgz' "$dockerfile")"
channel="$(sed -E 's|.*/openvino_toolkit_([a-z]+[0-9]+)_.*|\1|' <<<"$url")"
version="$(sed -E 's|.*/openvino_toolkit_[a-z]+[0-9]+_([0-9]+\.[0-9]+\.[0-9]+)\..*|\1|' <<<"$url")"

# Every Linux archive of the newest release for x86_64, as "directory
# file". The directory of a release that ends in .0 has no .0.
latest="$(github_api repos/openvinotoolkit/openvino/releases/latest | jq -r .tag_name)" || latest=""
newest_channel=""
if [[ -n "$latest" ]] &&
    fetch_text https://storage.openvinotoolkit.org/filetree.json --max-time 300 |
    jq -r '.children[] | select(.name == "repositories") | .children[] | select(.name == "openvino")
            | .children[] | select(.name == "packages") | .children[] | .name as $d
            | .children[]? | select(.name == "linux") | .children[] | .name
            | select(test("_x86_64\\.tgz$")) | "\($d) \(.)"' |
    awk -v v="$latest" 'index($2, "_" v ".") > 0' >"$work/archives"; then
    newest_channel="$(grep -oE 'openvino_toolkit_ubuntu[0-9]+' "$work/archives" |
        sed 's/^openvino_toolkit_//' | sort -V | tail -1)" || newest_channel=""
else
    latest=""
fi

row openvino "$version" "$latest" "$channel" "${newest_channel:-?}" - \
    "OpenVINO's runtime archive in splitter/Dockerfile"

[[ "${1:-}" == "--bump" ]] || exit 0

[[ -n "$latest" ]] || fail "GitHub or storage.openvinotoolkit.org did not answer"
[[ -n "$newest_channel" ]] || fail "OpenVINO $latest has no Ubuntu archive for x86_64"
[[ "$latest" != "$version" || "$newest_channel" != "$channel" ]] || {
    echo "openvino $version ($channel) is current"
    exit 0
}
read -r directory file < <(grep " openvino_toolkit_${newest_channel}_" "$work/archives")
new="https://storage.openvinotoolkit.org/repositories/openvino/packages/$directory/linux/$file"
sha256="$(fetch_text "$new.sha256" | awk -v f="$file" '$2 == f { print $1 }')"
[[ "$sha256" =~ ^[0-9a-f]{64}$ ]] || fail "no checksum for $file"
old_sha256="$(sed -nE 's/^sha256 = "([0-9a-f]{64})"$/\1/p' "$here/pin.toml")"
sed -i "s|$url|$new|; s|$old_sha256|$sha256|" "$dockerfile"
set_pin openvino "$latest" "$new" "$sha256" \
    "$(generic_purl openvino "$latest" "$new" "$sha256")" \
    "cpe:2.3:a:intel:openvino:$latest:*:*:*:*:*:*:*"
bumped openvino "$version ($channel)" "$latest ($newest_channel)"
next_step "docker buildx bake recording-operator-splitter at the top of the repository"
