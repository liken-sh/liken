#!/usr/bin/env bash
# Checks the model's image before it ships: the model has the digest that
# /NOTICE gives for the file in the image, /NOTICE says which published
# file it came from, with the URL and digest of pin.toml, model.json names the file, any user can read every file, and
# the image contains nothing else.
#
# Usage: htdemucs.sh <image>
set -euo pipefail

# The list of files below is in byte order.
export LC_ALL=C

image=$1
here=$(cd "$(dirname "$0")/.." && pwd)

fail() {
	echo "htdemucs.sh: $image: $*" >&2
	exit 1
}

# pin <key>: the value of a key of the published file's entry.
pin() {
	awk -v key="$1" '/^\[/ { inside = ($0 == "[htdemucs_6s]") } inside && $1 == key { gsub(/"/, "", $3); print $3 }' "$here/pin.toml"
}
published=$(pin sha256)
url=$(pin url)
[ -n "$published" ] && [ -n "$url" ] || fail "pin.toml has no sha256 and url"

# The image has no program, so the command names one that does not exist,
# and the container never starts.
id=$(docker create "$image" /none)
trap 'docker rm "$id" >/dev/null' EXIT

# Every file of the image, with its mode. docker adds the mount points
# of a container, such as /dev and /etc/hosts, to the export.
files=$(docker export "$id" | tar -tv | awk '$1 ~ /^-/ && $NF !~ /^(\.dockerenv|dev\/|etc\/)/ { print $1, $NF }' | sort -k2)
expected="-r--r--r-- LICENSE
-r--r--r-- NOTICE
-r--r--r-- htdemucs_6s.onnx
-r--r--r-- model.json
-rw-r--r-- usr/share/doc/liken/htdemucs-6s.cdx.json"
[ "$files" = "$expected" ] || fail "the image contains these files:
$files
and it must contain these:
$expected"

# read_file <path>: print one file of the image.
read_file() {
	docker cp "$id:$1" - | tar -xO
}

notice=$(read_file /NOTICE)
want=$(sed -nE 's/^  Image SHA-256: ([0-9a-f]{64})$/\1/p' <<<"$notice")
[ -n "$want" ] || fail "/NOTICE has no Image SHA-256"
got=$(read_file /htdemucs_6s.onnx | sha256sum | cut -d' ' -f1)
[ "$got" = "$want" ] || fail "/htdemucs_6s.onnx has sha256 $got, and /NOTICE says $want"
grep -qF "SHA-256: $published" <<<"$notice" || fail "/NOTICE does not name the sha256 of the published file, $published"
grep -qF "Source:  $url" <<<"$notice" || fail "/NOTICE does not name the source $url"

grep -qF '"file": "htdemucs_6s.onnx"' <<<"$(read_file /model.json)" || fail "/model.json does not name htdemucs_6s.onnx"
grep -qF "Copyright (c) Meta Platforms" <<<"$(read_file /LICENSE)" || fail "/LICENSE is not the license of Demucs"

record=$(read_file /usr/share/doc/liken/htdemucs-6s.cdx.json)
grep -qF "$published" <<<"$record" || fail "the SBOM record does not name the published sha256 $published"

echo "$image contains htdemucs_6s.onnx with sha256 $got"
