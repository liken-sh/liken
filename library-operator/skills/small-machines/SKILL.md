---
name: small-machines
description: "The memory each library-operator pod takes on a one-gigabyte screen machine, and the `spec.containers` fields that lower it. Use when a screen pod is evicted or killed for memory, when a `Job` of a `Library` fails on memory, or when sizing a small node."
---

This skill is the guide at https://liken.sh/library/docs/guides/small-machines/, emitted for agents. Before the first command that reaches a cluster, run `kubectl config current-context` and confirm that it names the cluster the person means. A `liken` command that takes a deployment directory reaches that directory's cluster, whatever the context is.

# Running on a small machine

A screen runs on the machine that holds its display, and on a `liken`
cluster that is often a box with one gigabyte of memory. This guide
gives the numbers the operator's pods take, and the settings that
change them.

## What a screen machine runs

A screen pod is two containers. The catalog agent holds the namespace's
catalog and requests `64Mi` of memory with a `512Mi` limit. The limit is
wide for the agent's first sync, when its peers send changes faster than
it applies them and it holds the ones that wait. The agent's
configuration holds that queue to 1,000 changesets, about 100 MB, and
the image limits how much freed memory glibc keeps. A first sync of a
synthetic catalog of 600,000 rows peaked at 338 MiB with both limits,
and at 1,029 MiB with neither. The agent settles below its peak once
the sync completes. The browser has no limit of its own.

Measured on a one-gigabyte box, after the screen's catalog synced,
the browser rested at 216 MiB, most of it the page-size backdrops in
its cache. On a workstation, a walk through a wall with focus resting
at every step peaked at 186 MiB and rested at 153 MiB. Two things in
the browser hold those numbers down:

* It pins glibc's `mmap` and trim thresholds at 128 KiB, so a
  page-size decode comes from `mmap` and returns to the kernel when
  freed. Without the pin, decode buffers dirtied the allocator's
  arenas, and the browser held up to 300 MiB it never released.
* It decodes one page-size image at a time. Four at once dirtied four
  arenas on a one-gigabyte box.

The browser keeps 96 decoded posters and three decoded backdrops in
memory, sized from the window. Every piece of art it scales goes to a
disk cache on the screen's art claim, sized by
`spec.screens.artCache.size` with 2Gi as the default. A screen in a
namespace with no single `Catalog` keeps that cache on an `emptyDir`
capped at `640Mi`, with a 512 MiB budget inside it.

## Give the screens a claim

The largest measured cost on a small box is a screen restart on an
`emptyDir`, where the agent syncs the whole catalog again every time.
A `Catalog` in the namespace gives every screen a claim, and the sync
happens once:

| Screen restart | On an `emptyDir` | On a claim |
|---|---|---|
| Time to the full catalog | 157 s | 0 to 1 s |
| Agent memory after | 211 MiB | 11 MiB |

    apiVersion: library.liken.sh/v1alpha1
    kind: Catalog
    metadata:
      name: media
      namespace: media
    spec:
      storage:
        size: 2Gi
      screens:
        storageClassName: local-path

## The containers of a Job

A `Library` runs one `Job` at a time, and every container of that `Job`
is a regular container that runs at the same time as the others, beside
one catalog agent. The containers share one pod, so Kubernetes places
the pod by the sum of their requests.

Each container is a field of `spec.containers`, named after the
container. A field holds the container's `requests.cpu`,
`requests.memory`, and `limits.memory`, and a field you leave out keeps
the number the operator's build uses, so a `Library` that names no
container builds the pod below. There is no `limits.cpu`, because a CPU
limit only throttles a decode.

| Container | Memory request | Memory limit | CPU request |
|---|---|---|---|
| `catalog` | `64Mi` | `1Gi` | `10m` |
| `scan`, in a walk | `32Mi` | `128Mi` | `10m` |
| `probe` | `32Mi` | `512Mi` | `10m` |
| `art` | `32Mi` | `256Mi` | `10m` |
| `trailer-files`, when enabled | `32Mi` | `256Mi` | `10m` |
| `arrival` | `32Mi` | `64Mi` | `10m` |
| `identity` | `32Mi` | `64Mi` | `10m` |
| `nfo` | `32Mi` | `64Mi` | `10m` |
| `trailer` | `32Mi` | `64Mi` | `10m` |
| `marks` | `32Mi` | `64Mi` | `10m` |
| `contributors` | `32Mi` | `64Mi` | `10m` |
| `close` | `32Mi` | `64Mi` | `10m` |

A walk of a `Library` whose sources serve every phase runs eleven
containers beside the agent, so the pod requests about `416Mi`. A `Job`
that fills gaps runs only the phases with work, and requests less.

The requests are small because the containers idle between walks. A
request is what the scheduler places the pod by, and a limit is the
ceiling the kernel kills the container at. Raise a request to what a
walk really uses, and the scheduler keeps that much memory for the pod,
so a node that runs several libraries is not overpacked. A change
reaches the next `Job` the operator starts, because a `Job` that is
already running keeps its pod template. The CRD refuses a memory
request above the memory limit of the same container.

The `close` container writes a walk's webhook document to the phases
volume one title at a time, and one episode at a time within a series,
and posts the file. So a walk that adds hundreds of titles fits in its
limit. The `cleanup` container, which sweeps the rows of a deleted
`Library`, has the numbers of `close`.

## The worker pods

A worker is a pod of its own, with one container and no agent, and it
runs beside the `Library`'s `Job`, so a node that takes both holds the
sum of the two. The workers of one `Library` can run at the same time.
A worker with `parallelism` above 1 runs that many such pods, and two
of them can share a node, so a node can hold the limit more than once.
The workers' containers are fields of `spec.containers` too:

| Container | Memory request | Memory limit | CPU request |
|---|---|---|---|
| `trickplay`, when enabled | `32Mi` | `768Mi` | `500m` |
| `appearances`, when enabled | `32Mi` | `1536Mi` | `1` |
| `titles`, when enabled | `32Mi` | `1536Mi` | `1` |
| `titles-fit` | `32Mi` | `4Gi` | `1` |
| `titles-place` | `32Mi` | `1Gi` | `1` |

`titles-fit` and `titles-place` are the two `Job`s of the end-titles
model.

The trickplay limit is wide because `ffmpeg` starts one decoder thread
for each core of the node, and a 4K file decoded on a node with many
cores needs more than `512Mi`. The appearances limit is wide because
the largest measured run held 740 MB in the tool and `ffmpeg` together,
for a 4K file decoded in software. The titles worker has the same limit
and request as the appearances worker.

The probe limit is wide because `ffmpeg` and `ffprobe` hold a decoded
stream. To measure a video's active area, the probe runs `ffmpeg` once
for each of 8 sampled frames, one run at a time, and each run decodes
one frame on one thread. The decoder of one frame of a 3840x2160 HEVC
video allocates its reference frames, so the probe's limit leaves room
for a 4K frame beside the probe itself. Plan 102 in
`library-operator/plans/completed/` records the measurement. The art limit is wide because the art container holds an
image while it writes it. The `scan` limit is wide because the walk reads
eight title folders at once and holds each whole, so eight long series
set its peak. A walk of a dozen synthetic series of 3,000 episodes each
peaked at `87Mi`. The `scan` container sets `GOMEMLIMIT` to `96MiB`,
`32Mi` under its limit, so the Go runtime collects its garbage before
the kernel's limit. The soft limit follows the memory limit you set:
`scan` and `close` keep it `32Mi` under their limit, and the operator
leaves it unset when the limit is too small to leave that room.

The `catalog` container of a `Job` has a higher limit than the agent of
a screen. The catalog claim of a `Job` is on the node, so the first
`Job` of a `Library` on each node syncs the whole namespace onto an
empty claim. Without the queue limit above, a first sync on a larger
catalog exceeded `1Gi`, and the `Job` failed when the kernel killed its
agent. The request stays at `64Mi`, because the scheduler places
the pod by its request. A `Job` tolerates no taint, so it does not run
on a screen machine that carries the `media.liken.sh/player` taint.

Every pod that runs an agent, except a screen pod, has a termination
grace period of 90 seconds, three times the default. An agent at rest
tells its peers that it leaves, waits until each peer confirms, for at
most five seconds, and exits. An agent that applies a backlog of buffered
changes, most often on a restart in the middle of a first sync, keeps
applying for up to 60 seconds before it exits, and the 90 seconds
cover that wait and the pod's other containers.

The peak memory of a whole `Job` on a one-gigabyte machine is not
measured yet.

## What to turn down

* **Lower a worker's limit.** `spec.containers` sets the limit of each
  worker, and the appearances and titles workers default to `1536Mi`,
  which is more than a one-gigabyte machine holds. When a container
  passes its limit, the kernel ends that container, and the rest of the
  node keeps its memory:

        spec:
          containers:
            appearances:
              limits:
                memory: 768Mi
            titles:
              limits:
                memory: 768Mi

  A limit below what the decode needs ends the container in the middle
  of the work, and the `Job` fails.
* **Leave `spec.appearances.enabled` off** when the machine cannot hold
  the work at all. The first pass decodes every frame of every feature,
  and its limit of `1536Mi` is more than a one-gigabyte machine holds.
* **Leave `spec.titles.enabled` off** when the machine cannot hold the
  work at all. Its worker has the same limit of `1536Mi`.
* **Leave `spec.trickplay.enabled` off**, its default. The first pass
  reads every video end to end, hours of CPU on any library. Where it
  is on, `spec.trickplay.gpuResourceClaimTemplate` moves the decode
  onto the GPU.
* **Walk less often.** `spec.scan.schedule` defaults to once an hour.
  A webhook covers imports between walks:

        spec:
          scan:
            schedule: "0 */6 * * *"

* **Skip what is not media.** `spec.ignore` keeps the walk out of
  recycle bins and staging directories:

        spec:
          ignore:
            - "@eaDir"
            - ".recycle"

* **Refresh one fact at a time.** Each name in `spec.refresh` reopens
  every title for that fact, and a `Job` fills it before the next.

The numbers of a screen pod are not fields. The `emptyDir` cache's
`640Mi` cap is a constant of the operator's build. The art claim's size
is a field, `spec.screens.artCache.size`.
