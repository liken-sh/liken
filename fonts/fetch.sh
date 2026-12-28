#!/usr/bin/env bash
#
# Download every font that pin.toml lists, by its URL and its digest.
# The build of the fonts image runs this script.
#
# A font's file is named for its entry in pin.toml, and has the
# extension of its URL. So the name does not change when a release
# changes the URL, and a program can open a font by its path.
#
# Usage:
#   fonts/fetch.sh [<directory>]   put the fonts in noto/ and unifont/
#                                  under the directory, fonts/dist when
#                                  the call names none, and delete every
#                                  other file in those two

set -euo pipefail

here="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
# shellcheck source-path=SCRIPTDIR source=../toolchains/pin.sh
source "$here/../toolchains/pin.sh"

require_tools sha256sum

out="${1:-$here/dist}"

# The downloads that run at one time. Most of a small font's download is
# the connection, so one at a time is slow, and all of them at once is a
# burst that GitHub can refuse.
downloads=8

# font_path <entry> <url>: print the path of a font.
font_path() {
    local family=noto
    [[ "$1" == unifont* ]] && family=unifont
    echo "$out/$family/$1.${2##*.}"
}

mapfile -t entries < <(sed -n 's/^\[\(.*\)\]$/\1/p' "$here/pin.toml")
((${#entries[@]} > 0)) || fail "pin.toml lists no font"

declare -A paths=() listed=()
for entry in "${entries[@]}"; do
    paths[$entry]="$(font_path "$entry" "$(pin_value "$entry" url)")"
    listed[${paths[$entry]}]=1
done

# Delete each file that pin.toml does not list, such as a font that a
# bump removed. A program that loads the directory reads every file in
# it. The script deletes nothing outside noto/ and unifont/.
for dir in "$out/noto" "$out/unifont"; do
    [[ -d "$dir" ]] || continue
    while IFS= read -r -d '' file; do
        [[ -n "${listed[$file]:-}" ]] || rm -f -- "$file"
    done < <(find "$dir" ! -type d -print0)
done

for entry in "${entries[@]}"; do
    while (($(jobs -rp | wc -l) >= downloads)); do
        wait -n || true
    done
    fetch_pinned "$entry" "$(pin_value "$entry" version)" "${paths[$entry]}" &
done
wait

# A download that failed printed its reason, and can leave the file of
# an earlier run in place. So the check reads the digest of each file,
# and deletes a file that does not match.
failed=0
for entry in "${entries[@]}"; do
    digest_matches "$(pin_value "$entry" sha256)" "${paths[$entry]}" || {
        echo "fetch.sh: $entry did not download" >&2
        rm -f -- "${paths[$entry]}"
        failed=$((failed + 1))
    }
done
((failed == 0)) || fail "$failed of ${#entries[@]} fonts did not download"

echo "${#entries[@]} fonts in $out"
