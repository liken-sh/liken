# Fonts for the tests of the fallback

`tests/fallback.rs` builds a font system from these files alone. Each one
is a subset of a font that the `fonts` component ships, with only the
characters that the tests draw.

| File | Characters | From |
| --- | --- | --- |
| `NotoSansCJKjp-subset.otf` | `「」、。あア東京物語直骨` | [Noto Sans CJK](https://github.com/notofonts/noto-cjk) 2.004, face 0 |
| `NotoSansCJKkr-subset.otf` | `기생충` | Noto Sans CJK 2.004, face 1 |
| `NotoSansCJKsc-subset.otf` | `「」、。東京物語直骨` | Noto Sans CJK 2.004, face 2 |
| `NotoSansDevanagari-subset.ttf` | `रामायण` | [Noto](https://github.com/notofonts/notofonts.github.io), monthly release 2026.12.01 |
| `NotoSansMongolian-subset.ttf` | `ᠮ「」` | the same release |
| `NotoSansSymbols2-subset.ttf` | `✓🎬` | the same release |
| `NotoColorEmoji-subset.ttf` | `😀🎬` | [Noto Emoji](https://github.com/googlefonts/noto-emoji) 2.057 |
| `Unifont-subset.otf` | `र東✓⿰` | [GNU Unifont](https://unifoundry.com/unifont/) 18.0.02 |

The characters overlap on purpose. A test needs two fonts with the same
character to show which one draws it.

To make a file again, or to add a character, use `pyftsubset` from
`fonttools`. `--font-number` picks the face of the CJK collection, and the
other fonts do not take it:

```sh
pyftsubset NotoSansCJK-Regular.ttc --font-number=0 --text='「」、。あア東京物語直骨' \
    --name-IDs='*' --layout-features='*' --no-hinting \
    --output-file=NotoSansCJKjp-subset.otf
```

## License

These subsets are modified versions of fonts under the SIL Open Font
License, Version 1.1. Its text is in
[`fonts/LICENSE.md`](../../../fonts/LICENSE.md).

- Noto Sans CJK: © 2014-2021 Adobe (http://www.adobe.com/).
- Noto Sans Devanagari and Noto Sans Symbols 2: Copyright 2022 The Noto
  Project Authors.
- Noto Sans Mongolian: Copyright 2023 The Noto Project Authors.
- Noto Color Emoji: Copyright 2022 Google Inc.
- GNU Unifont: Copyright © 1998-2026 Roman Czyborra, Paul Hardy, Qianqian
  Fang, Andrew Miller, Johnnie Weaver, David Corbett, Ælla Chiana Moskopp,
  Rebecca Bettencourt, Ho-Seok Ee, et al. It is also available under the
  GNU GPL, version 2 or later, with the GNU Font Embedding Exception.

Noto is a trademark of Google Inc.
