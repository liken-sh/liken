#!/usr/bin/env bash
#
# Report which file of htdemucs_6s the image is built from and which
# ONNX Runtime folds it, and whether either has moved.
#
# StemSplitio publishes the ONNX file in a repository on Hugging Face.
# It has no releases and no version number. So the version is the model's
# six-source form and the UTC date of the last commit that touched the
# file, from Hugging Face's API. The same API gives the file's SHA-256
# and size. When the file changed twice on one day, the version also
# ends in the start of the new digest. A repository on Hugging Face has
# no channel, so both channel columns print `-`.
#
# ONNX Runtime and the packages it imports are wheels from PyPI, the
# newest release of each, for the Python of the python entry of
# toolchains/images.toml.
#
# --bump writes what moved into pin.toml, the Dockerfile, package.toml,
# data/NOTICE, and README.md. Then it folds the model with docker, and
# writes the digest and size of the result into the Dockerfile and
# data/NOTICE. It folds even when no pin moved, so it also records the
# result of a new python image. The converter signs nothing, and PyPI's
# digests are unsigned, so each digest is the one the server lists on
# the day of the bump.
#
# This pin follows the converted file, not Demucs. Demucs's repository
# is archived.
#
# Usage:
#   htdemucs/latest.sh          report the pins and what is newest
#   htdemucs/latest.sh --bump   write the newest into the pins and fold

set -euo pipefail

here="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
# shellcheck source-path=SCRIPTDIR source=../toolchains/pin.sh
source "$here/../toolchains/pin.sh"

require_tools jq

repository="StemSplitio/htdemucs-6s-onnx"
api="https://huggingface.co/api/models/$repository/tree/main?expand=true"

pinned="$(pin_value htdemucs_6s version)"
pinned_digest="$(pin_value htdemucs_6s sha256)"

# The commit, date, digest, and size of the file, as four words.
file="$(fetch_text "$api" | jq -r '.[] | select(.path == "htdemucs_6s.onnx")
    | "\(.lastCommit.id) \(.lastCommit.date[:10]) \(.lfs.oid) \(.size)"')" || file=""
read -r commit date digest size <<<"$file" || true

latest=""
if [[ -n "${digest:-}" ]]; then
    latest="6s.${date//-/}"
    if [[ "$digest" == "$pinned_digest" ]]; then
        # A commit that left the bytes alone moves nothing.
        latest="$pinned"
    elif [[ "$latest" == "${pinned%.????????}" ]]; then
        latest="$latest.${digest:0:8}"
    fi
fi

row htdemucs "$pinned" "$latest" - - - "last commit to htdemucs_6s.onnx of $repository"

# The wheel tag of the pinned Python, such as cp314.
python="$(image_of python)"
python="${python#*:}"
python_tag="cp$(cut -d. -f1,2 <<<"$python" | tr -d .)"

# Each wheel's newest release, as its version, digest, and URL.
wheels=(onnxruntime numpy protobuf flatbuffers packaging)
declare -A newest
for wheel in "${wheels[@]}"; do
    newest[$wheel]="$(fetch_text "https://pypi.org/pypi/$wheel/json" | jq -r --arg tag "-$python_tag-$python_tag-" '
        .info.version as $version
        | [.urls[] | select(.filename | endswith("-none-any.whl")
            or (contains($tag) and contains("manylinux") and endswith("x86_64.whl")))]
        | if length == 0 then empty else "\($version) \(.[0].digests.sha256) \(.[0].url)" end')" ||
        newest[$wheel]=""
    row "  $wheel" "$(pin_value "$wheel" version)" "${newest[$wheel]%% *}" - - - "folds the model, from PyPI"
done

[[ "${1:-}" == "--bump" ]] || exit 0

require_tools jq docker
[[ -n "$latest" ]] || fail "Hugging Face did not answer"
for wheel in "${wheels[@]}"; do
    [[ -n "${newest[$wheel]}" ]] || fail "PyPI has no wheel of $wheel for $python_tag, or did not answer"
done

# notice <label>: the value of one line of data/NOTICE.
notice() {
    sed -nE "s/^  $1: +([^ ]+).*$/\1/p" "$here/data/NOTICE"
}

# replace <old> <new>: write new over old in the files that repeat a pin.
replace() {
    [[ -n "$1" ]] || fail "nothing to replace with $2"
    sed -i "s|$1|$2|g" "$here/Dockerfile" "$here/data/NOTICE" "$here/README.md" "$here/package.toml"
}

grep -q "sha256:$pinned_digest" "$here/Dockerfile" ||
    fail "the Dockerfile does not fetch the file by the digest in pin.toml, $pinned_digest"

moved=""
if [[ "$latest" != "$pinned" ]]; then
    url="https://huggingface.co/$repository/resolve/$commit/htdemucs_6s.onnx"
    pinned_url="$(pin_value htdemucs_6s url)"
    pinned_commit="${pinned_url#*/resolve/}"
    replace "${pinned_commit%%/*}" "$commit"
    replace "$pinned_digest" "$digest"
    sed -i "s/^  Date:    .*/  Date:    $date/; s/^  Size:    .*/  Size:    $size bytes/" "$here/data/NOTICE"
    sed -i "s/$pinned-[0-9]*/$latest-1/g" "$here/README.md"
    set_pin htdemucs_6s "$latest" "$url" "$digest" "$(generic_purl htdemucs_6s "$latest" "$url" "$digest")"
    set_toml "$here/package.toml" package version "\"$latest\""
    bumped htdemucs "$pinned" "$latest"
    moved=model
fi

for wheel in "${wheels[@]}"; do
    read -r version sum url <<<"${newest[$wheel]}"
    old="$(pin_value "$wheel" version)"
    [[ "$version" != "$old" ]] || continue
    replace "$(pin_value "$wheel" url)" "$url"
    replace "$(pin_value "$wheel" sha256)" "$sum"
    set_pin "$wheel" "$version" "$url" "$sum" "pkg:pypi/$wheel@$version"
    if [[ "$wheel" == onnxruntime ]]; then
        replace "ONNX Runtime $old" "ONNX Runtime $version"
        set_toml "$here/package.toml" package.upstream onnxruntime "\"$version\""
    fi
    bumped "$wheel" "$old" "$version"
    moved="${moved:-wheels}"
done

work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT
docker buildx build --target folded --build-context "python=docker-image://$(image_of python)" \
    --output "type=local,dest=$work" "$here" || fail "the fold failed"
result="$(sha256sum "$work/htdemucs_6s.onnx" | cut -d' ' -f1)"
shipped="$(notice "Image SHA-256")"
if [[ "$result" != "$shipped" ]]; then
    replace "$shipped" "$result"
    sed -i "s/^  Image size:    .*/  Image size:    $(stat -c %s "$work/htdemucs_6s.onnx") bytes/" "$here/data/NOTICE"
    bumped "the folded model" "$shipped" "$result"
    moved="${moved:-result}"
fi

if [[ -z "$moved" ]]; then
    echo "htdemucs $pinned is current, and the fold gives the same bytes"
    exit 0
fi
# A new version of the model starts at revision 1, and every other
# change is a new revision of the same version.
if [[ "$moved" == model ]]; then
    revision=1
else
    revision=$(($(sed -nE 's/^revision = ([0-9]+)$/\1/p' "$here/package.toml") + 1))
    sed -i "s/$pinned-$((revision - 1))/$pinned-$revision/g" "$here/README.md"
fi
set_toml "$here/package.toml" package revision "$revision"
echo "the digests of the downloads are the ones the servers list; neither is signed"
next_step "make workflows at the top of the repository, read data/NOTICE and the sizes in README.md, and check the input and output of the model against data/model.json"
