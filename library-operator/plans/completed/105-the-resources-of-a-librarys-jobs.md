# 105, The resources of a Library's Jobs

Proposed and built on 2026-12-06. No drill on a cluster has run.

## The problem

Every memory request, memory limit, and Go soft limit of every
container that a Library's Jobs run is a constant of the operator's
build. So a person can do nothing about the two ends of the range.

On a one-gigabyte machine the `appearances` and `titles` workers do
not fit at all: their limit is `1536Mi`, and the kernel kills a worker
that reaches it. The only control a person has is to leave the fact
off. On a workstation, the `4Gi` fit of the end-titles model stops
fitting when a library grows past what it was measured on, and nothing
can give it more room.

In the other direction, the requests say nothing about the use. Almost
every container asks for `32Mi` while its limit runs from `64Mi` to
`4Gi`, so the scheduler packs a node with pods whose real use is
several times their request, and the kernel does the limiting. A
Library's Job is one pod of twelve containers, and the scheduler
places it by the sum of their requests, which is a number no person
can see or change.

## The design

A Library gains `spec.containers`: one named field per container that
its own Jobs run, each holding that container's `requests.cpu`,
`requests.memory`, and `limits.memory`.

The names are the containers' names in the pod. The twelve of the
Library's Job are `scan`, `probe`, `arrival`, `identity`, `nfo`,
`art`, `trailer`, `marks`, `contributors`, `trailer-files`, `close`,
and `catalog`. The cleanup Job of a deleted Library adds `cleanup`,
and the five heavy Jobs add `trickplay`, `appearances`, `titles`,
`titles-fit`, and `titles-place`.

A field a person leaves out keeps the build's number, so a Library
that names nothing builds the pods it builds today. The numbers live
in the operator's table and not in the CRD's defaults, because they
are measurements: a Library that overrides nothing should take a
better number when the operator is bumped, and a default written into
the object at creation would freeze the old one.

There is no `limits.cpu`. A CPU limit only throttles a decode, and no
container has one today.

The soft limit of a Go container follows its memory limit. `scan` and
`close` set `GOMEMLIMIT` by hand today, 32Mi under their limits, so
the operator derives it: 32Mi under the container's limit, and left
unset when the limit is too small to leave that room, because a soft
limit below the headroom would only make the collector work harder
than the limit allows.

The CRD refuses a memory request above its memory limit, with one rule
on each container. Kubernetes would refuse the pod instead, and a
Library would then fail every Job it starts with the reason buried in
the Job's events.

## Alternatives set aside

- **A `LimitRange` in the namespace.** It is the object Kubernetes
  gives a cluster owner for this, and it sets one default per
  namespace, for the containers that name none. It would replace
  eighteen measured numbers with one, and a namespace with none
  changes nothing.
- **`resources` inside each worker's block, and a map for the Job's
  containers.** Two conventions for one thing, and a person has to
  learn which block holds which.
- **A top-level block for each container, as `spec.probe.resources`.**
  Eleven blocks that hold one field, and `spec.catalog` reads as the
  namespace's `Catalog` resource.
- **A request derived from the limit.** The request is what the
  scheduler places the pod by, and a derived one would stop a pod of
  twelve containers from landing on a small node at all.
- **A free-form map keyed by container name.** A name the operator
  does not run would be accepted and do nothing.

## How the work is proved

Unit tests prove that a Library that names nothing builds today's
pods, that an override reaches each family of Job, that the soft limit
follows a lowered limit and is absent below it, that the CRD's names
and the operator's table agree in both directions, and that the CRD
refuses a request above its limit.

No drill has run on a cluster. A change reaches the next Job the
operator starts, because a running Job keeps its pod template. The
drill is to apply a Library with one container lowered and read the
pod of its next Job.

Status on 2026-12-06: an adversarial review of the first build found
three faults in the design as proposed, and the build changed for them.
The CRD's rule compared only the numbers a person names, so a request
of `1Gi` on `nfo`, whose limit stays the build's `64Mi`, was accepted
and the pod was then refused at admission — the failure the rule exists
to prevent. Each rule now compares the effective pair, with the build's
numbers as literals in the rule, and a second rule refuses text that is
not a Kubernetes quantity. The claim in "Alternatives set aside" that
the struct refuses a misspelled container name is wrong: the API server
prunes a field it does not know, and `kubectl` warns about it, but
nothing refuses it. And `status.podRequests` now reports the request of
the pod of the Library's newest Job, because the overrides alone did not
tell a person what the scheduler would place.

What this leaves open. A heavy worker whose pod is unschedulable or
refused writes no condition and no `Event`, because the fault the
operator reports covers only the Jobs that read the catalog
(`libraryjobfault.go`), so the worker's gap grows with nothing to see.
The maintainer set this aside on 2026-12-06: the pod that cannot start
stays `Pending` and the Job that could not create it keeps the
`FailedCreate` event, so a person who looks finds both, and the
scanning guide already says to read a worker's pods by its worker
label.
The soft limit follows the memory limit for `scan` and `close` alone,
as it did by hand before; the other Go containers take none, and no
measurement yet says what giving them one would do. The containers of
the Catalog's own copies, of the progress store, of a screen, and of the
Jellyfin pod are still constants of the build, and a person who wants to
lower one of those has no field for it.
