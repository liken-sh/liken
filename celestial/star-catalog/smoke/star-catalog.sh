#!/usr/bin/env bash
# Checks a star catalog image before it ships: the catalog has the digest
# that pin.toml names, any user can read it, the license and the credit
# that ESA requires are beside it, and the image contains nothing else.
#
# Usage: star-catalog.sh <image>
set -euo pipefail

# The list of files below is in byte order.
export LC_ALL=C

image=$1
here=$(cd "$(dirname "$0")/.." && pwd)

# The image's name ends in the size: star-catalog-small:<tag>.
name=${image##*/}
name=${name%%[:@]*}
entry=catalog-${name#star-catalog-}

fail() {
	echo "star-catalog.sh: $image: $*" >&2
	exit 1
}

want=$(awk -v entry="[$entry]" '/^\[/ { inside = ($0 == entry) } inside && $1 == "sha256" { gsub(/"/, "", $3); print $3 }' "$here/pin.toml")
[ -n "$want" ] || fail "pin.toml has no [$entry]"

# The image has no program, so the command names one that does not exist,
# and the container never starts.
id=$(docker create "$image" /none)
trap 'docker rm "$id" >/dev/null' EXIT

# Every file of the image, with its mode. docker adds the mount points
# of a container, such as /dev and /etc/hosts, to the export.
files=$(docker export "$id" | tar -tv | awk '$1 ~ /^-/ && $NF !~ /^(\.dockerenv|dev\/|etc\/)/ { print $1, $NF }' | sort -k2)
expected="-r--r--r-- LICENSE
-r--r--r-- NOTICE
-r--r--r-- catalog.bin
-rw-r--r-- usr/share/doc/liken/$name.cdx.json"
[ "$files" = "$expected" ] || fail "the image contains these files:
$files
and it must contain these:
$expected"

# The stream goes to sha256sum with no copy on disk, because the largest
# catalog is 6.2 GB and a CI runner has little space left beside it.
got=$(docker cp "$id:/catalog.bin" - | tar -xO | sha256sum | cut -d' ' -f1)
[ "$got" = "$want" ] || fail "/catalog.bin has sha256 $got, and pin.toml names $want"

notice=$(docker cp "$id:/NOTICE" - | tar -xO)
for line in "Credit: ESA, Gaia DPAC" "Credit: ESA" "https://creativecommons.org/licenses/by-nc/3.0/igo/"; do
	grep -qE "^ *$line\$" <<<"$notice" || fail "/NOTICE does not have the line $line"
done
record=$(docker cp "$id:/usr/share/doc/liken/$name.cdx.json" - | tar -xO)
grep -q "$want" <<<"$record" || fail "the SBOM record does not name the catalog's sha256 $want"
[ "$(grep -c '"bom-ref"' <<<"$record")" = 1 ] || fail "the SBOM record lists more than the image's own catalog"

echo "$image contains $entry with sha256 $got"
