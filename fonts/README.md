# fonts

`fonts` is the set of fonts that lets an image of `liken` draw text in
any script. A screen draws an empty box for a character that no font in
its image has. With these fonts, the title of a film in Thai, Tamil, or
Japanese draws as its own letters.

`fonts` publishes the image `ghcr.io/liken-sh/fonts`, which has only
files:

- `/usr/share/fonts/noto/` has one font of the
  [Noto](https://fonts.google.com/noto) project for each script: the
  Noto Sans of the script, or its Noto Serif when it has no sans, such
  as Tibetan. It also has the Noto fonts for symbols and for
  mathematics, Noto Sans CJK for Chinese, Japanese, and Korean, and
  Noto Color Emoji, in the build that has a bitmap of each emoji.
  Arabic has a second font, Noto Sans Arabic UI. Its letters are the
  same, in a shorter line box. The player of `media-operator` draws
  subtitles from it, because it sizes a font by its line box.
- `/usr/share/fonts/unifont/` has
  [GNU Unifont](https://unifoundry.com/unifont/), a bitmap font that
  covers nearly every script. Its letters are rough on a large screen,
  so it is the last resort.
- `/usr/share/doc/fonts/copyright` has the copyright notices and the
  license of the fonts.
- `/usr/share/doc/liken/fonts.cdx.json` is a CycloneDX record of the
  fonts. syft copies it into the SBOM of each image that copies the
  fonts.

Noto Sans itself, for the Latin, Greek, and Cyrillic scripts, is not in
the image. It is the font of the brand, and [`brand/`](../brand/) has
it. `fonts` also does not choose which font draws a character. The
program that draws the text does that.

## Copy the fonts into an image

List `fonts` in the `[depends]` of the component's `package.toml`, and
copy the image in the first line after the last `FROM`:

```dockerfile
FROM vulkan
COPY --link --from=fonts / /
```

A node downloads the layer of the fonts once for all of these images. It
unpacks the layer once for each different base under it. So images on
one base share one copy of the fonts on the disk, but only when each of
them copies the fonts before it adds anything else.

## Get the fonts on a workstation

`make -C fonts` downloads the same files into `fonts/dist/noto/` and
`fonts/dist/unifont/`, which git ignores. It checks each one against its
digest in `pin.toml`, and a second run downloads only what changed.

## Update the fonts

`pin.toml` has the URL and the digest of each font. `latest.sh --bump`
moves all of them to the newest releases. Its comments say which
families the image leaves out and why, and how the bump verifies the
signature of Unifont. `smoke/fonts.sh` checks a built image, and reads
a sample of each script against the characters that the fonts have.

`fonts` is a pinned component. Its version is the date of the Noto
release as `YYYYMMDD`, and its labels `sh.liken.upstream.*` name the
release of each project. Root plan
[108](../plans/completed/108-one-font-family-for-every-script.md) gives
the reasons for the choice of fonts.

MIT. See [LICENSE](LICENSE). The fonts are under the SIL Open Font
License 1.1, as `copyright` says.
