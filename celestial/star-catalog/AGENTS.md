# Working on star-catalog

`star-catalog` is a pinned component whose images contain data and no
program. `README.md` says what each image is for.

## Two licenses

The build files are MIT, and the data is CC BY-NC 3.0 IGO. The
`license` of each `[[outputs.images]]` entry in `package.toml` is the
license of the data, and `ci publish` writes it to the image's
`org.opencontainers.image.licenses`. `LICENSE` in this directory is
for the build files. `data/LICENSE` and `data/NOTICE` go into the
images, so they describe the data.

The license requires the credit lines, the license's address, and a
statement of what was changed. `smoke/star-catalog.sh` checks the
first two. When upstream changes how it builds the files, check
"Changes to the data" in `data/NOTICE` against its documentation.

No image of `liken`'s software may contain a catalog, because the
software can be used commercially. A solver mounts the catalog from
its own image.

## The catalog's layer

The `ADD` of the catalog comes first in each stage, on `scratch`, and
copies nothing from this repository. The layer then has the same
digest in each revision, and a node downloads the catalog again only
when the catalog changed. Keep every other file in a later layer.

`image-sbom` builds on the `golang` image, so a bump of Go or a change
to `toolchains/manifest` needs a new revision of this component. The
new revision reuses the catalog's layer.

## Pins

A bump downloads all three files, 8.7 GB. The header of `latest.sh`
says what the version is made of. When upstream moves to a new Gaia
release, update the tag, the sizes, and the dates in `README.md`.

The three files agree with each other. Upstream cuts each one from the
same sorted list, so `small` and `standard` can be cut from `full`.
`plans/00-design.md` has the rule and the test. After a bump, a cut
that gives the other two digests shows that the three files come from
one build.
