# star-catalog

A plate solver finds where a telescope points by matching the stars in
a frame with a catalog of known stars. These images contain that
catalog for
[`celestial-solver`](https://github.com/gaker/celestial), Greg Aker's
plate solver. Each image contains one catalog file, its license, and
no program. A Kubernetes pod mounts it as a volume.

The stars come from two missions of the European Space Agency (ESA):
Gaia, in Data Release 4, and Hipparcos for some of the brightest
stars. Greg Aker built the catalog files from them, and these images
contain his files unchanged.

**The data is not for commercial use.** Read [the
license](#the-license) before you choose an image.

## Choose a size

| Image | Download | Unpacked | For |
|---|---|---|---|
| `star-catalog-small` | 236 MB | 276 MB | Fields 1° across or more |
| `star-catalog-standard` | 1.9 GB | 2.2 GB | Fields 20′ across or more |
| `star-catalog-full` | 5.4 GB | 6.2 GB | Fields narrower than 20′, and crowded fields along the Milky Way |

A node needs space for both columns together, because containerd keeps
the compressed layer beside the unpacked one. `standard` takes 4.1 GB of
a node's image space.

If you aren't sure, choose `standard`. We tested the three on 18 survey
plates, each 20′ across. `small` solved none of them, and `standard`
and `full` solved 14 each. Upstream recommends `full` for narrower
fields and for crowded ones, which our test didn't cover well.

To find the width of your field in arcminutes, multiply the width of
the sensor in millimeters by 3438 and divide by the focal length in
millimeters. A sensor 23.5 mm wide on a telescope of 1000 mm sees a
field 81′ across, which is more than 1°, so `small` is enough.

Upstream's page [Get a Catalog
File](https://github.com/gaker/celestial/blob/main/book/src/catalog/get-a-catalog.md#choose-a-size)
shows how faint the stars of each size are.

## Mount it in a pod

The catalog is `/catalog.bin` in every size, and every user can read
it. To change the size, change only the image's reference:

```yaml
apiVersion: v1
kind: Pod
metadata:
  name: solver
spec:
  containers:
    - name: solver
      image: registry.example.org/my-solver:1.0
      args: ["--catalog", "/catalog/catalog.bin"]
      volumeMounts:
        - name: catalog
          mountPath: /catalog
          readOnly: true
  volumes:
    - name: catalog
      image:
        reference: ghcr.io/liken-sh/star-catalog-standard:gaia_dr4.20261209-1
        pullPolicy: IfNotPresent
```

This needs a cluster that supports [image
volumes](https://kubernetes.io/docs/tasks/configure-pod-container/image-volumes/),
which are stable since Kubernetes 1.36.
The kubelet pulls the image once for each node, and the pod waits in
`ContainerCreating` until the pull finishes. The images are built for
`linux/amd64`.

The tag names the Gaia release, the date when upstream uploaded the
files, and the revision of the image. A published tag never changes.
To pin the exact bytes, add the digest that the next section prints:
`...:gaia_dr4.20261209-1@sha256:...`.

## Verify an image

CI signs each image with [cosign](https://docs.sigstore.dev/), with
the identity of this component's workflow. Resolve the tag to a
digest, and check the signature of that digest:

```sh
image=ghcr.io/liken-sh/star-catalog-standard
digest="$(docker buildx imagetools inspect "$image:gaia_dr4.20261209-1" --format '{{ .Manifest.Digest }}')"
cosign verify "$image@$digest" \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com \
  --certificate-identity-regexp '^https://github\.com/liken-sh/liken/\.github/workflows/component-star-catalog\.yaml@refs/(heads/main|tags/[0-9]{4}\.[0-9]{2}\.[0-9]{2}-[0-9]{3})$'
```

To check the catalog itself, compare its SHA-256 with the `sha256` in
[`pin.toml`](pin.toml):

```sh
id="$(docker create "$image@$digest" /none)"
docker cp "$id:/catalog.bin" - | tar -xO | sha256sum
docker rm "$id"
```

Upstream publishes no digest of its files. The ones in `pin.toml` are
of the files that Dropbox served on 2026-12-22.

## The license

ESA distributes the data under [CC BY-NC 3.0
IGO](https://creativecommons.org/licenses/by-nc/3.0/igo/), and the
catalogs are under the same license. You can use them, change them,
and pass them on if you give credit and your use isn't commercial. The
license is separate from the MIT license of the build files in this
directory, and from the license of any solver that reads the catalog.

If your use brings a financial gain, directly or not, ESA's [terms and
conditions](https://www.cosmos.esa.int/web/esdc/terms-and-conditions)
require you to ask ESA for permission first. The liken project can't
give you that permission.

Keep these lines with every copy of the catalog:

```text
Credit: ESA, Gaia DPAC
Credit: ESA
```

Each image has the text of the license at `/LICENSE`. `/NOTICE` has
the credit, the acknowledgement that ESA asks for in published work,
and a description of how the data was changed.

## Build a catalog yourself

You don't need our images, or Greg Aker's files. His `forge` program
builds a catalog from ESA's own files. By his figures, that downloads
609 GB and needs about 680 GB of disk. These commands build the
standard size:

```sh
cargo install celestial-catalog --version 0.5.0 --features cli
forge download-gaia --output gaia/GaiaSource
forge download-gaia --table dr3-neighbourhood --output gaia/Dr3Neighbourhood
forge ingest-gaia --path gaia/GaiaSource --output work --mag-limit 18.5
forge ingest-hipparcos --workdir hip --dr3-neighbourhood gaia/Dr3Neighbourhood \
  --output work --mag-limit 7.5
forge merge --workdir work
forge build-index --workdir work --output catalog.bin --healpix-order 8 --max-per-cell 50
```

For the small size, use `--healpix-order 6 --max-per-cell 100`. For
the full size, use `--healpix-order 8 --max-per-cell 200`. Upstream's
page [Build a Catalog with
forge](https://github.com/gaker/celestial/blob/main/book/src/catalog/forge.md)
explains each step.

To make an image of your file, copy `LICENSE` and `NOTICE` from
[`data/`](data/) beside it, and change the notice to say what you
built. Then build this Dockerfile and push the image to your own
registry:

```dockerfile
FROM scratch
COPY --chmod=444 catalog.bin LICENSE NOTICE /
```

## How the images are built

[`plans/00-design.md`](plans/00-design.md) explains where the build
gets the files, and why each size is an image of its own.
`latest.sh` reports whether upstream has published newer files.

The build files are MIT. See [LICENSE](LICENSE). The data in the
images is CC BY-NC 3.0 IGO.
