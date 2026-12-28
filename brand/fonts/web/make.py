# /// script
# requires-python = ">=3.12"
# dependencies = ["brotli==1.2.1", "fonttools==4.69.1"]
# ///
"""Makes the web fonts, and writes their @font-face rules in liken.css.

The websites draw all their text except code in Noto Sans, the font of
the screens. This script takes the variable fonts from the same Noto
release as the TTF files in the directory above. `make web-fonts` in
brand/ runs it, and copies the fonts to static/, where the sites serve
them. Nothing runs it in CI, because its output is committed. The
versions above are exact, because another version of either package can
write other bytes from the same font.

Each font has one axis, the weight, from 400 to 700. That covers body
text, the semibold of the sidebar, and headings. The unicode-range of
each rule lists the characters that its file has, so the browser
downloads a file only for a page that needs it:

- The Latin files, upright and italic, have the characters of an English
  page.
- The extended files have every other character of Noto Sans: the rest of
  the Latin script, Greek, and Cyrillic.
- The symbols file has the characters of the sites that Noto Sans does
  not have, from Noto Sans Symbols. That font has no italic, so italic
  text uses the upright file too.

The browser draws a character that is in none of the files in a font of
the reader's system, so the tests of the manuals and of the other pages
fail on one (webfont/webfont.go). To add a character, add it to SYMBOLS
and run `make -C brand web-fonts`. For a character that Noto Sans Symbols
does not have, main() needs a new entry with another Noto font of the
same release. Take only the characters that a page uses, because a whole
CJK font is many megabytes.

A file's name includes a part of its digest, so a font that changes gets
a new URL. A coverage report on the release channel never changes after
its release, and it refers to the fonts by these names. So a new font
must not take the URL of an old one.
"""

import hashlib
import io
import re
import urllib.request
from pathlib import Path

from fontTools import subset
from fontTools.ttLib import TTFont

RELEASE = "noto-monthly-release-2026.12.01"
SOURCE = (
    f"https://raw.githubusercontent.com/notofonts/notofonts.github.io/{RELEASE}/fonts/"
)

# Noto signs nothing and publishes no checksum of a font. Each digest is
# of a download over HTTPS from GitHub. For a new release, write the new
# digests here in the commit that also replaces the TTF files.
UPRIGHT = (
    "NotoSans/unhinted/slim-variable-ttf/NotoSans%5Bwght%5D.ttf",
    "fb53504de62e767a54695416123d68d67f71c9b69722175184ad56e7dd13547b",
)
ITALIC = (
    "NotoSans/unhinted/slim-variable-ttf/NotoSans-Italic%5Bwght%5D.ttf",
    "28602f4b032ed8f5d91445e830585f34aba54ff9d3ac3e58c0b8834f3d6ae684",
)
SYMBOL = (
    "NotoSansSymbols/unhinted/slim-variable-ttf/NotoSansSymbols%5Bwght%5D.ttf",
    "63724daeff6755a45933b9a5e3a3b41df5df8fe925c0f4c991f2f68c08a4182d",
)

# The characters of the Latin files: ASCII and Latin-1, the few letters
# and accents outside them that Western European languages use, the
# punctuation and spaces of the block U+2000, the euro sign, the trademark
# sign, and the minus sign.
LATIN = {
    *range(0x0020, 0x007F),
    *range(0x00A0, 0x0100),
    *range(0x2000, 0x2070),
    *map(
        ord,
        "\u0131\u0152\u0153\u02bb\u02bc\u02c6\u02da\u02dc\u20ac\u2122\u2212\ufeff\ufffd",
    ),
}

# The characters of the extended files: every other one that Noto Sans has.
EXTENDED = {*range(0x00A0, 0x110000)} - LATIN

# The characters of the symbols file: the simple arrows, which the
# stylesheet, the release channel, and the devlog draw, and the flat, the
# natural, and the sharp of music, for the manuals of the instruments.
SYMBOLS = {*map(ord, "←↑→↓↔↕↖↗↘↙♭♮♯")}

WEB = Path(__file__).resolve().parent
STYLESHEET = WEB.parent.parent / "liken.css"

# The script replaces the text between these two lines of liken.css.
BEGIN = "/* fonts/web/make.py writes the rules from here to the end mark. */\n"
END = "/* The end of the rules that fonts/web/make.py writes. */\n"


def download(name, digest):
    with urllib.request.urlopen(SOURCE + name, timeout=120) as response:
        data = response.read()
    found = hashlib.sha256(data).hexdigest()
    if found != digest:
        raise SystemExit(f"make.py: {name} has the sha256 {found}, want {digest}")
    return data


def unicode_range(chars):
    ranges = []
    for char in sorted(chars):
        if ranges and char == ranges[-1][1] + 1:
            ranges[-1][1] = char
        else:
            ranges.append([char, char])
    return ", ".join(
        f"U+{first:04X}" if first == last else f"U+{first:04X}-{last:04X}"
        for first, last in ranges
    )


def woff2(font, chars):
    """The part of the font that draws chars, as a WOFF2 file.

    It keeps every layout feature, such as kerning, the placement of
    accents, and figures of one width, and every record of the name table,
    which has the copyright and the license.
    """
    options = subset.Options(
        flavor="woff2", layout_features=["*"], name_IDs=["*"], name_languages=["*"]
    )
    loaded = subset.load_font(io.BytesIO(font), options)
    subsetter = subset.Subsetter(options)
    subsetter.populate(unicodes=chars)
    subsetter.subset(loaded)
    out = io.BytesIO()
    subset.save_font(loaded, out, options)
    return out.getvalue()


def rule(style, name, chars):
    return f"""@font-face {{
  font-family: "Noto Sans";
  font-style: {style};
  font-weight: 400 700;
  font-display: swap;
  src: url("/brand/fonts/{name}") format("woff2");
  unicode-range: {unicode_range(chars)};
}}
"""


def main():
    upright, italic, symbol = (download(*font) for font in (UPRIGHT, ITALIC, SYMBOL))

    # The name of each file, its font, the characters that it takes from
    # the font, and the styles that draw from it.
    parts = [
        ("latin", upright, LATIN, ["normal"]),
        ("latin-italic", italic, LATIN, ["italic"]),
        ("extended", upright, EXTENDED, ["normal"]),
        ("extended-italic", italic, EXTENDED, ["italic"]),
        ("symbols", symbol, SYMBOLS, ["normal", "italic"]),
    ]

    files, rules = {}, []
    for part, font, wanted, styles in parts:
        # The rule lists only the characters that the font has, because
        # the check of the manuals reads the rules.
        chars = wanted & set(TTFont(io.BytesIO(font)).getBestCmap())
        if part == "symbols" and chars != wanted:
            raise SystemExit(
                f"make.py: the symbols font lacks {[*map(chr, wanted - chars)]}"
            )
        data = woff2(font, chars)
        name = f"noto-sans-{part}.{hashlib.sha256(data).hexdigest()[:8]}.woff2"
        files[name] = data
        rules += [rule(style, name, chars) for style in styles]

    css = STYLESHEET.read_text()
    block = re.compile(re.escape(BEGIN) + ".*?" + re.escape(END), re.DOTALL)
    if len(block.findall(css)) != 1:
        raise SystemExit("make.py: liken.css does not have the two marks once")
    STYLESHEET.write_text(block.sub(lambda _: BEGIN + "".join(rules) + END, css))

    for old in WEB.glob("*.woff2"):
        old.unlink()
    for name, data in files.items():
        (WEB / name).write_bytes(data)
        print(f"{len(data):>7} {name}")


if __name__ == "__main__":
    main()
