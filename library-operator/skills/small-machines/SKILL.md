---
name: small-machines
description: "The memory each library-operator pod takes on a one-gigabyte screen machine, and the `spec.containers` fields that set the CPU and memory of a `Library`'s `Job`s and of its workers. Those fields reach no screen pod, `Catalog` copy, progress store, or Jellyfin pod. Use when a screen pod is evicted or killed for memory, when a container of a `Job` fails on memory, or when sizing a small node."
---

This skill is the guide at https://liken.sh/library/docs/guides/small-machines/, emitted for agents. Before the first command that reaches a cluster, run `kubectl config current-context` and confirm that it names the cluster the person means. A `liken` command that takes a deployment directory reaches that directory's cluster, whatever the context is.

# Running on a small machine

A screen runs on the machine that holds its display, and on a `liken`
cluster that is often a box with one gigabyte of memory. This guide
gives the numbers the operator's pods take, and the settings that
change them.

The settings change the `Job`s of a `Library` only. `spec.containers`
sets the CPU and memory of the containers of those `Job`s, and of the
workers that run beside them. No field sets the memory of a screen pod,
a `Catalog` copy, the progress store, or the Jellyfin pod. So a screen
that the kernel ended for memory has nothing to raise there, and [what
a screen machine runs](#what-a-screen-machine-runs) gives what to do
instead.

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

The browser also keeps an index of [what is said in each
video](https://liken.sh/library/docs/guides/browser/#searching-for-a-line). On a workstation, the
same walk through the home page, two searches, and a film's page peaked
at 200 MiB in a browser with no such index, at 217 to 223 MiB with an
index of 8,000 subtitle files, and at 228 MiB while the browser built
that index. The index's file is on the screen's catalog claim, and takes
about 170 MB there for those files. It [gives way to the
catalog](https://liken.sh/library/docs/guides/browser/#searching-for-a-line) on a claim that
fills.

The browser keeps 96 decoded posters and three decoded backdrops in
memory, sized from the window. Every piece of art it scales goes to a
disk cache on the screen's art claim, sized by
`spec.screens.artCache.size` with 2Gi as the default. A screen in a
namespace with no single `Catalog` keeps that cache on an `emptyDir`
capped at `640Mi`, with a 512 MiB budget inside it.

None of those numbers is a field except the art cache's size,
`spec.screens.artCache.size` on the `Catalog`. The `emptyDir` cap is a
constant of the operator's build. A screen's agent is not
`spec.containers.catalog`: that field sets the agent of the `Job`s of
a `Library`. The rest of this guide is about those `Job`s and their
workers.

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
        size: 4Gi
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
| `catalog`, the agent of every `Job` | `64Mi` | `1Gi` | `10m` |
| `scan`, in a walk | `32Mi` | `128Mi` | `10m` |
| `probe` | `32Mi` | `512Mi` | `10m` |
| `art` | `32Mi` | `256Mi` | `10m` |
| `trailer-files`, when `spec.trailers.enabled` is on | `32Mi` | `256Mi` | `10m` |
| `arrival` | `32Mi` | `64Mi` | `10m` |
| `identity` | `32Mi` | `64Mi` | `10m` |
| `nfo` | `32Mi` | `64Mi` | `10m` |
| `trailer` | `32Mi` | `64Mi` | `10m` |
| `marks` | `32Mi` | `64Mi` | `10m` |
| `color`, for a library of movies, unless `spec.color.enabled` is off | `32Mi` | `128Mi` | `10m` |
| `dialogue`, unless `spec.dialogue.enabled` is off | `32Mi` | `128Mi` | `10m` |
| `contributors` | `32Mi` | `64Mi` | `10m` |
| `close`, at the end of every `Job` | `32Mi` | `64Mi` | `10m` |

A walk of a `Library` of movies whose sources serve every phase runs
thirteen containers beside the agent, so the pod requests about `480Mi`.
A `Job` that fills gaps runs only the phases with work, and requests
less.

The catalog claim of a `Job` is per node, so the pod runs on the node
that the claim bound to. A request raised past that node's free memory
leaves the `Job` `Pending` on it, and `Ready` reports `JobNotStarted`
with the scheduler's `Unschedulable` reason.

The requests are small because the containers idle between walks. A
request is what the scheduler places the pod by, and a limit is the
ceiling the kernel kills the container at. The CRD refuses a memory
request above the container's memory limit, counting the operator's own
number where you name only one side, and it refuses text that is not a
Kubernetes quantity.

The `close` container writes a walk's webhook document to the phases
volume one title at a time, and one episode at a time within a series,
and posts the file. So a walk that adds hundreds of titles fits in its
limit. The `cleanup` container, which sweeps the rows of a deleted
`Library`, is a field too, and it has the numbers of `close`.

The probe limit is wide because `ffmpeg` and `ffprobe` hold a decoded
stream. To measure a video's active area, the probe runs `ffmpeg` once
for each of 8 sampled frames, one run at a time, and each run decodes
one frame on one thread. The decoder of one frame of a 3840x2160 HEVC
video allocates its reference frames, so the probe's limit leaves room
for a 4K frame beside the probe itself. Plan 102 in
`library-operator/plans/completed/` records the measurement. The art
limit is wide because the art container holds an image while it writes
it. The `scan` limit is wide because the walk reads eight title folders
at once and holds each whole, so eight long series set its peak. A walk
of a dozen synthetic series of 3,000 episodes each peaked at `87Mi`.

`scan` and `close` set `GOMEMLIMIT` to `32Mi` under their memory limit,
so the Go runtime collects its garbage before the kernel's limit:
`96MiB` at the default limit of `128Mi` of `scan`, and `32MiB` at the
default limit of `64Mi` of `close`. The soft limit follows the limit
you set, and the operator leaves it unset when the limit is below
`64Mi`, because the soft limit would be smaller than the `32Mi` of
headroom. No other container sets `GOMEMLIMIT`, and `cleanup` sets none,
although it has the numbers of `close`.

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

## The worker pods

A worker is a pod of its own, with one container and no agent, and it
runs beside the `Library`'s `Job`, so a node that takes both holds the
sum of the two. The workers of one `Library` can run at the same time.
A worker with `parallelism` above 1 runs that many such pods, and two
of them can share a node, so a node can hold the limit more than once.
The workers' containers are fields of `spec.containers` too:

| Container | Memory request | Memory limit | CPU request |
|---|---|---|---|
| `trickplay`, when `spec.trickplay.enabled` is on | `32Mi` | `768Mi` | `500m` |
| `appearances`, when `spec.appearances.enabled` is on | `32Mi` | `1536Mi` | `1` |
| `titles`, when `spec.titles.enabled` is on | `32Mi` | `1536Mi` | `1` |
| `titles-fit`, only while `spec.titles.enabled` is on | `32Mi` | `4Gi` | `1` |
| `titles-place`, only while `spec.titles.enabled` is on | `32Mi` | `1Gi` | `1` |

`titles-fit` and `titles-place` are the two `Job`s of the end-titles
model.

The trickplay limit is wide because each decoder thread of `ffmpeg`
holds frames. The worker decodes on four threads whatever the node has,
and a 4K HEVC file peaked at 696 MiB, which includes the page cache. The appearances limit is wide because
the largest measured run held 740 MB in the tool and `ffmpeg` together,
for a 4K file decoded in software. The titles worker has the same limit
and request as the appearances worker.

The peak memory of a whole `Job` on a one-gigabyte machine is not
measured yet.

## Change the numbers of a container

A request near what a container really uses keeps its pod on a node
with room for it. The kubelet also ranks a pod for eviction by its
usage over its request, so a request that matches the use is what
keeps the pod.

A `Library`'s `Job` cannot be in the Guaranteed QoS class, because no
container has a CPU limit. Setting a container's memory request equal
to its memory limit still helps: the scheduler reserves the memory the
container uses, and the kubelet weighs a request that is real.

Lower a worker's limit when the machine is small. The appearances and
titles workers default to `1536Mi`, which is more than a one-gigabyte
machine holds:

    spec:
      containers:
        appearances:
          requests:
            memory: 768Mi
          limits:
            memory: 768Mi
        titles:
          requests:
            memory: 768Mi
          limits:
            memory: 768Mi

`768Mi` is just above the `740 MB` the largest measured appearances run
held, so the request covers the work and the node keeps no more than
that. A limit below what the decode needs ends the container in the
middle of the work, and the `Job` fails.

A workstation with room to spare gives a worker more. Set a higher
limit on `titles-fit` after a run outgrew the build's `4Gi`, and ask
for a second core for a `titles` worker that keeps one busy beside its
decode:

    spec:
      containers:
        titles-fit:
          limits:
            memory: 6Gi
        titles:
          requests:
            cpu: "2"

A CPU request is the share of the node's cores that the container is
given while the node is busy, because no container has a CPU limit. So
a higher CPU request on a worker gives it a larger share of a busy
node's cores.

A change reaches the next `Job` the operator starts. A `Job` that runs
keeps the pod template it was created with, so to apply a change to a
walk or a phase that runs now, delete the `Job`: the next pass creates
the `Job` that is due from the `Library` as it is now, as [a Job that
does not start or that
fails](https://liken.sh/library/docs/guides/scanning/#a-job-that-does-not-start-or-that-fails)
describes for a repair. A worker that runs keeps its old numbers until
its whole list finishes. To apply a change to one that runs now, turn
its fact's `enabled` field off and back on: the operator deletes the
worker's `Job` and its pods, the videos it did not reach stay in the
gap, and the next `Job` of the `Library` lists them for a new worker
with your numbers.

The status reports the request of the pod of the newest `Job`, summed
over its containers:

    kubectl -n media get library movies -o jsonpath='{.status.podRequests.cpu}{" "}{.status.podRequests.memory}{"\n"}'

`status.podRequests.cpu` and `status.podRequests.memory` follow the
`Job` that started last. A `Job` that fills gaps runs fewer containers
than a walk, so its number is smaller.

The other settings that fit a small machine:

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

A `Catalog` copy, the progress store, and the Jellyfin pod take the
numbers of the operator's build, and `spec.containers` does not reach
them.
