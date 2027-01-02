# `recorder`

`recorder` records the tracks of a session from PipeWire, with the notes of
its instruments, and archives them. `recording-operator` runs it in the pod that
records, in the `Job` that moves or deletes the finished files, and in the pod
that serves notes between sessions. Four more pods play the layers of a song,
send a MIDI clock, and find the pitch and the chords of what people play. The files in `testdata/`
are complete examples of everything that passes between the operator and
this program. The tests here check that the program reads and writes
exactly those files, and the operator's tests can use the same ones.

## Commands

| Command | What it does |
| --- | --- |
| `recorder record` | Records until `SIGTERM`, and serves `GET /state`, `GET /levels`, `GET /overview`, and `GET /clocks` |
| `recorder archive` | Moves a finished session to the archive and reports each file |
| `recorder discard` | Deletes a session from the outbox, and never touches the archive |
| `recorder listen` | Serves `GET /notes` until `SIGTERM`, and saves nothing |
| `recorder play` | Plays the layers of a song until `SIGTERM`. [`PLAYER.md`](PLAYER.md) has its contract |
| `recorder measure` | Finds how long a sound takes through the mixer. It is in the same file |
| `recorder conduct` | Sends a MIDI clock until `SIGTERM`. [`CONDUCTOR.md`](CONDUCTOR.md) has its contract |
| `recorder tuner` | Serves the pitch of channels of a `Source` until `SIGTERM`. [`TUNER.md`](TUNER.md) has its contract and its flags |
| `recorder chords` | Serves the chords of inputs of a `Source` until `SIGTERM`. [`CHORDS.md`](CHORDS.md) has its contract and its flags |
| `recorder name-chords` | Writes the chords of an archived session into `chords.yaml`. It is in the same file |

| Flag | Command | Default |
| --- | --- | --- |
| `--session PATH` | `record`, `archive`, `discard` | `/etc/recorder/session.json` |
| `--outbox PATH` | all but `listen`, `measure`, `conduct`, and `tuner` | `/outbox` |
| `--archive PATH` | `archive`, `play` | `/archive` |
| `--port NUMBER` | `record`, `listen`, `play`, `tuner` | `8080` |
| `--report PATH` | all but `play`, `conduct`, and `tuner` | `/dev/termination-log` |
| `--source-node NAME` | `play`, `measure`, `tuner` | Required |
| `--return CHANNELS` | `play`, `measure` | Required |
| `--in CHANNEL` | `measure` | Required |
| `--socket PATH` | `conduct` | `/run/conductor/clock.sock` |

`record` reads the name of the source's node from `PIPEWIRE_NODE`, and
the path of PipeWire's socket from `PIPEWIRE_REMOTE`. The claim for the
`Source` sets both, and so does one for a `Sink`. A session file with a `node` names another node, and
`record` then ignores `PIPEWIRE_NODE`. The claim for a MIDI port sets one more variable, with
the path of the port's raw MIDI device. The session file names it for
`record`, and `LISTEN_PORTS` for `listen`.

The image runs the program as user and group 1000. Connecting to a
socket needs write access, and `audio-operator` configures PipeWire to
create `pipewire-0` with the mode `0666`, so any user in a pod with the
claim can connect.

### Exit status

| Status | Meaning | For the `Job` |
| --- | --- | --- |
| 0 | The recording was saved, everything is archived, the session is deleted, or `listen` was stopped | Done |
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
unplugged, `record` keeps waiting for it. It waits without a limit for a
`node` of the session file, because a program that comes and goes makes that
node. It also keeps running while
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
| `tracks[]` | At least one, except in [a session of notes alone](#the-notes-of-the-sequencers) |
| `tracks[].name` | A DNS label, unique. The file is `<name>.wav` |
| `tracks[].channel` | The channel of the source, from 1 |
| `wiring.source` | Required. The name of the `Source` |
| `wiring.mixer` | Optional |
| `wiring.channels[]` | `number` and `name` of every wired channel |
| `groups[]` | `name` and `members` |
| `markers[]` | `time` in RFC 3339, and `label` |
| `instruments[]` | Optional. The instruments whose notes to save |
| `tempo[]` | Optional. Where the clock that somebody played to had which tempo |

[`testdata/session-instruments.json`](testdata/session-instruments.json)
has an instrument too:

| Field | Rule |
| --- | --- |
| `name` | A DNS label, unique. The file is `<name>.mid` |
| `returns` | The names of the tracks that have its sound. Text for `session.yaml` |
| `ports[].name` | A DNS label, unique for the instrument |
| `ports[].role` | `playedFrom`, or `out` for the port on which the instrument sends its own changes |
| `ports[].device` | The environment variable with the path of the device |
| `parts[]` | Optional. `number`, and optionally `channel` from 1 to 16 and `patch`, as they were at the start |

[`testdata/session-tempo.json`](testdata/session-tempo.json) has the tempo of a clock.
Only `archive` uses it, for `session.yaml`:

| Field | Rule |
| --- | --- |
| `frame` | The frame of the files at which a beat of the clock was |
| `beatsPerMinute`, `beats`, `unit` | The tempo from that beat on, and the meter. The tempo counts the beats of the meter, so it counts eighths in 6/8 |
| `startAt` | Text that names the start of the clock |
| `bar`, `beat` | Which beat it was, counted from that start. The count-in is the bar 0, and the first beat of a bar is 1 |
| `endFrame` | Optional. The frame at which the clock stopped, with no beat at it or later. Only the last entry of a start has it |

Two instruments can name the same `device`, because one keyboard can play
both. The recorder opens it once, and each instrument gets every message: in
the log, in `GET /state`, in `GET /overview`, and in its own MIDI file.

A recorder's pod can have fewer ports than the session. `archive` needs
every port that any pod of the session had, because it reads only the
ports that its session file names.

`record` uses only `uid`, `tracks`, `instruments`, `node`, `logClock`,
`alignTo`, and `keepFree`, and `discard` only `uid` and `directory`. `archive`
writes the rest into `session.yaml`, so new markers need only another run of
`archive`.

### The file of a song

A session can save the song that somebody plays along to, with each of its
parts. A second `record` does that, beside the session's own, with
[`testdata/session-play-along.json`](testdata/session-play-along.json). Its
`uid` is another one, so it has a directory, a lock, and an archive of its own.
The file of the session itself then has `"logClock": true`, so that its gap log
has what `alignTo` needs. The file of a session with a clock has it too.
These fields are all optional:

| Field | Rule |
| --- | --- |
| `node` | The PipeWire node to record, in place of `PIPEWIRE_NODE` |
| `alignTo` | The `uid` of a session in the same outbox. The files begin with the same frame as that session's |
| `keepFree` | `tracks` and `seconds` of audio at that session's sample rate. `record` writes nothing while the outbox has less space than that |
| `model` | Text for `session.yaml` |
| `without[]` | `time` in RFC 3339, and `parts`, the parts that nobody heard from then on. Text for `session.yaml` |

With `alignTo`, `record` waits until the gap log of that session has its first
line, and never writes to that session's directory. [Another session's first
frame](#another-sessions-first-frame) says how it finds the place.

### The notes of the sequencers

A session can save what the `Sequencer`s of `midi-operator` play. One more `record` does
that, with [`testdata/session-pods.json`](testdata/session-pods.json). It has `alignTo`, an
instrument for each `Sequencer`, and no tracks. Every other session needs a track.

The notes need the time of the session's files, and that comes from the clock of the
interface. So without tracks, `record` plays silence on the node, which is a `Sink`, and
counts the frames of that stream. Its gap log and `session.yaml` are as ever, and a gap there
says that nothing listened to the ports.

### The song in layers

A session with takes of a `Song` has `song`, as in
[`testdata/session-layers.json`](testdata/session-layers.json). Only `archive`
uses it, for `session.yaml`. It has the `Song` as it was at the end of the session.
A place in the song is a frame at the song's own `sampleRate`.

| Field | Rule |
| --- | --- |
| `song.name`, `song.title` | The name of the `Song`, and its title if it has one |
| `song.sampleRate` | Required |
| `song.beatsPerMinute`, `song.beats`, `song.unit` | The tempo that the layers were played to. Absent in a song without a grid |
| `song.sections[]` | `letter`, `name` if it has one, and its place `at`. A file from before the rename has `song.flags` in its place, and `session.yaml` then has `sections` too |
| `song.takes[]` | The takes that are in these files, without the ones that are thrown away and the ones of a deleted layer |
| `takes[].id`, `takes[].number` | What the `Song` calls the take, and its number in its layer |
| `takes[].layer`, `takes[].name` | The id of the layer, and its name |
| `takes[].inputs` | The names of tracks |
| `takes[].from`, `takes[].frames` | The stretch of the files, in their frames. Without `frames`, the take ends with the files |
| `takes[].at` | Its place in the song. It can be negative |
| `takes[].over` | The id of the take that it replaces a stretch of. That one can be in the files of another session |
| `takes[].plays` | Whether the layer plays this take |

A release from before this field refuses the file. So the file of a session
without a song never has it.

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
- **`notes.jsonl`**: the log of the notes, when the session has instruments.
- **`overview.jsonl`**: what `GET /overview` has, for a recorder that starts
  later and for the archive.
- **`lock`**: a file that the running program has locked with `flock`.

Every command refuses a session's directory that is a symbolic link or
anything else than a directory, because the files behind a link could belong
to another session. `record` then reports `OutboxFailed` and keeps trying.
`archive` and `discard` fail with `OutboxFailed`.

`record` syncs the audio and the headers every 2 seconds. It first writes the
new audio of every track, and waits until all of it is written. Only then does
it sync the files one by one, and `position.json` after them. On ext4, the
first of these syncs also saves the new length of the other tracks. With their
audio written before, a power loss doesn't leave silence in its place. When a
write of any track fails, every track loses the audio since the last sync.
Where the filesystem or the sandbox doesn't support
[`sync_file_range`](https://man7.org/linux/man-pages/man2/sync_file_range.2.html),
each sync writes the audio of its own file.

After a power loss, the files can have a little more audio than `position.json`
says. When another program synced its own files on the same filesystem since the
recorder's last sync, some of that can be silence, because ext4 saved a file's
length before its audio.

When `record` or `archive` opens the files, it looks for such silence after the
position, or in the last 10 seconds of the files without a readable
`position.json`. It becomes a gap with the cause `recorderStopped` when any
track has it, and the other tracks keep their audio there. Two things show it:

- **A hole in the file**, which
  [`lseek`](https://man7.org/linux/man-pages/man2/lseek.2.html) finds with
  `SEEK_HOLE`. The disk never got that audio. Silence that the source sent isn't
  a hole, because `record` wrote it. A filesystem that doesn't keep written
  zeros, such as ZFS with compression, shows that silence as a hole too.
- **Zeros at the end of a block of 4096 bytes** that a sync wrote in part, next
  to sound. The disk has that block, so it's no hole. A source that fell silent
  in the last 0.03 seconds before the end looks the same, and the gap is then
  real silence. Without a readable `position.json`, only holes count.

Fewer than 16 frames don't count, because quiet audio has a few zeros too. What
can't be read counts as audio, so this never keeps the files from opening.

A recorder that ends writes the position before its last sync. When the power
fails during that sync, the files can have silence before the position, and no
gap says so.

When `record` opens a directory that a crash left behind, it makes the tracks
equally long, corrects the headers, and continues the same files. When the
tracks are shorter than `position.json` says, the rest becomes a gap with the
cause `outboxFailed`. `archive` makes the same repairs. When the log says that
the session has audio and a track's file is missing, `record` doesn't create it
again, because silence would take the place of the lost audio. It reports
`OutboxFailed` with the name of the file.

The sample rate of the first audio is the rate of the whole session. When
PipeWire's graph changes its rate, `record` opens another stream, and
PipeWire converts the audio to the session's rate. The time until then is
a gap.

### The gap log

[`testdata/gaps.jsonl`](testdata/gaps.jsonl) has one JSON object on each
line. The first line is `start`, with the time of the first frame and the
sample rate. Every other line is a `gap`, with its `offset` and length in
`frames`, a `cause`, and whether the length is `exact` or an estimate.
With `logClock` in the session file, the `start` line also has a `clock`: the
`id` of the clock that drove PipeWire's graph, the `cookie` of that run of
PipeWire, the `position` of that clock at the first frame, and the same moment
in `nanoseconds` of `CLOCK_MONOTONIC`. A release from before this field can't
read a log that has it. It empties a log without gaps, and refuses one with
gaps.

The files have silence in a gap, so audio after a gap keeps its time. The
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
| `outboxFull` | The outbox had no space, or only the space of `keepFree` |
| `outboxFailed` | The outbox refused a write for another reason |
| `recorderStopped` | No recorder was running, or a crash or a power loss took audio that wasn't synced yet. The gap is at most 24 hours long |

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

### Another session's first frame

A recorder with `alignTo` begins later than the session that it belongs to. It
puts silence before its first audio, as a gap at the offset 0 with the cause
`recorderStopped`. The length comes from the `clock` in that session's log:

- PipeWire still has the same `cookie` and the same clock, and its position
  agrees with the time that passed. The length is then the difference of the
  two positions, and the gap is `exact`. A frame in one set of files is the
  same moment as that frame in the other.
- The session's log has an `overrun`. The position doesn't count the frames of
  an overrun, so the length has the log's estimate of them too, and the gap
  isn't `exact`.
- The clock is another one. The length comes from `CLOCK_MONOTONIC`, and the gap
  isn't `exact`.
- PipeWire restarted, or the log has no `clock`. The length comes from the
  machine's clock, and the gap isn't `exact`.

Audio from before that session's first frame isn't saved.

### The log of the notes

[`testdata/notes.jsonl`](testdata/notes.jsonl) has one JSON object on each
line. Each time is `CLOCK_MONOTONIC` in nanoseconds:

| Line | Meaning |
| --- | --- |
| `run` | A recorder started, and found files with this many frames |
| `anchor` | The audio in the files ended with this frame at this time |
| `message` | A MIDI message in hexadecimal, from the port `<instrument>/<port>` |
| `lost` | Something is missing on this port, so what it held is released |

The clock starts again at a reboot, so a time belongs only to the run before
it. The kernel gives each message its time. When a kernel can't, before
Linux 5.14, the message gets the time at which the recorder read it, and
`GET /state` says so. MIDI clock and active sensing aren't saved.

A thread of its own reads the ports and writes this log and the overview. It
writes each message at once, and an anchor with a sync every 2 seconds of
audio, like the audio's sync. While no audio arrives, it syncs after every
2 MiB of the log. **The audio never waits for it.** The thread
that writes the audio only copies numbers into memory for it. When the disk
stalls, the kernel keeps up to 1 MiB for each port. When the outbox refuses
the log, up to 4 MiB wait in memory. What doesn't fit is a `lost` line later.

A device that leaves is opened again every 5 seconds. A line that a power
loss broke is skipped, and `archive` counts it as lost.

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
| `clock` | Which frame of the files belongs to which moment. Absent until this recorder has saved audio |
| `notes` | Each instrument by its name. Absent when the session has none |

| Reason | Meaning |
| --- | --- |
| `Connecting` | No connection to PipeWire yet, or not every channel is linked |
| `ChannelMissing` | The source has fewer channels than a track needs |
| `SignalLost` | The source is gone, or delivered nothing for a second |
| `OutboxLocked` | Another process has the session's directory |
| `OutboxFull` | The outbox has no space. Recording resumes when it does |
| `OutboxReserved` | The outbox has only the space that `keepFree` leaves to another session. Recording resumes when it has more |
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

### The clock in the state

`clock` has the end of the last block that was saved, on PipeWire's clock and in
the files. The player of a song's layers needs it, because that program knows
only the clock ([`PLAYER.md`](PLAYER.md#where-a-take-belongs)).

| Field | Meaning |
| --- | --- |
| `id` | The clock that drives PipeWire's graph |
| `cookie` | The run of PipeWire. After a restart, it has another one |
| `position` | That clock, in frames |
| `nanoseconds` | The same moment on `CLOCK_MONOTONIC` |
| `frame` | The first frame of the files after that moment |

Any other frame has the same distance from `frame` as its position from
`position`. That holds until a line has another `id`, another `cookie`, or another
difference between `frame` and `position`. Such a line comes at once. It follows a
gap whose length the recorder had to estimate, and an overrun of the sound card,
which the clock doesn't count.

### The notes in the state

Nothing in `notes` says anything about the audio, and it changes no other
field. Each line of
[`testdata/state-notes.jsonl`](testdata/state-notes.jsonl) is an example.

| Field | Meaning |
| --- | --- |
| `capturing` | Whether the notes of every port of the instrument are being saved |
| `reason` | Why not. Absent while `capturing` is true |
| `message` | The same for a person. While `capturing` is true, a warning that the kernel gives no times |
| `count` | The notes that were struck since the session began |
| `lost` | How many times something was lost: a port left, a buffer was full, or a byte was missing |

| Reason | Meaning |
| --- | --- |
| `Starting` | The recorder hasn't opened the ports yet |
| `PortMissing` | A port has no claim, or its device isn't there. The other ports are saved |
| `PortFailed` | A device refused to open, or failed a read. The other ports are saved |
| `OutboxFull` | The outbox has no space for the log |
| `OutboxFailed` | The outbox refused the log for another reason |
| `Failed` | A fault of the recorder ended the part that saves notes |
| `Stopped` | The recorder is ending |

A new `count` alone sends no line. The next line has it.

## `GET /levels`

The answer is a stream of JSON lines like that of `GET /state`, with a
line every 50 ms. Each line of
[`testdata/levels.jsonl`](testdata/levels.jsonl) is an example of one.

`at` is the time of the line, as `CLOCK_MONOTONIC` in milliseconds.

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

`rms` has the mean of the squares of each track since the previous line, in
dBFS too. A sine at full scale has -3.0. It comes from the thread that writes
the files, a cycle or two later than the peak. So it's empty while no audio
is being saved, and while that thread is more than a second behind.

The peaks come from PipeWire's callback, before the audio goes to memory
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

## `GET /overview`

The answer is one JSON document about the whole session until now, with one
value for each second. [`testdata/overview.json`](testdata/overview.json) is
an example.

| Field | Meaning |
| --- | --- |
| `from` | The first second, which is always 0 |
| `tracks[]` | `name`, and `peaks` and `means` with a value for each second |
| `instruments[]` | `name`, and `channels[]` with each MIDI `channel` that had a note |
| `channels[].seconds` | `[second, [[note, milliseconds], ...]]` for each second in which a key was down, with the time that it was down |
| `gaps` | `[second, seconds]` for each stretch in which a second misses some audio |
| `until` | Absent, unless the overview has no space for this second and the ones after it |

A level is `null` for digital silence, and for a second without audio. A
second in which one recorder ended and another began has the louder of their
two means. A key that a pedal holds isn't down. A key that was struck counts
for at least 1 ms. The newest second isn't complete yet.

The seconds count from the first frame, with the gaps. A gap at the end shows
once there is audio after it. When a sync of the outbox fails, the files lose
the audio since the last sync, and the overview loses it too.

The overview has space for 36 hours of 32 tracks, or 12 days of 4, and for a
million notes, where a note counts once for each second. Ten notes at a time
for 12 hours are 432,000, and about 4 MB of the document. `until` says when
that was too little, and the archive has everything.

At most 16 clients can read the overview at one time. A recorder that starts
again restores it from the outbox. A crash loses at most the last 2 seconds.

## `GET /clocks`

The answer is one JSON document with [the clock in the state](#the-clock-in-the-state) for
each second until now. A client that didn't read the state for a while finds out here where
in the files sound is missing. [`testdata/clocks.json`](testdata/clocks.json) is an example,
in which the files miss 20 milliseconds of the last second.

| Field | Meaning |
| --- | --- |
| `clocks[]` | `[nanoseconds, frame]`, as in `clock`, with the oldest one first |

Two entries are at least half a second apart. There is none for a time in which no audio
was saved, and none for a second in which the outbox was so slow that a state came late.
The gap log doesn't have the same: a loss of less than 100 milliseconds is no gap, because
nothing tells it from a cycle that came late.

The recorder has space for 4 hours, and then the oldest ones go. It keeps them only in
memory, so after a restart it knows only what came since. At most 16 clients can read them at
one time. A recorder from before `GET /clocks` answers with status 404.

## `GET /notes`

`listen` serves only this. `LISTEN_PORTS` names the ports, and the
variables with their devices, as in `keys=MIDI_DEVICE_KEYS,pads=MIDI_DEVICE_PADS`.
When a variable isn't set, the program ends with status 2.

The answer is a stream of JSON lines. Each line of
[`testdata/listen.jsonl`](testdata/listen.jsonl) is an example. A line comes
when something changes, at most 50 times a second, and at least once a
second. Every time is `CLOCK_MONOTONIC` in milliseconds.

| Field | Meaning |
| --- | --- |
| `now` | The time of the line |
| `ports[].connected` | Whether the device is open. A virtual cable stays open when the keyboard at its other end leaves |
| `channels[].channel` | A MIDI channel that had a message, from 1 |
| `channels[].notes` | `[note, velocity, start, end]` for every note that sounded since the line before. `end` is `null` while it sounds |
| `channels[].controllers` | The last value of each controller that was heard |
| `channels[].bend` | From -1 to 1 |
| `channels[].program` | The last program change, or `null` |

A note that sounds is in every line, so a line that a client skips loses no
note off. While the damper pedal (controller 64) is down, a released note
goes on, and it ends with the pedal. "All notes off" releases every key, and
"all sound off" ends every note at once. A port that leaves or loses a byte
ends its notes, and its controllers are unknown again.

Each client gets every note, however fast it reads. The listener keeps up to
8192 ended notes of a channel for the slowest client, which then misses the
oldest. The server closes the connection of a client that takes nothing for
10 seconds. At most 16 clients can read at one time.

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

### The overview in the archive

`archive` copies `overview.jsonl` too, for a program that shows an old session at
once. [`testdata/overview.jsonl`](testdata/overview.jsonl) is an example, and has
these lines:

| Line | What it has |
| --- | --- |
| `tracks` | For one `second`, the `peaks` and `means` in dBFS. They are in the order of `tracks` in `session.yaml`. `null` is silence |
| `notes` | For one `second`, `instrument`, and MIDI `channel`, each note that was `down` and for how many milliseconds |

A later line replaces an earlier one for the same second. The last line can be cut
off after a crash, so skip one that you can't read. The file can end before the
session does, and a session from before this release has none. When the copy fails,
the log says so, and the session is archived all the same.

### The MIDI files

After the tracks, `archive` writes `<instrument>.mid` for each instrument. It
makes the file from the log of the notes, reads it back from the archive, and
renames it, as it does with a track. An instrument that nobody played has a
file without notes. The file goes to the archive while it's made, so the memory
doesn't grow with the session. For that, `archive` reads the log several times.

- The format is 1, and one tick is one frame of the audio. At 48 kHz, a
  quarter note has 24000 ticks at 120 beats per minute. At higher rates the
  tempo is higher, because the format has no more ticks. The tempo is
  constant, so the notes line up with the tracks without a tempo map.
- There is a track for each port and MIDI channel, such as
  `keys 1: Warm Piano`, and one for the messages of a port that have no
  channel. Each track ends with the audio.
- The frame of a message is between the two anchors around it. So it follows
  the drift between the interface's clock and the machine's.
- A note or a pedal that is held ends where its run of the recorder ended, or
  where something was lost.
- An All Notes Off that ends no note isn't in the file. The bass of
  `midi-operator` sends one in each bar.
- A note that came while no audio was saved isn't in the file. The report has
  their number.

**A fault of the notes never holds up the audio.** The tracks come first. What
happens then depends on whether another run can save more:

| Fault | `complete` | What the run does |
| --- | --- | --- |
| There is no log | true | Makes no MIDI file. `notes` in the report has the reason `Missing` |
| The outbox can't read the log, as after an I/O error | false | Leaves the log in the outbox, and has `notes.jsonl` in `failed` with `OutboxFailed` |
| The archive doesn't take a file | false | Leaves the log in the outbox, and has the file in `failed`, like a track |
| The log has broken lines | true | Makes the MIDI file of every other line, and copies `notes.jsonl` to the archive beside it |

When `complete` is false, a later run can finish. By then the tracks are in the
archive and gone from the outbox. The log goes only after `session.yaml` has
the hash of each MIDI file.

A broken line counts in `lost` for every instrument, because nobody knows whose
it was, and `message` has the number of them. The archive also gets the log
when the format can't have the audio's sample rate, and `reason` is then
`CopyFailed`.

A later run compares the whole file with that hash. When somebody edited or
deleted it, the report says so in `notes`, and `complete` stays true, because
no run can bring it back.

A `notes.jsonl` in a session whose session file has no instruments is an
`UnknownFile`, because deleting it would lose the notes.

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

A session with instruments has `instruments` after its tracks, as in
[`testdata/session-instruments.yaml`](testdata/session-instruments.yaml).
`notes` is the number of notes in the MIDI file, and `lost` is how many times
the recorder lost something. An instrument without a MIDI file has no `file`,
and none of the numbers.

A session with a clock has `tempo`, as in
[`testdata/session-tempo.yaml`](testdata/session-tempo.yaml). The first entry is the
first bar that begins in the files. The next beats follow from an entry until its
`endOffset`, where the clock stopped, or until the next one: beat `n` after it is `n * sampleRate * 60 / beatsPerMinute` frames later. An entry
from after the last frame isn't there, and neither is such an end.

The files of a song have more, as in
[`testdata/session-play-along.yaml`](testdata/session-play-along.yaml).
`alignedTo` has the `uid` of the session, and `exact`. It's true when every
frame is known to be at its place, because each gap of the song and of the
session is `exact`. Otherwise some of the audio can be a few milliseconds
away from its place. `archive` reads the session's gaps from the `session.yaml`
in the directory above, so archive the session first. Without that file,
`exact` is false. Each entry of `without` has its `offset`, like a marker, and a
time from before the audio has the offset 0.

A session with takes of a song has `song`, as in
[`testdata/session-layers.yaml`](testdata/session-layers.yaml). An audio workstation
can place each take with it: `offset` is where the take starts in its `files`, and
`at` is where it starts in the song.

A session whose chords somebody asked for has `chords`, as in
[`testdata/session-chords.yaml`](testdata/session-chords.yaml), with the size and the hash of
`chords.yaml`. See [The chords in the archive](#the-chords-in-the-archive).

### The chords in the archive

`recorder name-chords` writes `chords.yaml` beside the tracks after `archive` is
done, and then `archive` runs once more. [`testdata/chords.yaml`](testdata/chords.yaml) is an example.

| Field | What it has |
| --- | --- |
| `recording`, `uid`, `sampleRate`, `frames` | The same as in `session.yaml` |
| `model` | The name of the net that found the chords. A file without it comes from the arithmetic alone |
| `inputs[]` | `name` in the `Studio`, the `tracks` that were heard together as one sound, and `chords` |
| `chords[]` | `offsetFrames` and `lengthFrames` in samples, `offset` and `length` as in `session.yaml`, and the `chord` |

The chords of an input are in the order of their places and never overlap. Where a name wasn't sure, there
is none.

`archive` lists the file in `session.yaml` and in the report whenever it finds one with the
session's `uid` in its first 4096 bytes. It hashes the file as it is in the archive, so an edit of it is no
fault. A file that it can't read, or that belongs to another session, is only in the log, because the
chords can be found again in the tracks.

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
its messages are cut first, and then `archived`, `notes`, and `failed`. The
other fields never change. So take the outcome from `complete`, and not from the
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

A session with instruments has `notes` too, as in
[`testdata/report-notes.json`](testdata/report-notes.json), with one entry
for each `instrument`:

| Field | Meaning |
| --- | --- |
| `count` | The notes in the MIDI file |
| `lost` | How many times the recorder lost something |
| `reason` | One of the reasons above, when the archive has no MIDI file, or not the one that a run put there |
| `message` | The same for a person. Without a `reason`, what the file doesn't have |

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
libclang, but no daemon. The recorder, the tuner, and the chord finder call PipeWire through the crate
`../hearing`, whose `src/capture.rs` no test covers. So run `smoke/run.sh` after a change
to it.
The player calls PipeWire through the crate `../playback`, which the splitter uses
too. Run `smoke/play.sh` after a change to that crate or to `src/player/`.
The script records a known signal through a real PipeWire in containers,
and compares every sample. No test opens a real MIDI device: a FIFO stands in
for it, with the frames that the kernel makes. From the repository's root:

```sh
docker buildx bake audio-operator recording-operator-recorder --load
```

The script's third argument is the `audio-operator` image, because the
recorder's own image has only PipeWire's client library. The `smoke`
stage of the `Dockerfile` has the program that plays the signal, the virtual
mixer, and `pw-cat`. Build it with the same contexts and arguments as the
`recorder` stage:

```sh
docker buildx bake recording-operator-recorder --load \
  --set recording-operator-recorder.target=smoke \
  --set recording-operator-recorder.tags=recorder-smoke
recording-operator/recorder/smoke/play.sh <recorder image> recorder-smoke <audio-operator image>
```

`smoke/conduct.sh` takes the same three images. Run it after a change to
`src/conductor/`. It prints how far each tick is from its frame, with cycles of
several lengths.

`smoke/play.sh` plays clicks and layers with `recorder play` through a virtual mixer
while `recorder record` records them. It prints how far each sound is from the
place that the anchors give, the round trip that `recorder measure` finds, and the
memory and CPU of a song with 8 layers. The virtual mixer has a cable of exactly
50 ms and a clock for each side.

`smoke/notes.sh` runs a recorder without tracks beside a session, and kills it once. It
prints how far each note in the MIDI file is from the time at which it was played. Run it
after a change to `../hearing/src/capture.rs`.
