# `recorder`

`recorder` records the tracks of a session from PipeWire and archives
them. `recording-operator` runs it in two places: the pod that records,
and the `Job` that moves or deletes the finished files. The files in `testdata/`
are complete examples of everything that passes between the operator and
this program. The tests here check that the program reads and writes
exactly those files, and the operator's tests can use the same ones.

## Commands

| Command | What it does |
| --- | --- |
| `recorder record` | Records until `SIGTERM`, and serves `GET /state` and `GET /levels` |
| `recorder archive` | Moves a finished session to the archive and reports each file |
| `recorder discard` | Deletes a session from the outbox, and never touches the archive |

| Flag | Command | Default |
| --- | --- | --- |
| `--session PATH` | all | `/etc/recorder/session.json` |
| `--outbox PATH` | all | `/outbox` |
| `--archive PATH` | `archive` | `/archive` |
| `--port NUMBER` | `record` | `8080` |
| `--report PATH` | all | `/dev/termination-log` |

`record` reads the name of the source's node from `PIPEWIRE_NODE`, and
the path of PipeWire's socket from `PIPEWIRE_REMOTE`. The claim for the
`Source` sets both.

The image runs the program as user and group 1000. Connecting to a
socket needs write access, and `audio-operator` configures PipeWire to
create `pipewire-0` with the mode `0666`, so any user in a pod with the
claim can connect.

### Exit status

| Status | Meaning | For the `Job` |
| --- | --- | --- |
| 0 | The recording was saved, everything is archived, or the session is deleted | Done |
| 1 | A failure that another run can fix | Retry |
| 2 | The command line, the environment, or the session file is wrong | Fail |
| 3 | A failure of the archive that only a person can fix | Fail |

When `record` fails, or when any command ends with status 2, the
termination message is one line of text and not JSON.

`record` ends by itself only when PipeWire is available and the named
node isn't. On each new connection it waits up to 30 seconds for the
node, because WirePlumber creates the nodes of the sound cards after
PipeWire accepts clients. Then it finishes its files and exits with
status 1. When the node was there and disappears, as when an interface is
unplugged, `record` keeps waiting for it. It also keeps running while
PipeWire is unavailable, or the outbox is locked, full, or broken. It
tries again every second, and says why in its state.

### Stopping

After `SIGTERM`, `record` writes what it still has in memory for up to 30
seconds. What it can't write in that time becomes a gap with the cause
`recorderBehind`. Then it finishes the files and exits. The write or sync
that is running at the time of `SIGTERM` has to end first, and so does the
last sync, so give the pod a grace period of 60 seconds.

If the last sync fails, the audio since the sync before it becomes a gap
with the cause `outboxFull` or `outboxFailed`, and `record` exits with
status 1. The disk can refuse the gap log too. `record` saves the final
length in `position.json` before that sync, so the next program that opens
the files finds them too short and logs the gap. When the disk refuses
that position too, nothing can record the loss. The files then end with
the last audio that a sync saved, and a later `archive` reports them as
complete with that length. When the disk also refuses to shorten the
files, they can keep silence in place of the audio since that sync, and
no gap says so.

If the disk doesn't finish a single write before the grace period ends,
the kubelet kills `record`, and nothing can log the audio that was still
in memory. The memory holds 10 seconds of 32 tracks at 48 kHz.

## The session file

[`testdata/session.json`](testdata/session.json) is the input of every
command. An unknown field, a missing one, or a value that breaks a rule
below ends the program with status 2.

| Field | Rule |
| --- | --- |
| `uid` | The `Recording`'s uid. It names the directory in the outbox |
| `name`, `studio` | Text for `session.yaml` |
| `directory` | The path below the archive's root, in which no part starts with a dot |
| `tracks[].name` | A DNS label, unique. The file is `<name>.wav` |
| `tracks[].channel` | The channel of the source, from 1 |
| `wiring.source` | Required. The name of the `Source` |
| `wiring.mixer` | Optional |
| `wiring.channels[]` | `number` and `name` of every wired channel |
| `groups[]` | `name` and `members` |
| `markers[]` | `time` in RFC 3339, and `label` |

`record` uses only `uid` and `tracks`, and `discard` only `uid` and
`directory`. `archive` writes the rest into `session.yaml`, so new markers
need only another run of `archive`.

## The outbox

A session has one directory, `<outbox>/<uid>/`. `record` creates it when it
starts, so a session that recorded nothing has one too:

- **`<track>.wav`**: one mono 24-bit WAV file for each track. All of them
  have the same length. A file becomes RF64 when it passes 4 GiB.
- **`gaps.jsonl`**: the gap log.
- **`position.json`**: how much audio the last sync saved, and the time
  at which that audio ended. A recorder that starts later uses it to
  find how long nothing was recording. A recorder that ends writes it
  before its last sync.
- **`lock`**: a file that the running program has locked with `flock`.

Every command refuses a session's directory that is a symbolic link or
anything else than a directory, because the files behind a link could belong
to another session. `record` then reports `OutboxFailed` and keeps trying.
`archive` and `discard` fail with `OutboxFailed`.

`record` syncs the audio and the headers every 2 seconds. When it opens
a directory that a crash left behind, it makes the tracks equally long,
corrects the headers, and continues the same files. When the tracks are
shorter than `position.json` says, the rest becomes a gap with the cause
`outboxFailed`. `archive` makes the same repairs. When the log says
that the session has audio and a track's file is missing, `record`
doesn't create it again, because silence would take the place of the lost
audio. It reports `OutboxFailed` with the name of the file.

The sample rate of the first audio is the rate of the whole session. When
PipeWire's graph changes its rate, `record` opens another stream, and
PipeWire converts the audio to the session's rate. The time until then is
a gap.

### The gap log

[`testdata/gaps.jsonl`](testdata/gaps.jsonl) has one JSON object on each
line. The first line is `start`, with the time of the first frame and the
sample rate. Every other line is a `gap`, with its `offset` and length in
`frames`, a `cause`, and whether the length is `exact` or an estimate.
The files have silence there, so audio after a gap keeps its time. The
gaps are in the order in which the recorder found them, which can differ
from the order of their offsets.

When a link to the source goes away, or PipeWire changes its rate, the
files can have a short digital silence right before the gap that the log
has. It's usually no longer than one of PipeWire's cycles, and it isn't
part of the gap. PipeWire delivers zeros until the recorder hears of the
change, and nothing in the buffer tells them from silence that the source
sent.

A gap of exactly one of PipeWire's cycles isn't `exact`, because a late
reading of PipeWire's clock can look the same. The exception is the last
cycle before PipeWire changes the length of its cycles. That gap is
`exact`, because the block after it has another length.

When many losses follow one another in a full outbox, the log may not have
space for each of them. One gap that isn't `exact` then covers the rest,
with the last cause.

| Cause | What happened |
| --- | --- |
| `clockJumped` | PipeWire's clock skipped frames or marked a discontinuity |
| `overrun` | The sound card's buffer overflowed. The length is the time that passed |
| `recorderBehind` | The disk was too slow, so the recorder's memory was full, or it had to stop before it wrote everything |
| `signalLost` | The source stopped delivering audio or was replaced, or a link to it was missing |
| `connectionLost` | The connection to PipeWire ended, and the recorder made another |
| `clockChanged` | The graph moved to another clock, or changed its sample rate |
| `outboxFull` | The outbox had no space |
| `outboxFailed` | The outbox refused a write for another reason |
| `recorderStopped` | No recorder was running. The gap is at most 24 hours long |

The length of a `recorderStopped` gap comes from the machine's clock, and
that can jump ahead by years, as when it was wrong until the machine
reached a time server. The files would then grow past the filesystem's
limit. So a longer time becomes 24 hours of silence. The gap isn't `exact`,
and the audio after it is earlier in the files than its time says.

`record` also compares the amount of audio with the time that passed.
Time without audio that nothing else explains becomes a `signalLost` gap
when it adds up to 100 ms, or to two of PipeWire's cycles if that's
longer. The clocks of a sound card and of the machine never agree exactly,
so a difference of up to 800 parts per million doesn't count.

An overrun is visible only while the source drives PipeWire's graph. When
the source follows another device's clock, PipeWire doesn't pass on the
source's overruns.

A lost signal is measured when the audio returns. If it never returns,
the files end with the last audio, and the log has no gap for the time
after it.

## `GET /state`

The answer is a stream of JSON lines (`application/x-ndjson`). Each line
of [`testdata/state.jsonl`](testdata/state.jsonl) is an example of one.
The first line comes at once. The next ones follow each change and each
second of audio. When nothing changes, the server repeats the last line
every 10 seconds, so that it finds out about a client that left.

| Field | Meaning |
| --- | --- |
| `capturing` | Whether audio is being saved now |
| `reason` | Why not. Absent while `capturing` is true |
| `message` | The same for a person. While `capturing` is true, a warning that the outbox is falling behind |
| `startedAt` | The time of the first frame. Absent until there is one |
| `frames` | The length of every track, including its gaps |
| `sampleRate` | Absent until there is audio |
| `gaps`, `gapFrames` | The number of gaps, and their total length |
| `outboxFreeBytes` | Absent when the outbox can't be read |

| Reason | Meaning |
| --- | --- |
| `Connecting` | No connection to PipeWire yet, or not every channel is linked |
| `ChannelMissing` | The source has fewer channels than a track needs |
| `SignalLost` | The source is gone, or delivered nothing for a second |
| `OutboxLocked` | Another process has the session's directory |
| `OutboxFull` | The outbox has no space. Recording resumes when it does |
| `OutboxFailed` | The outbox refused a read or a write, or a track's file is missing |
| `OutboxStalled` | The outbox hasn't finished a write or a sync for 3 seconds, or it's so slow that the memory is full and audio is being lost |
| `Stopped` | The files are finished, and the program is ending |

After an error of the outbox, `capturing` is true again only when a sync
has succeeded. While the outbox fails, `record` tries to write and sync one
block every second. A full outbox gets its next try when it has space for
10 seconds of audio.

When the outbox is slower than the audio, the audio waits in memory. Once
more than half of the memory is in use, `message` says for how many more
seconds of audio there is space, and `capturing` stays true. The warning
ends when the use falls to a quarter. When the memory is full, `capturing`
becomes false with `OutboxStalled`, until the use falls to half. The writer
comes to that loss only after it has written everything in memory, so
`gaps` and `gapFrames` can grow minutes later.

`capturing` is true only when each channel of the source is linked to
the same channel of the recorder. After `Stopped`, the server ends the
stream with an empty chunk. A stream that ends without one was cut off.

At most 16 clients can read the state at one time. Another one gets the
status 503.

## `GET /levels`

The answer is a stream of JSON lines like that of `GET /state`, with a
line every 50 ms. Each line of
[`testdata/levels.jsonl`](testdata/levels.jsonl) is an example of one.

`peaks` has the highest absolute sample of each track since the previous
line, so a short drum hit between two lines still shows. The tracks are in
the order of the session file. The unit is dBFS with one decimal, where 0.0
is the full scale of the files. PipeWire's floats can go above that. A level
above 0.0 is reported as it is, and the files have the highest or lowest
24-bit sample there. The lowest level is -144.5, for digital silence and for
anything below it.

While no audio arrives, `peaks` is empty. That starts 250 ms after the last
audio, because PipeWire's longest cycles leave a few lines without any new
audio. Until then, a line repeats the last peaks.

The levels come from PipeWire's callback, before the audio goes to memory
and to the outbox. So they keep moving while the outbox is slow, and even
while audio is being lost. Only `GET /state` says whether the audio is being
saved. Without a client, the callback measures nothing.

Each client gets every peak. A client that stops reading gets the old lines
first when it goes on, because they wait in the buffers of the connection,
mostly on the client's own machine. A client that shows the levels live
should therefore read all the time, and skip to the newest line when it's
behind. When the buffers are full, each new line has the highest peaks of all
the time since the last one.

At most 16 clients can read the levels at one time. They have their own
limit, so they can't keep the operator from reading the state. The server
closes the connection of a client that stopped reading 10 seconds after the
buffers are full. That can take minutes, and the client keeps its place until
then. The stream ends with an empty chunk when the recorder stops capturing.

## The archive

`archive` copies each file to a hidden name, reads the copy back,
compares SHA-256 hashes, and renames the copy without replacing anything.
When that's done for every track, it writes `session.yaml` with the hashes,
and then deletes the local files. A run after a crash finishes the work. If
the recorder still has the lock, `archive` waits up to 30 seconds for it.

`archive` never creates the session's directory in the outbox, or the
archive's root. Without the directory, it needs the `session.yaml` of the
same `Recording` in the archive. If that isn't there either, the outbox may
be the wrong volume, and the run fails with `Missing` for the whole
session.

A later run can't compare a track with its local copy, because the run that
archived it deleted that copy after it compared every byte. So a later run
checks that the file has the length and the header that follow from
`session.yaml` or the gap log. A track that was shortened, replaced, or
edited since then fails with `NameConflict`, and the run leaves it as it
is. The check doesn't read the audio. To find changed audio in a file of the
same length, compare the file with its `sha256` in `session.yaml`.

### `session.yaml`

[`testdata/session.yaml`](testdata/session.yaml) is what `archive` makes
of the examples above. The first run reads the gaps from the outbox. A
later run finds no outbox, reads them from the existing `session.yaml`,
and replaces that file alone. If it belongs to another `Recording`, no
file of the session is copied.

A marker outside the audio has no `offset` and no `offsetFrames`.

`endedAt` is the time at which the last frame was played. After a crash, the
files can have more audio than `position.json` says, and `archive` adds the
length of that audio to the time in `position.json`.

A sound card never runs at exactly its nominal rate. At 100 parts per
million, a marker two hours into a session would be 0.72 seconds away from
its audio. So `archive` places a marker with two rates:

- The audio has the real rate of the sound card. That is the number of its
  frames, divided by the time between `startedAt` and `endedAt` without the
  silences below. Every other gap counts as audio, because its length is a
  number of frames that the card played.
- The silence of a gap whose length is a time of the machine's clock has the
  rate in `sampleRate`, because the recorder made it with that rate. Those
  are the gaps that aren't `exact` with the cause `recorderStopped`,
  `signalLost`, `connectionLost`, `clockChanged`, `clockJumped`, or
  `overrun`.

Everything has the rate in `sampleRate` in these cases:

- The two rates differ by more than 800 parts per million. The machine's
  clock was then changed while audio was recorded, and the times before the
  change are still right.
- The session has a `recorderStopped` gap of no length, or of 24 hours or
  more. The machine's clock gave a time that the recorder didn't believe, so
  the clock and the frames don't agree.
- `session.yaml` has no `endedAt`. An earlier release wrote it, or the
  outbox had no readable `position.json`.

A change of the clock that is within the 800 parts per million looks like
drift. That is up to 2.88 seconds for each hour of audio, and a marker can be
wrong by up to the size of the change. Without a change of the clock, a
marker is as exact as the lengths of the gaps. The detector can be wrong by
100 ms in each length that it measures, or by two of PipeWire's cycles if
that's longer.

The first `session.yaml` decides `endedAt`, also when it has none. A later
run copies it, even while the outbox still has a `position.json`, so a marker
keeps its offset when other markers change. A release from before `endedAt`
drops it when it writes the file again, and the markers then have the rate in
`sampleRate`.

Each track has the size of its file in `bytes`, and its hash in `sha256`.
Both come from the file in the outbox, so they describe what was recorded.
To check a file in the archive at any later time, compare its hash with the
output of `sha256sum`. A later run copies both values from the existing
`session.yaml`, and never makes them from the archived file. A track that
isn't archived yet has neither.

### The report

The report is one JSON object in the termination message and on standard
output. [`testdata/report.json`](testdata/report.json) is the report of a
run that archived everything, and
[`testdata/report-failed.json`](testdata/report-failed.json) of one that
didn't.

`complete` says whether the archive has the whole session. It's true only
when this run checked every track and `session.yaml` in the archive, and
`failed` is empty. The files from earlier runs count too, after the check
that [The archive](#the-archive) describes.

`archived` has every file that is in the archive and was checked,
including the ones from earlier runs. A session that never recorded audio
succeeds with `complete` true, an empty `archived`, and no `startedAt`, as
in [`testdata/report-empty.json`](testdata/report-empty.json). It creates no
directory in the archive.

The kubelet keeps 4096 bytes. A longer report gets `"shortened": true`:
its messages are cut first, and then `archived` and `failed`. The other
fields never change. So take the outcome from `complete`, and not from the
length of `archived`.

| Reason | Meaning | Retry |
| --- | --- | --- |
| `OutboxLocked` | Another process has the session's directory | yes |
| `OutboxFailed` | The session's directory can't be read or repaired | yes |
| `CopyFailed` | Reading, writing, or naming a file failed | yes |
| `VerifyFailed` | The archive returned other bytes than were written | yes |
| `NameConflict` | The archive has a different file with this name, or a changed one | no |
| `Missing` | The file, or the whole session, is neither in the outbox nor in the archive | no |
| `UnknownFile` | The outbox has a file that isn't a track of the session | no |

A failure of the whole session has no `file`.

## Discarding a session

`discard` deletes `<outbox>/<uid>/` with everything in it, for a
`Recording` that someone deletes without archiving it. It succeeds when the
directory is already gone. Like `archive`, it waits up to 30 seconds for
the lock. Its report has the same form, with an empty `archived` and with
`complete` always false, as in
[`testdata/report-discard.json`](testdata/report-discard.json). It fails
only with `OutboxLocked` or `OutboxFailed`, and exits with status 1.

## Working on it

`make test` runs the checks that CI runs. It needs PipeWire's headers and
libclang, but no daemon. `src/capture.rs` is the only module that calls
PipeWire, and no test covers it, so run `smoke/run.sh` after changing it.
The script records a known signal through a real PipeWire in containers,
and compares every sample. From the repository's root:

```sh
docker buildx bake audio-operator recording-operator-recorder --load
```

The script's third argument is the `audio-operator` image, because the
recorder's own image has only PipeWire's client library. The `smoke`
stage of the `Dockerfile` has the program that plays the signal. Build it
with the same contexts and arguments as the `recorder` stage.
