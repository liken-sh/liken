# 00, The model's image

Written on 2026-12-27. The image builds, and none is published yet.

[`recording-operator` plan
08](../../recording-operator/plans/completed/08-play-along.md) splits a song into
parts while it plays. The model that does it is an image with only
files, which the splitter's pod mounts as an image volume, like the
star catalogs of `celestial/`. It is a component of its own, apart from
all code, so that a new version of a program leaves the weights alone,
and so that another model can take its place.

`model.json` tells a program the sample rate, the window, the order of
the parts, and their keys. So another model needs no change in the
programs that read it.

## Where the build gets the file

BuildKit fetches the ONNX file from StemSplitio's repository on Hugging
Face with `ADD --checksum`, by the URL of a commit, and ONNX Runtime
from PyPI in the same way.

The model is `htdemucs_6s` because it is the one of the Demucs models
with guitar and piano parts. Demucs's README says that its piano part
does not work well.

## The build folds the model

The published file has 11,654 `Constant` nodes. On 2026-12-27, OpenVINO
took 338 s to load it on one thread of a laptop that had a load of about
55, and 5 s to load a copy that ONNX Runtime 1.32.0 folded at
`ORT_ENABLE_BASIC`. OpenVINO's outputs from the two agreed to 128 dB on
one window of noise. A splitter would be `loading` for minutes after
each restart, so the image ships the folded copy.

The same day, two folds in separate containers, one of them on 2
processors, gave the same bytes. So the build pins the digest of the
result and stops when it differs. Both folds ran on one processor model.

### Set aside: folding in the splitter

Each splitter would need ONNX Runtime, or would pay for the fold at each
start.

## Where the file came from

The weights are another project's work that another party converted, so
the image says where they came from, without the repository: `/NOTICE`,
the SBOM record, and the labels `sh.liken.upstream.*`. CI adds the SLSA
provenance of the build and the cosign signature, as for every image.

The SBOM record has no supplier or author, because `toolchains/manifest`
reads no such field from a `pin.toml`. Adding one changes the recipe of
every pinned component that builds from that directory.

## Proof

`smoke/htdemucs.sh` checks the files of the image, their modes, the
model's digest against `/NOTICE`, the published file against `pin.toml`, and the SBOM
record. CI runs it before a publish. A pod on a real cluster
mounted the image on 2026-12-27, and the model loaded in 8 seconds. Plan 08 of
`recording-operator` has that test.
