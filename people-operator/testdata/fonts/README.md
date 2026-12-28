# Fonts for the tests of the initials

This directory has the layout of `/usr/share/fonts` in the image of the
[`fonts`](../../../fonts/) component, and each file has the name that it
has there. Each one is a subset of that font, with only the letters that
the tests draw.

| File | Letters | From |
| --- | --- | --- |
| `noto/NotoSansCJK-Regular.ttc` | `骨佐藤김수`, in the Japanese face and then the Simplified Chinese one | [Noto Sans CJK](https://github.com/notofonts/noto-cjk) 2.004, faces 0 and 2 |
| `noto/NotoSansArabic-Regular.ttf` | `لمن` | [Noto](https://github.com/notofonts/notofonts.github.io), monthly release 2026.12.01 |
| `noto/NotoSansArabicUI-Regular.ttf` | `لمن` | the same release |
| `noto/NotoSansGrantha-Regular.ttf` | `ப` | the same release |
| `noto/NotoSansTamil-Regular.ttf` | `ப` | the same release |
| `noto/NotoColorEmoji.ttf` | `😀🎬` | [Noto Emoji](https://github.com/googlefonts/noto-emoji) 2.057 |
| `unifont/unifont.otf` | `م骨ⴰ` | [GNU Unifont](https://unifoundry.com/unifont/) 18.0.02 |

The letters overlap on purpose. A test needs two fonts with the same
letter to show which one draws it.

To make a file again, or to add a letter, use `pyftsubset` from
`fonttools`. `make -C fonts` downloads the whole fonts to `fonts/dist`:

```sh
pyftsubset NotoSansArabic-Regular.ttf --text='لمن' \
    --name-IDs='*' --layout-features='' --no-hinting \
    --output-file=NotoSansArabic-Regular.ttf
```

For the collection, make a subset of each face with `--font-number=0` and
`--font-number=2`, and put both in the `fonts` list of a `TTCollection`
of `fontTools.ttLib`.

## License

These subsets are modified versions of fonts under the SIL Open Font
License, Version 1.1. Its text is in
[`brand/fonts/LICENSE.md`](../../../brand/fonts/LICENSE.md).

- Noto Sans CJK: © 2014-2021 Adobe (http://www.adobe.com/).
- Noto Sans Arabic, Noto Sans Arabic UI, Noto Sans Grantha, and Noto Sans
  Tamil: Copyright 2022 The Noto Project Authors.
- Noto Color Emoji: Copyright 2022 Google Inc.
- GNU Unifont: Copyright © 1998-2026 Roman Czyborra, Paul Hardy, Qianqian
  Fang, Andrew Miller, Johnnie Weaver, David Corbett, Ælla Chiana Moskopp,
  Rebecca Bettencourt, Ho-Seok Ee, et al. It is also available under the
  GNU GPL, version 2 or later, with the GNU Font Embedding Exception.

Noto is a trademark of Google Inc.
