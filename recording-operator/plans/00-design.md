# The recording-operator design

Proposed on 2026-12-21. Nothing is built.

## The problem

You want to play for two hours and have every instrument on its own
track afterward, without watching a computer. A network share can
stall, a pod can die, and a machine can lose power. The audio
recorded before each of those has to survive it.

## The `Recording`

`Recording` will be a namespaced kind in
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
  session, and the API server will reject setting it back to true. The
  other fields, except `markers`, can't change after creation.
- **Markers.** You can add one during or after the session. The
  operator will convert each time to an offset into the audio.

The object will stay after the session as its record, and nothing will
delete it on a timer. We considered a standing recorder that finds
sessions itself. It would need its own list of sessions inside one
object, and Kubernetes already keeps a list of objects. A later kind
can create a `Recording` when the mixer powers on, the way a `CronJob`
creates a `Job`.

## Arming

Before it creates a pod, the operator will copy the selected tracks,
their `Source`, and their channel numbers into the status. Editing
the `Studio` won't change a session in progress.

One `ResourceClaim` will request the session's `Source`, with the class
and selector from the `Studio`'s status. The operator will
add a second selector for the `Source` that the `Studio` resolved, so
the scheduler can't pick another interface that has appeared since. If
the interface comes back under another name, as it does on another
machine, the session can't continue, and its status will say to disarm
it and create a new one.

A session will record from one `Source` in this build. `audio-operator`
can deliver one PipeWire node to a container, and two interfaces have
separate clocks that drift apart. A selection that spans two `Source`s
will be refused.

An audio claim is exclusive by default, so a second `Recording` of the
same interface will wait, and its status will name the reason. The
cluster's owner creates the `DeviceClass`, as `audio-operator`'s
[install guide](../../audio-operator/docs/content/docs/guides/install.md)
describes.

## The recorder

The recorder will be a Rust program, a native PipeWire client. We
considered `pw-record` writing to a pipe. It doesn't report missed
buffers, and a disk that stalls for longer than the pipe can hold
would drop audio without a trace.

The client will open the whole `Source` with one stream and an
explicit map of unpositioned channels, so PipeWire doesn't remix it.
It will refuse to start if a channel number exceeds the stream's
channel count. It will also refuse to move to another node when its
own goes away, because the default is to record some other input.

A `Source` can be muted, or its volume can scale the samples, and a
recorder can't tell either from a quiet room. The operator will wait
to arm until the `Source` is unmuted at 100%, and it will report a
change during the session on the `Capturing` condition.

PipeWire's callback will copy samples into a preallocated ring. It
won't allocate, lock, or touch the disk. A second thread will write
one mono 24-bit WAV file for each track to the outbox. PipeWire
delivers 32-bit floats, which represent every 24-bit sample exactly.

### Gaps

A gap can show up in three ways, and the recorder will count each one:

- The clock position jumps, or PipeWire marks a discontinuity.
- The clock's accumulated overrun time grows. The ALSA driver advances
  the position even when the card dropped samples, so the position
  alone would hide the loss. PipeWire estimates this length.
- Buffers stop arriving, as they do when the mixer powers off. The
  condition will have the reason `SignalLost` until they return.

The recorder will write the same length of silence on every track and
add the gap to a synced log beside the audio, with whether its length
is exact or estimated. It will never compare clock positions from two
connections or two clocks.

When the connection to PipeWire ends, the recorder will reconnect in
the same process, because the kubelet's restart delay grows to five
minutes. It will exit only when PipeWire is back and the named node
isn't. The name includes the card number that the container received
when it started, and only a new container can receive another.

If the audio pod starts while the mixer is off, `audio-operator` won't
see the mixer until its pod is replaced. The manual will say so.

### A pod that dies

The pod will have the restart policy `Always`, and only `spec.armed`
will end a session. It will have a fixed name, and the recorder will
hold an exclusive lock on the session's directory, as will the archive
`Job`. A `ResourceClaim` doesn't prevent two pods that share it from
running together, and a pod that was deleted by force can still write.

A replacement will first bring every track to the same length, because
a crash can leave them different. It will add the gap to the log, then
extend each file by the elapsed time without writing zeros, which
leaves a sparse file. The length comes from the wall clock, so the log
will mark it as estimated. A clock that moved backward counts as no
time.

The pod will tolerate the taints for a disconnected `Source`, an
unreachable node, and a node that isn't ready, without a time limit.
Its device exists on one node, so eviction can't help.

### Files that survive a crash

The recorder will sync the audio at a short, fixed interval and update
each WAV header at the same time. After a crash, the length of the
file gives the true size, and the next program to open it will
correct the header. We considered writing short chunks and joining
them later. A file that only grows gives the same protection without
the second step.

A WAV header can describe at most 4 GiB, about 8 hours of a mono track
at 24 bits and 48 kHz. Each file will reserve space in its header so
that a longer one can become [RF64](https://tech.ebu.ch/publications/tech3306)
in place.

### What the operator can see

The recorder will serve its state as a stream of JSON lines over HTTP:
elapsed time, gaps, and free space. The operator will read the stream
and write the status. The pod gets no Kubernetes credentials. Elapsed
time won't go to the API server, because a write each second would
wake every watcher. `status.startedAt` lets a reader calculate it.

If the outbox fills, the recorder will keep what it saved, set
`Capturing=False` with reason `OutboxFull`, and resume with a recorded
gap when space returns.

## Archiving

Disarming will stop the pod, and the recorder will finish its headers.
A `Job` will then archive the session to `<studio>/<date>-<time>/`, in
the time zone of the `Recording`, with the object's name added if that
directory exists. The operator will record the directory in the status
before the first `Job` starts, so a retry goes to the same place.

The `Job` will write `session.yaml`, with the wiring, groups, markers,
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

For each file, the `Job` will copy to a hidden partial name, sync it,
read it back, compare SHA-256 hashes, rename it without replacing
anything, and only then delete the local file. It will read the copy
with `O_DIRECT`, so the bytes come from the server and not from the
NFS client's cache. That doesn't prove the server has written them to
its disk. Where a filesystem refuses `O_DIRECT`, the `Job` will drop
the cached pages and read normally. An archived file with the same
hash counts as done, so a run after a crash finishes the last one's
work. `session.yaml` is replaced atomically, because markers change it.

The `Job` will run the recorder's image, so one program understands
the WAV headers. It will retry with a growing delay for as long as the
`Recording` exists, because a finished session has no later event that
would start another attempt. A name conflict needs a person to resolve
it, so the `Job` won't retry that by itself.

Markers can change after the session ends. The operator will run the
`Job` again to rewrite `session.yaml` alone.

A finalizer on the `Recording` will hold a deletion until the archive
has every file. An annotation, `recording.liken.sh/discard-audio`,
will let a person delete a session they don't want. Deleting an armed
`Recording` will disarm it first.

Nothing will protect the outbox claim itself. We considered a finalizer
on it, but the scheduler refuses a new pod on a claim that is being
deleted, so the archive `Job` could never run and release it. The
manual will warn about deleting the claim.

The recorder and the `Job` will run as user and group 1000. The
kubelet doesn't change the ownership of an NFS volume, so the export
has to accept writes from that user.

## Between the operator and the recorder

One image will hold one program, `recorder`, with two commands. Both
will read a JSON session file that the operator puts in a `ConfigMap`:
the tracks and their channel numbers, the wiring, the groups, the
markers, and the archive directory.

- **`recorder record`** will write to `/outbox/<uid>/`, where the uid is
  the `Recording`'s. It will serve `GET /state` on port 8080. The first
  line is the full state, and each later line is a full state after a
  change or a second of audio.
- **`recorder archive`** will move that directory's files to
  `/archive/<directory>/` and write a JSON report to its termination
  message: the files archived, the files that failed with a reason, and
  the total length and count of the gaps. The full list of gaps goes in
  `session.yaml`, because the kubelet keeps only 4096 bytes.

A state line will have `capturing`, a `reason` and `message` when it is
false, `startedAt`, `frames`, `sampleRate`, `gaps`, `gapFrames`, and
`outboxFreeBytes`.

## Conditions

- **`Capturing`**: audio is being written now.
- **`Continuous`**: the session has no gaps. The message will give
  the count and the total length.
- **`Archived`**: every file is verified in the archive.

`status.phase` will summarize them for the printer column: `Pending`,
`Recording`, `Archiving`, `Finished`.

## How it will run

One `Deployment` with leader election, plus the recorder pods and the
archive `Job`s in the namespace of each `Recording`.
`astrophotography-operator` is the sibling to copy for the operator,
and `media-operator`'s Rust workspace for the crate and its image.

We won't share the archive code with `astrophotography-operator`. Its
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

Tests of the recorder will feed the writer buffers with missing clock
positions, stalls, and a full disk. They'll kill it between any two
steps of the archive and check that each sample exists in at least one
place. A silent graph of virtual PipeWire nodes will check that a
distinct signal on each of 18 channels lands in the right file, bit
for bit.

On a cluster with an XR18, we'll record two hours under CPU load and
compare the length with the clock. We'll delete the pod, reboot the
node, and power the mixer off and on during a session. We'll
disconnect the archive, disarm, restart the operator, and check that
every file arrives once.

## Open questions

- Can the recorder keep up without realtime priority on a busy
  machine? The two-hour drill will tell us. A larger buffer is the
  first remedy.
- How much free space should arming require?
