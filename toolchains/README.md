# toolchains

`toolchains` contains the pins and the pin library that every build in
the repository shares. An outside image is one that this repository
does not build. Each outside image that a build starts from or runs is
pinned once, here. So when you bump an image such as `golang` or
`debian`, one commit changes it for every Dockerfile, script, and
workflow that uses it.

`toolchains` also contains the shell functions that each `fetch.sh`
and `latest.sh` uses to download a pinned file, report a pin, or
update one. It includes the Go module that reads pin manifests. For
component-specific downloads, look for `VERSION`, `fetch.sh`, and
`pin.toml` in the component's directory.

Each component whose Dockerfile uses an image from `images.toml`
depends on `toolchains`. So a change to `images.toml` counts as a
change to each of those components. `ci` writes each image reference
into the bake targets. `ci pins` fails when a file uses an image from
the table at a different tag. The program that writes an OS
release's SBOM and the build for any image that ships a pinned file
both read the pin manifests through `manifest/`.

## The parts

- **`images.toml`** pins each outside image. The `[build]` table
  lists the images that a build starts from, copies from, or runs as a
  tool, each with a tag and a digest. The `[run]` table lists the
  images that a manifest, a guide, a skill, or a test names by tag.
  The comments in the file give the reasons.
- **`pin.sh`** is the shell library that every `fetch.sh` and
  `latest.sh` sources. The comment at the top of the file lists its
  steps and how a script sources it.
- **`latest.sh`** compares each image in `images.toml`, the Go and Rust
  toolchains, and the Go modules and Rust crates of every `go.mod` and
  `Cargo.toml` with their upstreams, and reports the result.
- **`cargo-auditable/`** pins cargo-auditable. Every Rust image build
  runs it, so that the binary records the crates it links.
- **`manifest/`** is the Go module that reads a `pin.toml` and returns
  each entry as a CycloneDX component. Its command `image-sbom` writes
  that record into an image, and syft reads it.

Use the `pins` skill when adding a pin or a download. Root plan 83
explains why we track the latest upstream release.

MIT. See [LICENSE](LICENSE).
