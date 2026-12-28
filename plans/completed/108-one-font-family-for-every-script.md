# 108, One font family for every script

Proposed and built on 2026-12-28.

## The problem

A screen draws an empty box, called tofu, for a character that no font
in its image has. The brand's font, Source Sans 3, covers the Latin,
Greek, and Cyrillic scripts. A Japanese tagline on a film's page drew as
22 boxes.

Three faults add up to that:

- The images of the media browser and of the studio's screen have no
  other font.
- The images of the idle screen, the display, and the player add Droid
  Sans Fallback, which has Chinese and Japanese and no Korean. It has
  almost nothing of any other script.
- The text shaper of our toolkit, cosmic-text, falls back only to a face
  of the same style as the text. No fallback font has an italic, so
  italic text in another script is boxes even where the font is
  installed. Semibold text finds a fallback face, but not the one that
  the shaper names for the script.

## The design

**Noto Sans is the brand's font.** It replaces Source Sans 3 in
`brand/fonts/`, in the same three faces: regular, italic, and semibold.
`liken-iced` embeds them, as it did before. The subtitles, the on-screen
text of `mpv`, and the test patterns use it too. The maintainer chose it
from drawings of both. At one font size, Noto Sans is about 14% wider
than Source Sans 3 and its lowercase letters are about 10% taller. Its
line box is taller too: the bounding height that libass scales by is
1.519 of the em, and Source Sans 3 has 1.326. The font sizes did not
change, and the layouts made room for the wider text. The estimates of
the width of text and the line boxes come from `liken-iced`.

**A new pinned component, `fonts`, has every other script.** Its image
has only files, as `trust` does, and each image that draws text copies
it. It has:

- the regular face of Noto Sans for each script that has one, and of
  another Noto family for a script that has no sans, such as Tibetan,
  from the monthly release of the Noto project. Debian's package is from
  2020, and its Noto Sans has another line box. The family `Noto Sans`
  itself is not in the image, because `brand/fonts/` has it.
- Noto Sans CJK, for Chinese, Japanese, and Korean.
- Noto Color Emoji.
- GNU Unifont, a bitmap font that covers nearly every script, as the
  last resort.

Droid Sans Fallback goes away.

**`liken-iced` decides the order of the fallback.** Its `font::load`
gives the shaper our own list: for each script, the Noto family of that
script, then Noto Sans CJK, then the other Noto families, and Unifont
after all of them. The order of the font files cannot promise that, so
the list names every family, and the shaper's own search of the
installed fonts is off. It also offers each fallback face for italic
and semibold text. That text draws upright and regular, which is the
convention for most of these scripts. Every program that draws with
`liken-iced` gets this with no change of its own.

**Han characters draw in their Japanese form.** Chinese and Japanese
share code points for characters that they draw differently, and one
line of text does not say which it is. The shaper's default is the
Chinese form for kanji beside the Japanese form for kana, which is wrong
for every Japanese line. Korean has its own script, so it is not
affected. A Chinese title is readable in the Japanese form.

**The player's image states the same order to fontconfig**, because
libass asks fontconfig for a fallback font. `mpv` draws an emoji from an
outline font, in one color. A video file can attach fonts of its own,
and those still win over ours.

**The player's image has changed copies of 39 fonts.** libass scales each
fallback font by its own line box, so a script with a tall one drew small
beside Latin: at 0.80 of the size in Devanagari, and at 0.54 in Tibetan,
which is too small to read from a couch. libass has no option for it. The
image build writes the line box of Noto Sans into those fonts, and changes
nothing else in them. A script that stacks its letters gets a box that is
0.28 of the font size deeper, because its lines touched in the box of Noto
Sans, and it draws at 0.84. Arabic also has a second font with a short line
box, Noto Sans Arabic UI, which the player uses.

**`people-operator` draws initials from the same files.** It draws the
picture of a person who has none, in Go, from the first letters of the
name. Its image copies `fonts` too, and the operator reads the file of
the one script that a name needs. The operator draws an old picture of
initials again once, because the drawing changed.

**The websites use it too.** liken.sh, the manuals, the release
channel, and the devlog had the reader's system font. Now `liken.css`
declares Noto Sans as a web font, in five small files made from the
variable fonts of the same Noto release. The browser downloads a file
only for a page that uses its characters, so an English page takes the
Latin files alone, and a file of arrows if it has one. Code keeps the
browser's monospace font.

- Each site serves its own copy at `/brand/fonts/`. The release channel
  must render when liken.sh is down, so it cannot use the site's copy.
- The name of a file has a part of its digest. A coverage report on the
  channel never changes, so a new font must not take an old one's name.
- All the text of the sites is in a Noto font. A test in every manual
  fails on a character that no file has. It reads the Markdown, so it
  needs no browser and no font.
- A page does not preload the font, and has no substitute font with
  adjusted sizes. A preload made the first text later on a slow
  connection. A substitute made the page move less when the font
  arrived, but it needs measurements for one font of each operating
  system, and the movement was already small.

`brand/theme.md` describes the files and how to change them.

## What stays open

- An emoji does not fade with the text around it, and rotated text draws
  none, because the renderer of the toolkit draws color glyphs on a path
  of their own.
- A screen could take the form of a Han character from the original
  language of the title.
- No font here has every Han character. Unicode has about 103,000, and
  these fonts have about a third of them. The rest are rare or
  historical.

## What was set aside

- **Noto as a fallback behind Source Sans 3.** It is a smaller change.
  The maintainer preferred one family.
- **IBM Plex Sans.** It has too few scripts.
- **Unifont alone.** It covers the most scripts for its size, but it is
  a bitmap font and draws rough letters on a TV.
- **The fallback fonts inside each binary.** Each program would hold its
  own copy of about 60 MB in memory and on disk.

## How it is proved

- Tests of `liken-iced` shape text in three faces against small subsets
  of the fonts, which are in the tree: no glyph is missing, the Han form
  is Japanese, and Unifont draws only what no other font has.
- A `make` target shapes a sample of every script in the real `fonts`
  image and fails on a missing glyph.
- Captures of each screen before and after, and a subtitle in several
  scripts drawn by the player's image.
