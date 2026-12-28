"""Checks that the fonts of the image can draw a sample of each script.

Usage: coverage.py <directory of fonts>

The check reads the character map of each font with the standard library
of Python alone. For each script, one Noto font must have every
character of the sample, so that a line of text draws in one font.
Unifont does not count, because it has almost every script and would
hide a Noto font that is missing. The last sample is for Unifont itself.
"""

import pathlib
import struct
import sys

# A word of each script, most of them the script's or the language's own
# name. The first list is the scripts that people read today, and the
# second is a selection of the historical ones. The Latin, Greek, and
# Cyrillic scripts are not here: Noto Sans has them, and the brand's
# directory has that font.
SAMPLES = {
    "Adlam": "𞤆𞤵𞤤𞤢𞤪",
    "Arabic": "العربية",
    "Arabic for Persian": "فارسی گچپژ",
    "Arabic for Urdu": "اردو ٹڈڑے",
    "Armenian": "Հայերեն",
    "Balinese": "ᬩᬮᬶ",
    "Bamum": "ꚠꛀꛁ",
    "Batak": "ᯅᯖᯂ᯲",
    "Bengali": "বাংলা",
    "Braille": "⠇⠊⠅⠑⠝",
    "Buginese": "ᨒᨚᨈᨑ",
    "Canadian Aboriginal": "ᐃᓄᒃᑎᑐᑦ",
    "Chakma": "𑄌𑄋𑄴𑄟𑄳𑄦",
    "Cham": "ꨌꩌ",
    "Cherokee": "ᏣᎳᎩ",
    "Chinese, simplified": "汉语简体",
    "Chinese, traditional": "漢語繁體",
    "Devanagari": "हिन्दी",
    "Emoji": "😀🎬🔭",
    "Ethiopic": "አማርኛ",
    "Georgian": "ქართული",
    "Gujarati": "ગુજરાતી",
    "Gurmukhi": "ਪੰਜਾਬੀ",
    "Hanifi Rohingya": "𐴌𐴟𐴇",
    "Hebrew": "עברית",
    "Japanese": "日本語ひらがなカタカナ",
    "Javanese": "ꦗꦮ",
    "Kannada": "ಕನ್ನಡ",
    "Kayah Li": "ꤊꤢꤛ",
    "Khmer": "ខ្មែរ",
    "Korean": "한국어",
    "Lao": "ລາວ",
    "Lepcha": "ᰛᰩᰵ",
    "Limbu": "ᤕᤰᤌ",
    "Lisu": "ꓡꓲꓢꓴ",
    "Malayalam": "മലയാളം",
    "Mathematics": "∀∑∫≠𝑥",
    "Meetei Mayek": "ꯃꯤꯇꯩ",
    "Miao": "𖼀𖼁𖼂",
    "Mongolian": "ᠮᠣᠩᠭᠣᠯ",
    "Myanmar": "မြန်မာ",
    "NKo": "ߒߞߏ",
    "New Tai Lue": "ᦟᦹᧉ",
    "Nyiakeng Puachue Hmong": "𞄀𞄁𞄂",
    "Ol Chiki": "ᱥᱟᱱᱛᱟᱲᱤ",
    "Oriya": "ଓଡ଼ିଆ",
    "Osage": "𐓏𐓘𐓻𐓘",
    "Pahawh Hmong": "𖬀𖬁𖬂",
    "Saurashtra": "ꢱꣃꢬ",
    "SignWriting": "𝠀𝤀",
    "Sinhala": "සිංහල",
    "Sundanese": "ᮞᮥᮔ᮪ᮓ",
    "Syloti Nagri": "ꠍꠤꠟꠐꠤ",
    "Symbols": "☀☂♫",
    "Symbols 2": "⏩⏸⏹",
    "Syriac": "ܣܘܪܝܝܐ",
    "Tai Le": "ᥖᥭᥰ",
    "Tai Tham": "ᨲᩫ᩠ᩅ",
    "Tai Viet": "ꪼꪕ",
    "Tamil": "தமிழ்",
    "Telugu": "తెలుగు",
    "Thaana": "ދިވެހި",
    "Thai": "ไทย",
    "Tibetan": "བོད་ཡིག",
    "Tifinagh": "ⵜⵉⴼⵉⵏⴰⵖ",
    "Toto": "𞊐𞊑𞊒",
    "Vai": "ꕙꔤ",
    "Wancho": "𞋀𞋁𞋂",
    "Yi": "ꆈꌠꉙ",
    # Historical scripts.
    "Ahom": "𑜀𑜁𑜂",
    "Avestan": "𐬀𐬁𐬂",
    "Coptic": "ⲘⲉⲧⲢⲉⲙ",
    "Cuneiform": "𒀀𒀁𒀂",
    "Egyptian Hieroglyphs": "𓀀𓁐𓂀",
    "Glagolitic": "ⰃⰎⰀⰃ",
    "Gothic": "𐌲𐌿𐍄",
    "Khitan small script": "\U00018b00\U00018b01\U00018b02",
    "Linear B": "𐀀𐀁𐀂",
    "Ogham": "ᚑᚌᚆᚐᚋ",
    "Old Turkic": "𐰀𐰁𐰂",
    "Phoenician": "𐤀𐤁𐤂",
    "Runic": "ᚠᚢᚦᚨᚱᚲ",
    "Tangut": "\U00017000\U00017001\U00017002",
}

# Characters that only Unifont has: the letters of Syriac for Malayalam,
# and hentaigana, the obsolete forms of kana. The check fails when a Noto
# font has a sample, because the sample then does not show that a program
# needs Unifont. Choose another one.
UNIFONT_SAMPLES = {"unifont": "\u0860\u0861\u0862", "unifont_upper": "\U0001b002\U0001b003"}


def characters(path):
    """Returns the set of code points in the character map of a font."""
    data = path.read_bytes()
    # A collection starts with a list of its fonts. The fonts of the CJK
    # collection have one character map between them, so the first is
    # enough.
    font = struct.unpack_from(">I", data, 12)[0] if data[:4] == b"ttcf" else 0
    tables = {}
    for i in range(struct.unpack_from(">H", data, font + 4)[0]):
        tag, _, offset, _ = struct.unpack_from(">4sIII", data, font + 12 + 16 * i)
        tables[tag] = offset
    cmap = tables[b"cmap"]
    found = set()
    for i in range(struct.unpack_from(">H", data, cmap + 2)[0]):
        table = cmap + struct.unpack_from(">I", data, cmap + 8 + 8 * i)[0]
        layout = struct.unpack_from(">H", data, table)[0]
        if layout == 12:
            for group in range(struct.unpack_from(">I", data, table + 12)[0]):
                first, last, _ = struct.unpack_from(">III", data, table + 16 + 12 * group)
                found.update(range(first, last + 1))
        elif layout == 4:
            count = struct.unpack_from(">H", data, table + 6)[0] // 2
            lasts = struct.unpack_from(f">{count}H", data, table + 14)
            firsts = struct.unpack_from(f">{count}H", data, table + 16 + 2 * count)
            for first, last in zip(firsts, lasts):
                found.update(range(first, last + 1))
    return found


def main():
    directory = pathlib.Path(sys.argv[1])
    noto = {path.stem: characters(path) for path in sorted(directory.glob("noto/*"))}
    failed = False
    # Subtitles in Arabic draw from this font. The samples below pass
    # without it, because Noto Sans Arabic has every one of them.
    wanted = {ord(c) for script, sample in SAMPLES.items() if script.startswith("Arabic") for c in sample if c != " "}
    if not wanted <= noto.get("NotoSansArabicUI-Regular", set()):
        failed = True
        print("NotoSansArabicUI-Regular.ttf does not have the samples of Arabic", file=sys.stderr)
    for script, sample in SAMPLES.items():
        wanted = {ord(c) for c in sample if c != " "}
        if any(wanted <= has for has in noto.values()):
            continue
        failed = True
        missing = wanted - set().union(*noto.values())
        points = " ".join(f"U+{c:04X}" for c in sorted(missing))
        print(f"{script}: no Noto font has all of the sample; none has {points or 'every one together'}", file=sys.stderr)
    for name, sample in UNIFONT_SAMPLES.items():
        wanted = {ord(c) for c in sample}
        if not wanted <= characters(directory / "unifont" / f"{name}.otf"):
            failed = True
            print(f"{name}.otf does not have {sample}", file=sys.stderr)
        for font, has in noto.items():
            if wanted & has:
                failed = True
                print(f"{font} has a character of the sample for {name}.otf", file=sys.stderr)
    if failed:
        sys.exit(1)
    print(f"{len(noto)} Noto fonts cover {len(SAMPLES)} samples of text")


main()
