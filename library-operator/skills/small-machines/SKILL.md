---
name: small-machines
description: "The memory each library-operator pod takes on a one-gigabyte screen machine, and the `spec.containers` fields that set the CPU and memory of a `Library`'s `Job`s and of its workers. Those fields reach no screen pod, reporter, recorder, or Jellyfin pod. Use when a screen pod is evicted or killed for memory, when a container of a `Job` fails on memory, or when sizing a small node."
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
the reporter, the recorder, or the Jellyfin pod. So a screen
that the kernel ended for memory has nothing to raise there, and [what
a screen machine runs](#what-a-screen-machine-runs) gives what to do
instead.

## What a screen machine runs

A screen machine runs the screen pod, with the browser as its one
container, and the pod of `sqlite-operator` that runs on every node. The
agent in that pod keeps the machine's copies of the catalog and the watch
history up to date. It serves every pod of the machine.

The browser has no memory limit. SQLite runs inside it, and reads the
copies from the disk. It keeps 96 decoded posters and three
page-size pictures in memory, sized from the window, and it decodes one
page-size picture at a time. The index of
[what is said in each video](https://liken.sh/library/docs/guides/browser/#searching-for-a-line) is
on disk.

Every piece of art that the browser scales goes to a cache on the screen's
art claim. `spec.screens.artCache.size` of the `Catalog` is the size of the
claim, `3Gi` by default, and the browser
[keeps a part of it free](https://liken.sh/library/docs/guides/catalog/#screens) for the index. A
screen in a namespace with no single `Catalog` has no copy of the catalog,
draws an empty library, and keeps the cache on an `emptyDir`.

A new machine needs more work once, when its copies fill. After that, a
screen that restarts reads the copies that are there.

What to do when the machine has too little memory:

* **Keep other pods away from it.** Put the taint
  `media.liken.sh/player` on the machine. A `Job` of a `Library` tolerates
  no taint, so it does not run there.
* **Do not make it a durable node.** Leave it out of
  [`spec.storage.nodeSelector`](https://liken.sh/library/docs/guides/catalog/#choose-the-nodes), so
  it has no keepers, and neither the reporter nor the recorder.

## The containers of a Job

A `Library` runs one `Job` at a time, and every container of that `Job`
is a regular container that runs at the same time as the others. The
containers share one pod, so Kubernetes places
the pod by the sum of their requests.

Each container is a field of `spec.containers`, named after the
container. A field holds the container's `requests.cpu`,
`requests.memory`, and `limits.memory`, and a field you leave out keeps
the number the operator's build uses, so a `Library` that names no
container builds the pod below. There is no `limits.cpu`, because a CPU
limit only throttles a decode.

| Container | Memory request | Memory limit | CPU request |
|---|---|---|---|
| `scan`, in a walk | `96Mi` | `256Mi` | `10m` |
| `probe` | `48Mi` | `640Mi` | `10m` |
| `art` | `48Mi` | `384Mi` | `10m` |
| `trailer-files`, when `spec.trailers.enabled` is on | `48Mi` | `384Mi` | `10m` |
| `arrival` | `48Mi` | `192Mi` | `10m` |
| `identity` | `48Mi` | `192Mi` | `10m` |
| `nfo` | `48Mi` | `192Mi` | `10m` |
| `trailer` | `48Mi` | `192Mi` | `10m` |
| `marks` | `48Mi` | `192Mi` | `10m` |
| `color`, for a library of movies, unless `spec.color.enabled` is off | `48Mi` | `256Mi` | `10m` |
| `dialogue`, unless `spec.dialogue.enabled` is off | `48Mi` | `256Mi` | `10m` |
| `contributors` | `48Mi` | `192Mi` | `10m` |
| `close`, at the end of every `Job` | `48Mi` | `192Mi` | `10m` |

A walk of a `Library` of movies whose sources serve every phase runs
thirteen containers, so the pod requests `672Mi`. A `Job` that fills gaps
runs only the phases with work, and requests less.

SQLite runs inside each container that uses the catalog, and its memory
counts for that container.

A pod whose requests are larger than the free memory of every node stays
`Pending`, and `Ready` reports `JobNotStarted` with the scheduler's
`Unschedulable` reason.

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
at once and holds each whole, so eight long series set its peak.

`scan` and `close` set `GOMEMLIMIT` to `64Mi` under their memory limit,
so the Go runtime collects its garbage before the kernel's limit:
`192MiB` at the default limit of `256Mi` of `scan`, and `128MiB` at the
default limit of `192Mi` of `close`. The soft limit follows the limit
you set, and the operator leaves it unset when the limit is below
`128Mi`, because the soft limit would be smaller than the `64Mi` of
headroom. No other container sets `GOMEMLIMIT`, and `cleanup` sets none,
although it has the numbers of `close`.

## The worker pods

A worker is a pod of its own, with one container, and it runs beside the
`Library`'s `Job`, so a node that takes both holds the sum of the two.
The workers of one `Library` can run at the same time. A worker with `parallelism` above 1 runs that many such pods, and two
of them can share a node, so a node can hold the limit more than once.
The workers' containers are fields of `spec.containers` too:

| Container | Memory request | Memory limit | CPU request |
|---|---|---|---|
| `trickplay`, when `spec.trickplay.enabled` is on | `32Mi` | `768Mi` | `500m` |
| `appearances`, when `spec.appearances.enabled` is on | `32Mi` | `1536Mi` | `1` |
| `titles`, when `spec.titles.enabled` is on | `32Mi` | `1536Mi` | `1` |
| `titles-fit`, only while `spec.titles.enabled` is on | `32Mi` | `4Gi` | `1` |
| `titles-place`, only while `spec.titles.enabled` is on | `48Mi` | `1152Mi` | `1` |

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

The reporter, the recorder, and the Jellyfin pod take the
numbers of the operator's build, and `spec.containers` does not reach
them.
