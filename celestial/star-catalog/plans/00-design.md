# 00, The star catalog images

Written on 2026-12-22. The images build, and none is published yet.

`astrophotography-operator`'s [plan
12](../../../astrophotography-operator/plans/completed/12-the-sky-and-the-solver-come-from-celestial.md)
decided that `celestial-solver`'s catalog is a data-only image that the
solver's pod mounts as an image volume. This document records how the
images are built.

## An image for each size

Plan 12 sketched the sizes as tags. They are images here:
`star-catalog-small`, `star-catalog-standard`, and `star-catalog-full`.
A pinned component publishes one tag, `<version>-<revision>`, for each
of its images, and `ci/` finds a published image, its recipe, its
signature, its scan, and its layer cache by the image's name. Tags for
sizes would need a second kind of tag in all of that code. With three
images, nothing in `ci/` changes for the sizes, `:latest` keeps its
meaning, and a `Solver` still names one reference.

The version is `gaia_dr4.20261209`: the Gaia release, and the UTC date
when upstream uploaded the newest of the files. Upstream gives the
files no version of their own. A bump of the solver's crates doesn't
move it. The label `sh.liken.upstream.catalog-format` has the version
in the file's header, which decides whether a release of
`celestial-catalog` can read the file.

## Where the build gets the files

BuildKit fetches each file from Greg Aker's folder on Dropbox with
`ADD --checksum`. Upstream publishes no digest, so each digest is of
what Dropbox served on 2026-12-22.

The download happens once for each new file. BuildKit finds a layer by
the file's checksum in the build cache on ghcr.io, which the images job
writes and the publish job reads. So a new revision with the same files
does not ask Dropbox for anything. That makes our own registry the
second source, with no code for it. If the cache is gone and Dropbox
is too, the published image still has the file, and a Dockerfile can
copy it from there by digest.

BuildKit does not resume a transfer that breaks. It fails the build,
and a person runs the job again. On 2026-12-22, the 6.2 GB file came in
one transfer that did not break, in 700 seconds. BuildKit fetched
`small` itself in 136 seconds.

### Set aside: cutting the smaller sizes from the largest

Upstream sorts the stars of each cell by magnitude, and keeps the first
ones. So the smaller files are contained in the largest. On 2026-12-22,
a short program on `celestial-catalog` 0.5.0 cut `full` to order
6 with 100 stars for each cell, and to order 8 with 50, with equal
magnitudes in order of source ID. Both results had the SHA-256 of
upstream's own `small` and `standard` files, and two runs gave the same
bytes. A cut of `small` from `standard` differs from upstream's file,
because 50 stars for each small cell leaves out a few of the 100
brightest of some large cells.

The build does not cut, because each image builds on a CI runner of its
own. Each would download 6.2 GB to make a file that upstream serves in
276 MB or 2.2 GB, and the component would contain a Rust program that
gives the same bytes. The result matters in two other ways. It
shows that the three files that we pinned come from one build. And if
upstream's folder loses the smaller files, `full` is enough to make
them again.

### Set aside: a push by hand to a registry

`library-operator` keeps its model weights in an OCI artifact that a
person pushes with a script. It would work here, but a person would
have to upload 8.7 GB, and the layer cache does the same work.

## The layer

The catalog is one gzip layer, which is what buildx writes when nothing
says otherwise. Star positions compress badly. BuildKit 0.35.2 wrote
these layers on 2026-12-22:

| Catalog | File | gzip layer |
|---|---|---|
| `small` | 276 MB | 236 MB |
| `standard` | 2,188 MB | 1,881 MB |
| `full` | 6,235 MB | 5,361 MB |

The alternatives are zstd and no compression. Containerd and image
volumes take layers in either form. BuildKit's zstd layer of `small`
was 244 MB, larger than the gzip one. In a separate test of the
command-line tools on the same file, zstd unpacked in 0.7 seconds and
gzip in 3.0. The saving comes once for each node and catalog, and the
bake file has no setting for the compression of one image, so the
images keep the default.

A build of `small` with a changed notice wrote the same digest for the
catalog's layer and new digests for the two layers after it.

ghcr.io [documents](https://docs.github.com/en/packages/working-with-a-github-packages-registry/working-with-the-container-registry)
a limit of 10 GB for each layer and a timeout of 10 minutes for an
upload. `full` is under the first limit. To meet the second, a runner
has to upload its layer at 9 MB a second or more.

## The license

ESA distributes the data under CC BY-NC 3.0 IGO. The publish wrote no
license on a pinned image, because the images of Debian packages have
many. `ci/` has an optional `license` for each image, which the publish
writes to `org.opencontainers.image.licenses`. The labels of every other
image stay as they were, so the recipe format did not change.

`data/NOTICE` has the credit lines from ESA's [terms and
conditions](https://www.cosmos.esa.int/web/esdc/terms-and-conditions),
the acknowledgement from the [documentation of Gaia
DR4](https://gea.esac.esa.int/archive/documentation/GDR4/Miscellaneous/sec_credit_and_citation_instructions/),
and what upstream changed. `data/LICENSE` is the text from the [SPDX
license list](https://spdx.org/licenses/CC-BY-NC-3.0-IGO.html),
because Creative Commons publishes the text only as a web page.

## Proof

- `smoke/star-catalog.sh` checks each image's file against its digest,
  the modes, the notice, and the SBOM record. CI runs it before a
  publish.
- On 2026-12-22, all three images built. A container that ran as user
  65534 mounted `small` and `standard` with `docker run --mount
  type=image`, and read `/catalog.bin` with upstream's SHA-256.
- syft finished the SBOM of `full` in 3 seconds. Trivy scanned
  `standard` in 68 seconds, and found no package in it.
- A pod on a real cluster has not mounted a layer of gigabytes yet.
  Plan 12 has that drill.
