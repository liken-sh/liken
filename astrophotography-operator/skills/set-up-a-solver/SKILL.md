---
name: set-up-a-solver
description: "Choose a star catalog image for a camera's field of view, read its license, declare a Solver, and check that it is Ready with its catalog. Move a Solver from astrometry.net's index files to a catalog. Use when a Target needs spec.centering, when a Solver is not Ready, when a frame does not solve, or after an upgrade that leaves a Solver with the reason NoCatalog."
---

This skill is the guide at https://liken.sh/astrophotography/docs/guides/set-up-a-solver/, emitted for agents. Before the first command that reaches a cluster, run `kubectl config current-context` and confirm that it names the cluster the person means. A `liken` command that takes a deployment directory reaches that directory's cluster, whatever the context is.

# Set up a solver

This guide gives your targets a plate solver. At the end, a `Solver` is
`Ready` with a star catalog, and a target can use it by setting
`spec.centering.solver` to its name. [Solvers](https://liken.sh/astrophotography/docs/concepts/solvers/)
explains how a solve works.

If your `Solver` has `spec.indexFiles`, start at [Move from index
files to a catalog](#move-from-index-files-to-a-catalog).

You need:

* `astrophotography-operator` installed, as
  [the install guide](https://liken.sh/astrophotography/docs/guides/install/) describes.
* A cluster that can mount an image as a volume. Kubernetes has had
  [image volumes](https://kubernetes.io/docs/tasks/configure-pod-container/image-volumes/)
  as a stable feature since version 1.36, and the container runtime has
  to support them too. `liken` does.
* A node with room for the catalog, which takes from 0.5 GB to 11.6 GB.
* The focal length of each optical tube that you image with, and the
  width of each camera's sensor.
* `kubectl` access to the namespace of your observatory. This guide
  uses `observatory`.

## Read the license of the catalog

A solver matches the stars of a frame against a catalog of known stars.
The catalogs that we publish have data of the European Space Agency's
Gaia mission, under the license [CC BY-NC 3.0
IGO](https://creativecommons.org/licenses/by-nc/3.0/igo/). It lets you
use the data and pass it on if you give credit and your use is not
commercial. If your use brings a financial gain, directly or not, [ask
ESA for permission](https://www.cosmos.esa.int/web/esdc/terms-and-conditions)
first. That is why no catalog is the default, and why you name one
yourself.

Keep these credit lines with every copy of the catalog:

```text
Credit: ESA, Gaia DPAC
Credit: ESA
```

Each image has the whole license in `/LICENSE`, and `/NOTICE` has the
acknowledgement that ESA asks for in published work. The license covers
the catalog. It doesn't cover the operator, which is MIT.

## Choose a catalog

Each catalog keeps the brightest stars of every part of the sky. A
larger one keeps more of them, so it solves a narrower field. To find
the width of your field in arcminutes, multiply the width of the sensor
in millimeters by 3438 and divide by the focal length in millimeters. A
sensor 23.5 mm wide on a tube of 1000 mm has a field of 81 arcminutes,
which is more than a degree.

| Image | Download | Space on the node | For a field |
|---|---|---|---|
| `ghcr.io/liken-sh/star-catalog-small` | 236 MB | 0.5 GB | 1 degree wide or more |
| `ghcr.io/liken-sh/star-catalog-standard` | 1.9 GB | 4.1 GB | 20 arcminutes wide or more |
| `ghcr.io/liken-sh/star-catalog-full` | 5.4 GB | 11.6 GB | narrower than 20 arcminutes, or crowded along the Milky Way |

The space on the node is about twice the download, because containerd
keeps the compressed layer beside the unpacked catalog.

Choose for the narrowest field of the telescopes that share the
`Solver`. If you aren't sure, choose `standard`. A field can be at most
about 27 degrees from corner to corner, so a solver can't center a
camera with a very wide lens.

## Build your own catalog

You don't need our images. The [README of
`star-catalog`](https://github.com/liken-sh/liken/blob/main/celestial/star-catalog/README.md#build-a-catalog-yourself)
has the commands that build a catalog from ESA's own files, and the
`Dockerfile` that makes an image of it. The solver needs one thing of an
image: the catalog is the file `/catalog.bin`, and every user can read
it. The license of the data is the same when you build it yourself.

## Declare the solver

```sh
kubectl apply -n observatory -f - <<'EOF'
apiVersion: astrophotography.liken.sh/v1alpha1
kind: Solver
metadata:
  name: lab
spec:
  catalog:
    image: ghcr.io/liken-sh/star-catalog-standard:gaia_dr4.20261209-1
EOF
kubectl wait -n observatory --for=condition=Ready solver/lab --timeout=30m
```

The operator creates the `Deployment` and the `Service` `lab-solver`.
The `Solver` turns `Ready` when the node has pulled the catalog, so do
this before the night. At 4.3 MB/s, the download of `standard` takes
about 7 minutes. The node
keeps the image, and a pod that starts there again doesn't pull it.

A `Solver`'s name is at most 56 characters, because its `Service` is
named `<name>-solver`.

## Check the solver

```sh
kubectl get solver -n observatory lab
```

```
NAME   READY   REASON   RELEASE   STARS      AGE
lab    True    Loaded   DR4       39321600   4m
```

`RELEASE` is the release of Gaia that the stars come from, and `STARS`
is the number of stars in the catalog. `-o wide` also shows the image,
and the faintest magnitude that the catalog can have.

To check a solve before the night, image a target of the [example
observatory](https://liken.sh/observatory/docs/guides/install/) with
`centering`. Its frame, 48 by 38 arcminutes, needs the catalog
`standard`. The solver's log has a line for each search:

```sh
kubectl logs -n observatory deployment/lab-solver -c solver
```

## Set how far a solve searches

The operator tells the solver where the frame should point, and how far
from there it can be. When a frame doesn't solve within the first radius
of `spec.search.radii`, the operator tries each next one. The radii are
in degrees, at most 20, and the default is `[2, 5]`.

A search goes outward from the expected position. So a wide radius takes
longer only when the frame is far away or can't be solved. The solver
gives up a search after 60 seconds, and the frames of other telescopes
wait until then. When your mount's slews end within a degree of the
target, a shorter list gives up sooner:

```yaml
spec:
  search:
    radii: [2]
```

There is no search of the whole sky. When a slew ends farther from the
target than the last radius, align the mount yourself.

## Move from index files to a catalog

Earlier versions of the operator solved frames with astrometry.net, and
a `Solver` named a claim of index files. This version has no use for
index files. A `Solver` from before keeps its place in the cluster, but
it is not `Ready`, with the reason `NoCatalog`, and its targets are
imaged without centering until you change it. Do these steps between two
nights:

1. Add the image of `plate-solver` to your `kustomization.yaml`, as
   [the install guide](https://liken.sh/astrophotography/docs/guides/install/#apply-the-manifests) shows.
   If you set the environment variable `ASTROPHOTOGRAPHY_WORKER_IMAGE`
   on the operator's `Deployment`, remove it.
2. Change the manifest of each `Solver`:

   | Before | Now |
   |---|---|
   | `spec.indexFiles` | Remove it. Set `spec.catalog.image` to the catalog that you [chose](#choose-a-catalog). |
   | `spec.search.blind` | Remove it. The last radius is the widest search. |
   | `spec.search.radii` | Set it to `[2, 5]`, the new default. The cluster stored the old default, `[5, 10]`, in your `Solver`, and keeps it until you set another. A radius over 20 stays valid in a `Solver` that has one, and counts as 20. |

3. Apply the new version of the operator, and right after it the
   manifest of each `Solver`. From the moment that the new CRD is in the
   cluster, `kubectl apply` refuses a manifest that still has the old
   fields.

   If you use Flux, change the manifests in the same commit as the
   version of the operator, or in the next one. With the new CRD, the API
   server refuses Flux's server-side apply of `spec.indexFiles`, because
   the schema doesn't declare the field. The `Kustomization` with the
   `Solver` then fails, and applies none of its changes until the
   manifest has only the new fields.
4. [Check the solver](#check-the-solver).
5. Delete the claim of the index files, if nothing else is in it. In the
   earlier version of this guide, its name was `astrometry-indexes`:

   ```sh
   kubectl delete pvc -n observatory astrometry-indexes
   ```

The columns `INDEXES` and the fields `status.indexes` and
`status.series` are gone too, so change a script that reads them to
`status.catalog`. The nodes delete the images
`astrophotography-operator-worker` and `astrometry` by themselves when
they need the space.

## When the solver is not Ready

`kubectl describe solver -n observatory lab` shows the condition and
the `Event` of each transition:

| Reason | What to do |
|---|---|
| `NoCatalog` | The `Solver` is from an earlier version of the operator. [Move it to a catalog](#move-from-index-files-to-a-catalog). |
| `CatalogPullFailed` | The node can't pull the image in `spec.catalog.image`. The message has the registry's answer. Check the name and the tag, the node's way to the registry, and the free space on the node. For a private registry, add an `imagePullSecrets` entry to the `ServiceAccount` `default` of the namespace, which the pod runs as. |
| `CatalogNotMounted` | The API server or the container runtime can't mount an image as a volume, and the message says which. Update Kubernetes to 1.36 or later, and the container runtime with it. On an older Kubernetes, turn on the feature gate `ImageVolume` for the API server and for the kubelet. |
| `CatalogNotOpened` | The file `/catalog.bin` is missing from the image, or isn't a catalog. If the image has the file, the API server can be too old to know image volumes: it then mounts an empty directory. |
| `PodNotReady` | The pod is starting, the node is still pulling the catalog, or the pod can't start. The message has the reason when the scheduler or the kubelet puts one in the pod's status. When it has none and the pod stays like this, read the `Event`s at the end of `kubectl describe pod -n observatory -l astrophotography.liken.sh/solver=lab`. The `Event` `FailedMount` for the volume `catalog` means that the kubelet can't mount an image as a volume: do as for `CatalogNotMounted`. |

While the `Solver` is not `Ready`, the operator images each target
that names it without centering, and each such reservation gets the
`Warning` `AstrophotographyNotCentered`.

## When a frame does not solve

A target whose centering frames don't solve gets `Imaging` `False` with
the reason `CenteringFailed`. The message says why:

| Message | What to do |
|---|---|
| `stars are too few to match`, or `the frame has no stars` | A solution needs 15 stars that match. The operator has already tried twice the exposure. Set a longer `spec.centering.exposure` in the target, and check the focus: a star far out of focus isn't found at all. Clouds do the same. |
| `no stars of the catalog within 5 degrees match` | The telescope points farther away, the catalog has too few stars for the field, or the focal length of the `OpticalTube` is wrong. A plate scale that is more than 10% off never matches. |
| `The solver ran out of time before it had searched everywhere` | This doesn't mean that the frame matches nothing. Give the solver's pod a faster node, or align the mount, so that the frame is nearer to the target. |
| `are too far to one side of the frame` | Something hides a part of the frame, such as a cloud, a tree, or the dome. |
