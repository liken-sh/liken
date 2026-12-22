---
title: Solvers
weight: 20
---

# Solvers

A slew leaves the telescope near a target, not exactly on it. To center
the target, the operator takes a short frame, plate-solves it to find
where the telescope points, syncs the mount to that position, and
slews again, until the error is within the target's
`spec.centering.tolerance`. A `Solver` is the plate solver that a
target selects in `spec.centering.solver`.
[Imaging](/docs/concepts/imaging/#centering) describes each round of
centering, [Set up a solver](/docs/guides/set-up-a-solver/) gives the
steps, and [`Solver`](/docs/reference/solvers/) lists every field.

```yaml
apiVersion: astrophotography.liken.sh/v1alpha1
kind: Solver
metadata:
  name: lab
  namespace: observatory
spec:
  catalog:
    image: ghcr.io/liken-sh/star-catalog-standard:gaia_dr4.20261209-1
```

## Why a solve is split in two

A star catalog can take gigabytes, and a single frame from a camera can
be tens of megabytes on the machine at the pier. A solve has two steps.
Finding the stars reads the whole frame and gives a short list of star
positions. Solving reads only that list, and the catalog.

[`plate-solver`](https://github.com/liken-sh/liken/tree/main/celestial/plate-solver)
does both steps. It is a small server around `celestial-solver`, Greg
Aker's plate solver. The operator runs it as a sidecar in two kinds of
pod, beside the operator's own program, which serves the pod's HTTP API:

* A worker for each reservation, next to the reservation's outbox. Its
  `Deployment` and `Service` are named `<reservation>-astrophotography`,
  in the reservation's namespace. It mounts the outbox claim at
  `/outbox`, and `plate-solver` reads each centering frame there and
  finds its stars. A `local-path` outbox is bound to the pier machine,
  so the worker runs on the camera's node and the frames never cross the
  network.
* A solver for each `Solver`, which has the catalog. Its `Deployment` and
  `Service` are named `<solver>-solver`, in the `Solver`'s namespace. It
  solves one star list at a time, so concurrent requests queue.

The operator copies each star list from the worker to the solver, so
only the list crosses the network between nodes, and the worker and the
solver never connect to each other. Both serve plain HTTP on port
`8080`, and only the operator connects to them. If you write a
`NetworkPolicy` for the namespace, allow the operator's pod in
`liken-system` to reach port `8080` of the pods with the labels
`astrophotography.liken.sh/solver` and
`astrophotography.liken.sh/worker`.

A worker runs while its reservation's phase is `Activating` or
`Ready` and the reservation's session has an outbox. The operator
deletes the worker when the reservation ends, fails, or gets another
holder. When the worker's pod cannot start, such as when the outbox
claim's access mode is `ReadWriteOncePod` or the node can't pull the
image of `plate-solver`, the reservation gets the `Warning`
`AstrophotographyWorkerPending` with the reason. The operator doesn't
slew to a target until the worker answers.

## The catalog

`spec.catalog.image` names an image that has a star catalog and no
program. The solver's pod mounts it as an [image
volume](https://kubernetes.io/docs/tasks/configure-pod-container/image-volumes/).
The kubelet pulls it once for each node, and removes it when the node
needs the space and no pod uses it, as it does with any other image. So a
night needs no network access once the node has it.

There is no default. The catalogs that we publish have data of ESA's
Gaia mission, whose license, [CC BY-NC 3.0
IGO](https://creativecommons.org/licenses/by-nc/3.0/igo/), doesn't allow
commercial use, so the choice is yours. [Set up a
solver](/docs/guides/set-up-a-solver/#choose-a-catalog) helps you choose
one for your field of view, or build your own.

A catalog never changes while a pod runs. When you name another image,
the operator replaces the pod. When the pod is ready, the operator asks
it for the release of Gaia, the number of stars, and the limit of their
magnitude, and writes them to `status.catalog`.

## The search

The operator tells the solver where the frame should point, how far from
there it can be, the range of plate scales of the optical train, and
when the frame was exposed. The solver needs the time because the stars
move a little over the years.

A search goes outward from the expected position, so a wide radius takes
longer only when the frame is far away or can't be solved. The solver
gives up a search after 60 seconds, and every other telescope's solve
waits behind it.

`spec.search.radii` lists the search radius of each attempt, in degrees,
and defaults to `[2, 5]`. When a frame doesn't solve within one radius,
the operator tries the next one, which starts again from the expected
position. When a search ran out of time, the operator doesn't try a wider
one, because it would run out of time in the same place. When the frame
has no stars, the operator doesn't ask the solver. The solver doesn't
search the whole sky.

## A solution that can't be right

The operator syncs the mount to the solved position, so a wrong solution
would point every later slew at the wrong place. The solver takes no
match of fewer than 15 stars. The operator then checks each solution
again. The center must be within the radius that it asked for, and the
plate scale within 10% of that of the camera and the `OpticalTube`.
Anything else counts as a frame that didn't solve.

## The condition

`Ready` is `True` with the reason `Loaded` when the solver's pod is
ready and has its catalog open. Its message describes the catalog.
Otherwise `Ready` is `False` with one of these reasons:

| Reason | What it means |
|---|---|
| `NoCatalog` | The `Solver` has no `spec.catalog`, because an earlier version of the operator accepted it without one. |
| `CatalogPullFailed` | The node can't pull the image of the catalog. |
| `CatalogNotMounted` | The API server or the container runtime can't mount an image as a volume. |
| `CatalogNotOpened` | The image has no file `/catalog.bin`, or the file isn't a catalog. |
| `PodNotReady` | The pod doesn't exist yet, is starting or pulling the catalog, or can't start for another reason. The message has the reason when the pod's status has one. A kubelet that can't mount an image as a volume says so only in the `Event` `FailedMount` of the pod. |

Each change of the reason posts one `Event` on the `Solver`. The `Event`
is a `Warning` for every fault that lasts until something changes. It is
`Normal` for a pod that is still starting.
