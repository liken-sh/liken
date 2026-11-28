---
name: small-machines
description: "The memory each library-operator pod takes on a one-gigabyte screen machine, and the settings that lower it. Use when a screen pod is evicted or killed for memory, or when sizing a small node."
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

## The worker pods

A `Library` runs one `Job` at a time, and every container of that `Job`
is a regular container that runs at the same time as the others, beside
one catalog agent. Kubernetes schedules the pod on the sum of their
requests:

| Container | Memory request | Memory limit | CPU request |
|---|---|---|---|
| the catalog agent | `64Mi` | `1Gi` | `10m` |
| `scan`, in a walk | `32Mi` | `128Mi` | `10m` |
| `probe` | `32Mi` | `512Mi` | `10m` |
| `art` | `32Mi` | `256Mi` | `10m` |
| `trailer-files`, when enabled | `32Mi` | `256Mi` | `10m` |
| every other phase, and `close` | `32Mi` | `64Mi` | `10m` |

A walk of a `Library` whose sources serve every phase runs eleven
containers beside the agent, so the pod requests about `416Mi`. A `Job`
that fills gaps runs only the phases with work, and requests less.

The `close` container writes a walk's webhook document to the phases
volume one title at a time, and one episode at a time within a series,
and posts the file. So a walk that adds hundreds of titles fits in its
limit.

The trickplay worker, when enabled, is a pod of its own with one
container and no agent. It requests `32Mi` of memory and `500m` of CPU,
and its limit is `768Mi`, because `ffmpeg` starts one decoder thread for
each core of the node, and a 4K file decoded on a node with many cores
needs more than `512Mi`. It runs beside the `Library`'s `Job`, so a
node that takes both holds the sum of the two. The appearances worker
is a pod of the same kind. It requests `32Mi` of memory and one core
of CPU, and its limit is `1536Mi`, because the largest measured run held
740 MB in the tool and `ffmpeg` together, for a 4K file decoded in
software. The titles worker is a pod of the same kind too, with a
limit of `1536Mi` and a request of one core of CPU. The workers of
one `Library` can run at the same time.
A worker with `parallelism` above 1 runs that many such pods, and two
of them can share a node, so a node can hold the limit more than once.

The probe and trickplay limits are wide because `ffmpeg` and `ffprobe`
hold a decoded stream. To measure a video's active area, the probe runs
`ffmpeg` once for each of 8 sampled frames, one run at a time, and each
run decodes one frame on one thread. The decoder of one frame of a
3840x2160 HEVC video allocates its reference frames, so the probe's
limit leaves room for a 4K frame beside the probe itself. Plan 102 in
`library-operator/plans/completed/` records the measurement. The art limit is wide because the art container holds an
image while it writes it. The `scan` limit is wide because the walk reads
eight title folders at once and holds each whole, so eight long series
set its peak. A walk of a dozen synthetic series of 3,000 episodes each
peaked at `87Mi`. The `scan` container sets `GOMEMLIMIT` to `96MiB`, so
the Go runtime collects its garbage before the kernel's limit.

The agent of a `Job` has a higher limit than the agent of a screen.
The catalog claim of a `Job` is on the node, so the first `Job` of a
`Library` on each node syncs the whole namespace onto an empty claim.
Without the queue limit above, a first sync on a larger catalog
exceeded `1Gi`, and the `Job` failed when the kernel killed its agent.
The request stays at `64Mi`, because the scheduler places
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

* **Leave `spec.trickplay.enabled` off**, its default. The first pass
  reads every video end to end, hours of CPU on any library. Where it
  is on, `spec.trickplay.gpuResourceClaimTemplate` moves the decode
  onto the GPU.
* **Leave `spec.appearances.enabled` off**, its default. The first
  pass decodes every frame of every feature, and its limit of
  `1536Mi` is more than a one-gigabyte machine holds.
* **Leave `spec.titles.enabled` off**, its default. Its worker has
  the same limit of `1536Mi`.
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

The agent's `512Mi` limit, the `1Gi` limit of a `Job`'s agent, and the
`emptyDir` cache's `640Mi` cap are constants of the operator's build,
not fields. The art claim's size
is a field, `spec.screens.artCache.size`.
