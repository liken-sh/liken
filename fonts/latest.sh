#!/usr/bin/env bash
#
# Report the releases that the fonts image takes its fonts from, and
# the newest release of each project.
#
# The image takes files from four projects, and each one is a pin of
# its own:
#
#   - Noto, one font for each script, from the monthly release of
#     notofonts/notofonts.github.io. Debian's package of these fonts is
#     from 2020.
#   - Noto Sans CJK, from the newest Sans release of notofonts/noto-cjk.
#     The same repository releases Noto Serif CJK under Serif tags.
#   - Noto Color Emoji, from the newest release of
#     googlefonts/noto-emoji.
#   - GNU Unifont, from ftp.gnu.org.
#
# `liken` takes each file as its project publishes it, so no pin has a
# channel, and both channel columns print `-`. Under the rule in root
# plan 83 each one follows the newest release.
#
# --bump writes the version, the URL, the digest, and the purl of each
# font into pin.toml, which the build reads. The Noto projects sign
# nothing and publish no checksum of a font, so their digests come from
# the bump's own download over HTTPS from GitHub. GNU Unifont signs each
# font, and the bump verifies the signature against
# unifont-signing-key.asc, the key of Unifont's maintainer, before it
# writes the digest. keyserver.ubuntu.com serves that key with its
# current expiry date, and GNU's keyring,
# https://ftp.gnu.org/gnu/gnu-keyring.gpg, has the same fingerprint. The
# bump stops when the key in the file has expired. Then download the
# key again, and check its fingerprint against GNU's keyring.
#
# Each Noto release can add a family. The bump adds an entry for each
# new Noto Sans family that the list `skipped` below does not name, and
# prints the name of each other new family, for a person to decide. It
# stops when a release no longer has a family that pin.toml lists.
#
# Usage:
#   fonts/latest.sh          report each pin and its newest release
#   fonts/latest.sh --bump   write the newest releases into pin.toml and
#                            package.toml

set -euo pipefail

here="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
# shellcheck source-path=SCRIPTDIR source=../toolchains/pin.sh
source "$here/../toolchains/pin.sh"

require_tools jq sha256sum

noto_repo=notofonts/notofonts.github.io
noto_tag="noto-monthly-release-"
cjk_repo=notofonts/noto-cjk
emoji_repo=googlefonts/noto-emoji
unifont_url=https://ftp.gnu.org/gnu/unifont

# skipped matches each Noto family that the image leaves out:
#
#   - Noto Sans itself, for the Latin, Greek, and Cyrillic scripts. It
#     is the font of the brand, and brand/fonts/ has it.
#   - a font that is not for reading text: the Mono, Display, UI, and
#     Test families, except the one in `arabic_ui` below
#   - a second style of a script that the image has, such as the looped
#     letters of Thai and the regional forms of Tifinagh. A plain Noto
#     Sans family covers the same characters.
#   - a serif, or another style, of a script that has a sans, and the
#     Fangsong styles of the Khitan small script, which has a serif
#   - notation for music, and hentaigana, the obsolete forms of kana.
#     Neither is a script of its own, and Unifont draws them.
skipped='^Noto(.*(Mono|Display|UI|Test|Looped|Unjoined)'
skipped+='|Sans|SansSyriac(Eastern|Western)|SansTifinagh.+'
skipped+='|KufiArabic|NaskhArabic|NastaliqUrdu|RashiHebrew|TraditionalNushu'
skipped+='|Serif|Serif(Armenian|Balinese|Bengali|Devanagari|Ethiopic|Georgian|Grantha|Gujarati|Gurmukhi|Hebrew'
skipped+='|Kannada|Khmer|Khojki|Lao|Malayalam|Myanmar|Oriya|Sinhala|Tamil|Telugu|Thai|Vithkuqi)'
skipped+='|FangsongKSS.*'
skipped+='|Music|ZnamennyMusicalNotation|SerifHentaigana)$'

# arabic_ui is the one UI family that the image has, although `skipped`
# matches its name. The player draws a subtitle with libass, which scales
# a font until its bounding height, usWinAscent plus usWinDescent in its
# OS/2 table, is the size of the text. The bounding height of Noto Sans
# Arabic is 2.17 of its font size, against 1.52 for Noto Sans, so its
# letters draw at 0.70 of the scale of the Latin ones. Noto Sans Arabic UI
# has the same letters with a bounding height of 1.36.
#
# It has fewer characters than Noto Sans Arabic, so the image has both. No
# other script has a Noto Sans UI family.
arabic_ui=NotoSansArabicUI

# newest_emoji: print the tag of the newest release of noto-emoji. Its
# tags have two forms, v2.051 and v2026-09-24-unicode18_0, which do not
# sort together, so the date of the release decides.
newest_emoji() {
    github_api "repos/$emoji_repo/releases?per_page=100" |
        jq -r 'map(select((.draft or .prerelease) | not)) | max_by(.published_at) | .tag_name'
}

noto="$(pin_value NotoSerifTibetan-Regular version)"
cjk="$(pin_value NotoSansCJK-Regular version)"
emoji="$(pin_value NotoColorEmoji version)"
unifont="$(pin_value unifont version)"

latest_noto="$(newest_tag "https://github.com/$noto_repo" '^[0-9]{4}\.[0-9]{2}\.[0-9]{2}$' "$noto_tag")" || latest_noto=""
latest_cjk="$(newest_tag "https://github.com/$cjk_repo" '^[0-9]+\.[0-9]+$' Sans)" || latest_cjk=""
latest_emoji="$(newest_emoji)" || latest_emoji=""
latest_unifont="$(fetch_text "$unifont_url/" | grep -oE 'unifont-[0-9]+(\.[0-9]+)+/' |
    sed -e 's|^unifont-||' -e 's|/$||' | sort -V | tail -1)" || latest_unifont=""

row fonts "$noto" "$latest_noto" - - - "newest monthly release of Noto"
row "  noto-cjk" "$cjk" "$latest_cjk" - - - "newest Sans release of noto-cjk"
row "  noto-emoji" "$emoji" "$latest_emoji" - - - "newest release of noto-emoji"
row "  unifont" "$unifont" "$latest_unifont" - - - "newest release on ftp.gnu.org"

[[ "${1:-}" == "--bump" ]] || exit 0

work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT

raw=https://raw.githubusercontent.com

# digests <directory>: read lines of "<entry> <url>", and write the
# sha256 of what each URL serves to a file named for the entry. Eight
# downloads run at one time, as in fetch.sh.
digests() {
    local dir="$1" entry url
    mkdir -p "$dir"
    while read -r entry url; do
        while (($(jobs -rp | wc -l) >= 8)); do
            wait -n || true
        done
        { digest_of_url "$url" >"$dir/$entry.partial" && mv "$dir/$entry.partial" "$dir/$entry"; } &
    done
    wait
}

# bump_noto moves every font of the monthly release. All the digests are
# at hand before it writes the first one, so a download that fails
# leaves pin.toml as it was.
bump_noto() {
    local tag="$noto_tag$latest_noto" pinned entry path url
    # The unhinted build has the outlines as they were drawn. ttfautohint
    # makes the hinted build, whose instructions move the outlines to
    # the pixel grid for small text on a coarse screen, and add 5 MB.
    github_api "repos/$noto_repo/git/trees/$tag?recursive=1" >"$work/tree.json"
    [[ "$(jq .truncated "$work/tree.json")" == false ]] || fail "GitHub cut the list of files of $tag short"
    jq -r '.tree[].path | capture("^fonts/(?<f>Noto[^/]+)/unhinted/ttf/(?<e>\\k<f>-Regular)\\.ttf$") | "\(.f) \(.e)"' \
        "$work/tree.json" | LC_ALL=C sort >"$work/families"

    pinned="$(sed -n 's/^\[\(Noto.*-Regular\)\]$/\1/p' "$here/pin.toml" | grep -vx NotoSansCJK-Regular)"
    while read -r entry; do
        grep -q " $entry$" "$work/families" ||
            fail "$tag has no $entry. Find the family that replaces it, and edit pin.toml by hand."
    done <<<"$pinned"

    while read -r family entry; do
        [[ "$family" =~ $skipped && "$family" != "$arabic_ui" ]] && continue
        if ! grep -qx "$entry" <<<"$pinned"; then
            [[ "$family" == NotoSans* ]] || {
                echo "new family, not added: $family. Add it to pin.toml or to skipped in fonts/latest.sh."
                continue
            }
            echo "new family: $family"
            echo "$entry" >>"$work/new"
        fi
        echo "$entry $raw/$noto_repo/$tag/fonts/$family/unhinted/ttf/$entry.ttf"
    done <"$work/families" >"$work/lines"
    grep '^new family' "$work/lines" || true
    sed -i '/^new family/d' "$work/lines"

    digests "$work/noto" <"$work/lines"
    while read -r entry url; do
        [[ -s "$work/noto/$entry" ]] || fail "$url did not download"
    done <"$work/lines"

    if [[ -s "$work/new" ]]; then
        while read -r entry; do
            printf '\n[%s]\nversion = ""\nurl = ""\nsha256 = ""\npurl = ""\nlicense = "OFL-1.1"\ntype = "library"\n' "$entry"
        done <"$work/new" >>"$here/pin.toml"
    fi
    while read -r entry url; do
        path="${url#"$raw/$noto_repo/$tag/"}"
        set_pin "$entry" "$latest_noto" "$url" "$(cat "$work/noto/$entry")" "$(github_purl "$noto_repo" "$tag")#$path"
    done <"$work/lines"

    # The version of the image is the date of the Noto release, and a
    # new date starts the image's revisions at 1 again.
    set_toml "$here/package.toml" package version "\"${latest_noto//./}\""
    set_toml "$here/package.toml" package revision 1
    set_toml "$here/package.toml" package.upstream noto "\"$latest_noto\""
    bumped noto "$noto" "$latest_noto"
    echo "Noto signs nothing, so the digests come from this bump's own download"
    next_step "take the same Noto release in brand/fonts: replace the three TTF files, set RELEASE and the digests in brand/fonts/web/make.py, and run make -C brand web-fonts"
}

bump_cjk() {
    local url="$raw/$cjk_repo/Sans$latest_cjk/Sans/OTC/NotoSansCJK-Regular.ttc" digest
    digest="$(digest_of_url "$url")"
    set_pin NotoSansCJK-Regular "$latest_cjk" "$url" "$digest" "$(github_purl "$cjk_repo" "Sans$latest_cjk")#Sans/OTC/NotoSansCJK-Regular.ttc"
    set_toml "$here/package.toml" package.upstream noto-cjk "\"$latest_cjk\""
    bumped noto-cjk "$cjk" "$latest_cjk"
    echo "noto-cjk signs nothing, so the digest comes from this bump's own download"
}

# The emoji font has two builds. The renderer of liken's screens draws
# the one that holds a bitmap of each emoji, in the table CBDT, so the
# bump stops when the file has no such table.
bump_emoji() {
    local path=2D/fonts/NotoColorEmoji.ttf url
    url="$raw/$emoji_repo/$latest_emoji/$path"
    fetch_file "$url" "$work/emoji.ttf"
    grep -qa CBDT < <(head -c 1024 "$work/emoji.ttf") || fail "$url has no CBDT table"
    set_pin NotoColorEmoji "$latest_emoji" "$url" "$(sha256sum "$work/emoji.ttf" | cut -d' ' -f1)" \
        "$(github_purl "$emoji_repo" "$latest_emoji")#$path"
    set_toml "$here/package.toml" package.upstream noto-emoji "\"$latest_emoji\""
    bumped noto-emoji "$emoji" "$latest_emoji"
    echo "noto-emoji signs nothing, so the digest comes from this bump's own download"
}

bump_unifont() {
    local name url digest
    for name in unifont unifont_upper; do
        url="$unifont_url/unifont-$latest_unifont/$name-$latest_unifont.otf"
        fetch_file "$url" "$work/$name.otf"
        fetch_file "$url.sig" "$work/$name.otf.sig"
        verify_signature --signer 95D2E9AB8740D8046387FD151A09227B1F435A33 \
            "$here/unifont-signing-key.asc" "$work/$name.otf.sig" "$work/$name.otf"
    done
    for name in unifont unifont_upper; do
        url="$unifont_url/unifont-$latest_unifont/$name-$latest_unifont.otf"
        digest="$(sha256sum "$work/$name.otf" | cut -d' ' -f1)"
        set_pin "$name" "$latest_unifont" "$url" "$digest" "$(generic_purl "$name" "$latest_unifont" "$url" "$digest")"
    done
    set_toml "$here/package.toml" package.upstream unifont "\"$latest_unifont\""
    bumped unifont "$unifont" "$latest_unifont"
    echo "the signature of each Unifont font checks against unifont-signing-key.asc"
}

moved=0
if bump_needed noto "$noto" "$latest_noto"; then bump_noto; moved=1; fi
if bump_needed noto-cjk "$cjk" "$latest_cjk"; then bump_cjk; moved=1; fi
if bump_needed noto-emoji "$emoji" "$latest_emoji"; then bump_emoji; moved=1; fi
if bump_needed unifont "$unifont" "$latest_unifont"; then bump_unifont; moved=1; fi
((moved)) || exit 0
next_step "raise the revision in package.toml when the Noto release did not move, run make workflows,"
echo "and run the smoke check, which reads the characters that the fonts cover"
