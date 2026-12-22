# The recording-operator design

Proposed on 2026-12-21, and built on 2026-12-21. On that day a `liken`
cluster recorded short sessions from an XR18 connected by USB and archived
them to an NFS share. They had no gaps, every file in the archive had the
SHA-256 hash from `session.yaml`, and tones played in the room were on the
channels of the microphones that heard them. The drill under CPU load, the
drills that interrupt a session, and the one that disconnects the archive
haven't been run.

## The problem

You want to play for two hours and have every instrument on its own
track afterward, without watching a computer. A network share can
stall, a pod can die, and a machine can lose power. The audio
recorded before each of those has to survive it.

## The `Recording`

`Recording` is a namespaced kind in
`recording.liken.sh/v1alpha1`. One object is one session. It names a
[`Studio`](../../studio-operator/plans/00-design.md) in its own
namespace.

```yaml
apiVersion: recording.liken.sh/v1alpha1
kind: Recording
metadata:
  name: tuesday-practice
spec:
  studio: practice-room
  armed: true
  channels:
    include: [drums, vocal]
    exclude: [snare]
  outbox: { claimName: recording-outbox }
  archive: { claimName: recordings }
  timeZone: America/New_York
  markers:
    - { time: "2026-12-21T19:42:10Z", label: second chorus }
```

- **Channels.** An omitted `include` selects every named channel.
  Groups expand, duplicates collapse, and `exclude` applies last. A
  selection that leaves no channels is an error.
- **`armed`.** It defaults to true. Setting it to false ends the
  session, and the API server rejects setting it back to true. The
  other fields, except `markers`, can't change after creation.
- **Markers.** You can add one during or after the session. The
  archive converts each time to an offset into the audio.

The object stays after the session as its record, and nothing deletes it
on a timer. We considered a standing recorder that finds
sessions itself. It would need its own list of sessions inside one
object, and Kubernetes already keeps a list of objects. A later kind
can create a `Recording` when the mixer powers on, the way a `CronJob`
creates a `Job`.

## Arming

Before it creates a pod, the operator copies the selected tracks,
their `Source`, and their channel numbers into the status. Editing
the `Studio` doesn't change a session in progress.

One `ResourceClaim` requests the session's `Source`, with the class
and selector from the `Studio`'s status. The operator adds a second
selector for the `Source` that the `Studio` resolved, so the scheduler
can't pick another interface that has appeared since. If
the interface comes back under another name, as it does on another
machine, the session can't continue, and its status says to disarm
it and create a new one.

The operator creates the claim and the pod together. We first planned to
wait for the claim's device before creating the pod, but the scheduler
allocates a claim only for a pod that uses it. So the operator compares
the device with the `Source` when the pod is scheduled, and deletes a pod
that got another one.

A session records from one `Source` in this build. `audio-operator`
can deliver one PipeWire node to a container, and two interfaces have
separate clocks that drift apart. A selection that spans two `Source`s
is refused.

### Two sessions of one interface

An audio claim is exclusive by default, but that doesn't protect a
session. Kubernetes takes the device from a claim when no pod uses the
claim. While the operator replaces a recorder's pod, the claim of a
second `Recording` could get the interface, and the first session would
lose it halfway.

So the operator orders the `Recording`s of one `Source` by the time of
their snapshots, and by UID when two have the same time. A newer one gets
no claim and no pod until every older one has ended and its pod is gone.
The rule covers all namespaces, because a `Source` belongs to the
cluster. An armed `Recording` keeps an interface that is unplugged, and
the status of the one that waits names it and says to disarm it.

`audio-operator` can share a `Source` between claims, but only if its
owner sets `spec.sharedClaims`, and only with claims that ask for a
share. This operator's claim asks for the whole device. It can't see who
else has the device, so for a pod of somebody else it reports the
scheduler's own message.

The cluster's owner creates the `DeviceClass`, as `audio-operator`'s
[install guide](../../audio-operator/docs/content/docs/guides/install.md)
describes.

## The recorder

The recorder is a Rust program, a native PipeWire client. We
considered `pw-record` writing to a pipe. It doesn't report missed
buffers, and a disk that stalls for longer than the pipe can hold
would drop audio without a trace.

The client opens the whole `Source` with one stream and an
explicit map of unpositioned channels, so PipeWire doesn't remix it.
If a channel number exceeds the stream's channel count, it reports
`ChannelMissing` and keeps running. A program that refused to start
would only restart in a loop, with its reason lost in the restarts. It
refuses to move to another node when its
own goes away, because the default is to record some other input.

A `Source` can be muted, or its volume can scale the samples, and a
recorder can't tell either from a quiet room. The operator waits
to arm until the `Source` is unmuted at 100%, and it reports a
change during the session on the `Capturing` condition. A `Source` that
reports neither value is at unity, because nothing has changed it.

PipeWire's callback copies samples into a preallocated ring. It
doesn't allocate, lock, or touch the disk. A second thread writes
one mono 24-bit WAV file for each track to the outbox. PipeWire
delivers 32-bit floats, which represent every 24-bit sample exactly.

### Gaps

A gap can show up in three ways, and the recorder counts each one:

- The clock position jumps, or PipeWire marks a discontinuity.
- The clock's accumulated overrun time grows. The ALSA driver advances
  the position even when the card dropped samples, so the position
  alone would hide the loss. PipeWire estimates this length.
- Buffers stop arriving, as they do when the mixer powers off. The
  condition has the reason `SignalLost` until they return. If they never
  return, the files end with the last sample, and no gap is recorded
  after it, because no later audio needs its place.

The recorder writes the same length of silence on every track and
adds the gap to a synced log beside the audio, with whether its length
is exact or estimated. It never compares clock positions from two
connections or two clocks.

When the connection to PipeWire ends, the recorder reconnects in
the same process, because the kubelet's restart delay grows to five
minutes. It exits only when PipeWire is back and the named node
stays away. The name includes the card number that the container received
when it started, and only a new container can receive another.

If the audio pod starts while the mixer is off, `audio-operator` won't
see the mixer until its pod is replaced. The manual says so.

### A pod that dies

The pod has the restart policy `Always`, and only `spec.armed` or a
deletion ends a session. It has a fixed name, and the recorder holds an
exclusive lock on the session's directory, as does the archive `Job`. A `ResourceClaim` doesn't prevent two pods that share it from
running together, and a pod that was deleted by force can still write.

A replacement first brings every track to the same length, because
a crash can leave them different. It adds the gap to the log, then
extends each file by the elapsed time without writing zeros, which
leaves a sparse file. The length comes from the wall clock, so the log
marks it as estimated. A clock that moved backward counts as no
time.

The pod tolerates the taints of an unreachable node and of a node that
isn't ready, and its claim tolerates the taint of a disconnected
`Source`, all without a time limit.
Its device exists on one node, so eviction can't help.

### Files that survive a crash

The recorder syncs the audio at a short, fixed interval and updates
each WAV header at the same time. After a crash, the length of the
file gives the true size, and the recorder or the archive
corrects the header. We considered writing short chunks and joining
them later. A file that only grows gives the same protection without
the second step.

A WAV header can describe at most 4 GiB, about 8 hours of a mono track
at 24 bits and 48 kHz. Each file reserves space in its header so
that a longer one can become [RF64](https://tech.ebu.ch/publications/tech3306)
in place.

### What the operator can see

The recorder serves its state as a stream of JSON lines over HTTP:
elapsed time, gaps, and free space. The operator reads the stream
and writes the status. The pod gets no Kubernetes credentials. Elapsed
time doesn't go to the API server, because a write each second would
wake every watcher. `status.startedAt` lets a reader calculate it.

If the operator can't reach a recorder, `Capturing` is `Unknown`, because
the recorder may well be recording.

From the free space, the number of tracks, and the sample rate, the
operator knows how much more audio the outbox has room for. When that is
less than an hour, the message of `Capturing` says so, and one `Event`
has the number. The number itself changes each second, so it stays out
of the status. The recorder's warning about a disk that falls behind
works the same way.

If the outbox fills, the recorder keeps what it saved, reports
`OutboxFull`, and resumes with a recorded gap when space returns. If the
disk only stops answering, it reports `OutboxStalled` while the audio
waits in memory. It reports the same when the disk is so slow that the
memory is full and audio is lost.

## Archiving

Disarming stops the pod, and the recorder finishes its headers. When the
pod is gone, a `Job` archives the session to `<studio>/<date>-<time>/`,
in the time zone of the `Recording`. The operator can't see the archive,
so it adds the object's name if another `Recording` of the namespace has
that directory. If the directory has the files of a session without a
`Recording`, the `Job` refuses it with `NameConflict`. The operator
records the directory in the status before the first `Job` starts, so a
retry goes to the same place.

The `Job` writes `session.yaml`, with the wiring, groups, markers,
and gaps, from the object and the gap log. The recorder can't, because
it has no Kubernetes credentials and a power loss skips its last step.

```
practice-room/2026-12-21-1915/
  kick.wav
  overhead-left.wav
  overhead-right.wav
  vocal.wav
  session.yaml
```

For each file, the `Job` copies to a hidden partial name, syncs it,
reads it back, compares SHA-256 hashes, renames it without replacing
anything, and only then deletes the local file. It reads the copy
with `O_DIRECT`, so the bytes come from the server and not from the
NFS client's cache. That doesn't prove the server has written them to
its disk. Where a filesystem refuses `O_DIRECT`, the `Job` drops
the cached pages and reads normally. An archived file with the same
hash counts as done, so a run after a crash finishes the last one's
work. `session.yaml` is replaced atomically, because markers change it.

The `Job` waits for the archive after every 16 MiB that it writes. Until
the server has a page, the page counts against the container's memory
limit, and the kernel kills a program that reaches the limit instead of
slowing it down. On 2026-12-22, a `Job` without that wait was killed at
its limit of 256 MiB on every attempt to archive a session of 35 minutes,
whose tracks are 302 MB each. A session of 20 minutes, with tracks of
177 MB, had passed.

The `Job` runs the recorder's image, so one program understands
the WAV headers. The operator starts another one with a growing delay,
up to an hour, for as long as the `Recording` exists, because a finished
session has no later event that would start another attempt. A name
conflict needs a person to resolve it, so that waits for the annotation
`recording.liken.sh/retry-archive`.

### When a session counts as archived

A `Job` that succeeds isn't proof. It sees only the volumes, so a claim
that somebody replaced looks to it like a session without audio. The
report has a field `complete`, which the program sets only when it has
verified every file of the session in the archive. The operator requires
it. It also requires that the report has audio when the recorder ever
reported any, and that this audio starts when the session did. Otherwise
it asks for a person.

The start matters after a power loss. If the outbox's disk isn't mounted,
its directory can still exist on the system disk, and the next recorder
starts the session again there. Neither the recorder nor the `Job` can
tell that from a new session. The recorder syncs the time of the first
sample before it reports it, so a later start is never the same files. The
operator never moves `status.startedAt` later. It compares it with every
state, so the person hears about the loss while they still play. The
manual avoids the problem with a volume on a directory that exists only on
the disk.

A session without audio has no files, and it is archived when the `Job`
says so. A session whose recorder never ran has no directory in the
outbox either. The operator keeps in `status.recorder` whether one could
have run, so it can tell that from a directory that was lost. It starts
no `Job` for a pod that was never scheduled, because the reason can be an
outbox claim that doesn't exist, and the `Job` would wait for the same
claim.

The status has `Created` before the operator sends the request for the
pod. In the other order, an operator that ended between the two would
leave a pod that nobody knows about. The operator clears the field when
the API server refuses the pod.

### Markers and deletion

Markers can change after the session ends. The operator runs the
`Job` again to rewrite `session.yaml` alone. A session without audio has
no `session.yaml`, so new markers start no `Job` for it.

The `Job` also checks the length and the header of every track in the
archive. It fails with `NameConflict` if they changed, because it can't
tell an edit from the files of another session. So markers can't change
after a track was trimmed in place, and the manual says to edit copies.
The check doesn't read the audio, so an edit that keeps both goes
unnoticed there. The hash in `session.yaml` shows it.

A finalizer on the `Recording` holds a deletion until the archive
has every file. An annotation, `recording.liken.sh/discard-audio`,
lets a person delete a session they don't want, and a `Job` then deletes
its audio from the outbox. Deleting an armed `Recording` disarms it
first. In a namespace that is being deleted, the operator removes the
finalizer, because the API server creates no `Job` there and the outbox
claim goes too. After a failure that waits for a person, the operator
would send no request that tells it so. When the failed `Job` of a
deleted `Recording` disappears, it asks with a dry run.

A person can also accept an archive that lacks the first part of the
session. The discard annotation does that, because a discard deletes only
from the outbox. The `Recording` goes with it, so no object says that the
session was complete.

If the outbox claim is gone, a `Job` could never start. A person can
restore the volume, so the operator holds the `Recording` and names the
claim. With the discard annotation it lets the `Recording` go.

Nothing protects the outbox claim itself. We considered a finalizer
on it, but the scheduler refuses a new pod on a claim that is being
deleted, so the archive `Job` could never run and release it. The
manual warns about deleting the claim.

The outbox needs a filesystem that the kubelet doesn't use. When the
kubelet's own is nearly full, it evicts the recorder and then refuses the
archive `Job`, which would have freed the space. The operator can't
prevent that, because the kubelet refuses every pod that isn't critical
to the system. The manual says how to check it.

The outbox and the archive can be one claim. The `Job` then has one volume
at both paths, and the session's directories in it are different.

The recorder and the `Job` run as user and group 1000. The
kubelet doesn't change the ownership of an NFS volume, so the export
has to accept writes from that user.

## Between the operator and the recorder

One image has one program, `recorder`, with three commands. All of them
read a JSON session file that the operator puts in a `ConfigMap`:
the tracks and their channel numbers, the wiring, the groups, the
markers, and the archive directory.

- **`recorder record`** writes to `/outbox/<uid>/`, where the uid is
  the `Recording`'s. It serves `GET /state` on port 8080. The first
  line is the full state, and each later line is a full state after a
  change or a second of audio.
- **`recorder archive`** moves that directory's files to
  `/archive/<directory>/` and writes a JSON report to its termination
  message: the files archived, the files that failed with a reason, and
  the total length and count of the gaps. The full list of gaps goes in
  `session.yaml`, because the kubelet keeps only 4096 bytes.
- **`recorder discard`** deletes that directory.

A state line has `capturing`, a `reason` and `message` when it is
false, `startedAt`, `frames`, `sampleRate`, `gaps`, `gapFrames`, and
`outboxFreeBytes`. While `capturing` is true, a `message` is a warning that
the disk is falling behind.

## Conditions

- **`Capturing`**: audio is being written now.
- **`Continuous`**: the session has no gaps between its first sample and
  its last. Audio that is missing at the end is no gap, so the message
  gives the time of the last sample, and how long before the end of the
  session that was. It also gives the count and the total length of the
  gaps.
- **`Archived`**: every file is verified in the archive.

`status.phase` summarizes them for the printer column: `Pending`,
`Recording`, `Archiving`, `Finished`.

## How it will run

It is one `Deployment` with leader election, plus the recorder pods and the
archive `Job`s in the namespace of each `Recording`.
We don't share the archive code with `astrophotography-operator`. Its
promotion is tied to FITS headers and a catalog of frames, and what
remains is small. If a third component archives files, that domain can
become a package.

## The manual

- **Install**: install the operator, the `DeviceClass`, and the two
  claims.
- **Record a session**: arm, check the state, mark a moment, disarm,
  and find the files.
- **Troubleshoot**: a session that waits, a gap, a full outbox, and
  an archive that fails.

## How we'll prove it

Tests of the recorder feed the writer buffers with missing clock
positions, stalls, and a full disk. They stop it between any two
steps of the archive and check that each sample exists in at least one
place. A silent graph of virtual PipeWire nodes checks that a
distinct signal on each of 18 channels lands in the right file, bit
for bit.

On a cluster with an XR18, we'll record 15 minutes under CPU load and
compare the length with the clock. We'll delete the pod, reboot the
node, and power the mixer off and on during a session. We'll
disconnect the archive, disarm, restart the operator, and check that
every file arrives once.

### The recorder on a busy CPU

Measured on 2026-12-22 on a workstation that was also busy with other work.
The recorder, 18 virtual channels, and 16 busy loops shared one CPU, and
PipeWire's cycle was 1024 frames, or 21 ms. The loops' container had the CPU
weight of the request in the first column. Each run took 300 seconds:

| The loops request | The recorder requests | Gaps | Lost |
| --- | --- | --- | --- |
| 1 CPU | 100m | 0 | 0 |
| 1 CPU | 1 CPU | 0 | 0 |
| 8 CPUs | 100m | 402 | 18.5 s |
| 8 CPUs | 1 CPU | 1 | 21 ms |
| 64 CPUs | 1 CPU | 812 | 41.7 s |
| 64 CPUs | 100m, with `SCHED_FIFO` set from outside | 0 | 0 |

Two longer runs side by side, each with loops of the weight of 64 CPUs and a
request of one CPU, were stopped after 38 minutes. The recorder at normal
priority had 7803 gaps and had lost 367 seconds. The one that could set
`SCHED_FIFO` itself, through `RLIMIT_RTPRIO`, had none.

The scheduler of Kubernetes keeps the sum of the requests on a node within
its CPUs, but the kernel can put several heavy pods on one CPU for a while. So
the recorder requests one CPU, for the margin.

Two other remedies didn't help in shorter runs. A longer cycle, up to 8192
frames, left the thread waiting for as long as before and lost more audio with
each miss. A shorter slice, which a program can ask for since Linux 6.12, made
no clear difference.

Realtime priority closes the rest. A program without root needs
`CAP_SYS_NICE` or an `RLIMIT_RTPRIO` for it. A pod can't set the limit, and it
gets the capability only through a file capability and
`allowPrivilegeEscalation`, which a namespace with the `baseline` or
`restricted` Pod Security level refuses. So `audio-operator` raises the limit
for the claims of a `DeviceClass` that allows it, as its plan 19 describes.

## Open questions

- How much free space should arming require?
