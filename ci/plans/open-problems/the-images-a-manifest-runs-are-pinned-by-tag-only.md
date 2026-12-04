# The images a manifest runs are pinned by tag only

Open problem, recorded on 2026-12-04. The survey of root plan 96
found it. It is not a post-quantum problem, so it is recorded here and
not in that plan.

The `[run]` table of `toolchains/images.toml` lists the upstream
images that a manifest, a guide, a skill, or a test names, such as
`eclipse-mosquitto:2.1.4-alpine` in `mqtt-operator/deploy/operator.yaml`.
Each entry has a tag and no digest. The check in `ci/` makes each file
use the table's tag, but a tag can move. So a cluster can pull an
image that no commit reviewed, which breaks the rule in `AGENTS.md`
that the digest of every download is in the repository. The other
tables of `images.toml` pin each image by tag and digest, as the
`syft` and `grype` entries show.

## Evidence

- Each entry under `[run]` in `toolchains/images.toml` has the form
  `name:tag`, with no `@sha256:`.
- `mqtt-operator/deploy/operator.yaml` names
  `eclipse-mosquitto:2.1.4-alpine` by tag only, in `MOSQUITTO_IMAGE`.

## What a fix has to decide

The question for the maintainer: should the manifests name these
images by digest too?

- **Tag and digest in the table and in every file that names one.**
  The check in `ci/` compares the whole reference. A reader of a guide
  sees the digest, and a bump changes each file.
- **Digest in the table only,** with the manifests rendered from it.
  The manifests and guides are hand-written today, so this needs a
  generator.
