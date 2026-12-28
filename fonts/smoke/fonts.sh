#!/usr/bin/env bash
# Checks the fonts image before it ships: it has its notice and its SBOM
# record, it has each font of pin.toml at its digest and no other file,
# the emoji font is the bitmap build, and the fonts cover a sample of
# each script. The last check runs python3 with its standard library.
#
# Usage: fonts.sh <image>
set -euo pipefail

image=$1
here=$(cd "$(dirname "$0")/.." && pwd)

"$here/../notices/check.sh" "$image" \
	usr/share/doc/fonts/copyright usr/share/doc/liken/fonts.cdx.json

version=$(sed -n 's/^noto = "\(.*\)"$/\1/p' "$here/package.toml")
grep -qx "version = \"${version//./}\"" "$here/package.toml" || {
	echo "package.toml's version is not ${version//./}, the date of its noto release" >&2
	exit 1
}

work=$(mktemp -d)
id=$(docker create "$image" /none)
trap 'docker rm "$id" >/dev/null; rm -rf "$work"' EXIT
docker cp "$id:/usr/share" - | tar -xC "$work"
tree=$work/share

# One line for each entry of pin.toml, as sha256sum --check reads it.
awk '
	/^\[/ { name = substr($0, 2, length($0) - 2) }
	$1 == "url" { extension = $3; sub(/.*\./, "", extension); sub(/"/, "", extension) }
	$1 == "sha256" {
		gsub(/"/, "", $3)
		print $3 "  fonts/" (name ~ /^unifont/ ? "unifont" : "noto") "/" name "." extension
	}' "$here/pin.toml" >"$work/sums"
[ -s "$work/sums" ] || {
	echo "pin.toml lists no font" >&2
	exit 1
}
(cd "$tree" && sha256sum --check --strict --quiet "$work/sums")

{
	cut -c67- "$work/sums"
	echo doc/fonts/copyright
	echo doc/liken/fonts.cdx.json
} | sort >"$work/expected"
(cd "$tree" && find . -type f | sed 's|^\./||' | sort) >"$work/held"
diff "$work/expected" "$work/held" || {
	echo "the image holds other files than pin.toml lists" >&2
	exit 1
}

# syft copies each component of the record into the SBOM of every image
# that copies the fonts.
fonts=$(wc -l <"$work/sums")
recorded=$(jq '.components | length' "$tree/doc/liken/fonts.cdx.json")
[ "$recorded" -eq "$fonts" ] || {
	echo "the SBOM record lists $recorded fonts, and pin.toml lists $fonts" >&2
	exit 1
}

grep -qa CBDT < <(head -c 1024 "$tree/fonts/noto/NotoColorEmoji.ttf") || {
	echo "NotoColorEmoji.ttf has no CBDT table, the bitmaps that liken's screens draw" >&2
	exit 1
}

python3 "$here/smoke/coverage.py" "$tree/fonts"
echo "the fonts image holds the $fonts fonts of pin.toml, from Noto's release of $version"
