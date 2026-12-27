# Working on htdemucs

`htdemucs` is a pinned component whose image contains data and no
program. `README.md` says what it is for and describes `model.json`.

## Where the weights came from

A person who has only the image must be able to tell where the weights
came from. `data/NOTICE` says it in words, `pin.toml` becomes the SBOM
record, and `[package.upstream]` in `package.toml` becomes the image's
labels. Change the three together. `smoke/htdemucs.sh` checks that the
notice names the digest of the file in the image, and the URL and digest
of the published file.

The SBOM record names the published file, so its digest is not the one
of the file in the image. The notice connects the two.

State what Meta, the converter, and the dataset's page say, with a link
to each. Give no opinion on what the statements allow.

## The folded model

The build folds the published file in a stage of its own and checks the
result's digest, so nothing of that stage is in the image but the model.
The digest depends on the published file and on ONNX Runtime. A bump of
either, or of the `python` image, can change it. `latest.sh --bump`
folds again and writes the new digest.

The folded model is the first layer, on `scratch`, with its time of
change set to 1970. The layer then has the same digest in each revision,
and a node downloads the model again only when it changed. Keep every
other file in a later layer.

`image-sbom` builds on the `golang` image, so a bump of Go or a change
to `toolchains/manifest` needs a new revision of this component.

## Consumers

A program reads `model.json` from the image. A change to its fields, to
the order of the parts, or to the name of a file breaks the programs
that mount the image, so change them with their readers.
