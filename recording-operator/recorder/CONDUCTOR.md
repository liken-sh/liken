# `recorder conduct`

`recorder conduct` sends a MIDI clock at the speed of an audio interface, so that
sequencers and drum machines play in time with recorded layers. The messages are the
ones of [`MidiClock`](../../midi-operator/plans/completed/02-a-clock-and-sequencers.md).
When it has a chord loop, it also says the chords of each bar ahead of time.

`recording-operator` runs it in a pod of its own, with the claims for the mixer's
`Sink` and for the `Destination` of a `MidiClock`. A second container of the pod,
`follow-clock` (in [`control/`](../control/)), watches the `Recorder` and says when to start and how fast. This program
has no token for the API server. The files `testdata/conduct-*` are examples of
everything that passes between the two, and the tests of both sides use the same ones.

## The command

`recorder conduct` runs until `SIGTERM`. It then sends Stop at once, and ends.

| Variable | What it is |
| --- | --- |
| `PIPEWIRE_NODE`, `PIPEWIRE_REMOTE` | The name of the `Sink`'s node, and the path of PipeWire's socket. The claim for the `Sink` sets both |
| `MIDI_DEVICE_CLOCK` | The path of the raw MIDI device. The claim for the `Destination` sets it, when its request is named `clock` |

The one flag is `--socket PATH`, the path of the Unix socket. The default is
`/run/conductor/clock.sock`, and the pod mounts an `emptyDir` at `/run/conductor` in both
containers.

| Exit status | Meaning |
| --- | --- |
| 0 | It was stopped |
| 1 | The socket can't be created |
| 2 | The command line is wrong, or a claim is missing |

A `Sink` or a MIDI device that is gone doesn't end the program. It ends the clock, and
the next start tries again.

## The socket

`recorder conduct` listens, and `follow-clock` connects. Each side sends one JSON object
in each line, of at most 4096 bytes from `follow-clock`. When the connection ends, the
clock goes on as it is. So `follow-clock` can restart, connect again, and read what runs.

### What `follow-clock` sends

[`testdata/conduct-commands.jsonl`](testdata/conduct-commands.jsonl) has an example of
each line.

| `do` | What happens |
| --- | --- |
| `start` | The clock starts, with one bar of count-in. While it runs, a `start` does nothing. With `"listen": true`, the [count-in has no end](#a-count-in-without-an-end) until an `enter` |
| `enter` | Bar 1 begins at a beat of such a count-in |
| `change` | Another tempo counts from the next beat, and another meter from the next bar, with its tempo. When a change comes in the last tick of a bar, its meter waits for one bar more, because the followers have the meter of the next bar already |
| `stop` | The clock stops at the end of the bar, or at once with `"now": true` |
| `loop` | These are the chords from now on, for the run that plays and for each later one. The line has the whole loop, and without `bars` and `learn` there is none |

| Field | What it is |
| --- | --- |
| `listen` | `true` in a `start` whose count-in waits for somebody who plays |
| `beat` | In `enter`, the beat with which bar 1 begins, from 1 at the first beat of the count-in |
| `run` | A name for this start, which is the `startAt` of the `Recorder`. A `start` with the `run` that the state has does nothing, so it can be sent again after a new connection |
| `beatsPerMinute` | From 40 to 480. It counts the beats of the meter, so it counts eighths in 6/8 |
| `beats`, `unit` | The meter: 1 to 32 beats, and the unit 2, 4, 8, or 16 |

`change` has `beatsPerMinute`, `beats`, and `unit`, always together. `enter` has `run` and
`beat`. This program doesn't know the time of day, so `follow-clock` decides whether a
`startAt` is too old.

| Field of `loop` | What it is |
| --- | --- |
| `bars[]` | The chords of each bar, at most 32 bars. Each bar has no chord, when the one before goes on, or one, or two. A chord is `[root, bass, third, fifth, seventh]`: the first two from 0 for C to 11 for B, and the others in half steps above the root, with 0 for a note that the chord doesn't have |
| `begins` | The `run` and the number of the `bar` that is the first one of the loop. In any other run, that's bar 1 |
| `learn` | The loop that somebody teaches: its `run`, its first `bar`, its `length`, and `heard[]` with its first bars as in `bars[]`. From its first bar on, it takes the place of `bars`. When its first round is over and nobody heard a chord, `bars` goes on in its old place |

The names of the chords and `spec.clock.loop.off` stay with `follow-clock`. It sends a `loop`
before a `start` and after each change, and also after a new connection when the state has
`loop`. The same loop again changes nothing that the followers hear. A lone array for each
chord keeps the longest loop below the 4096 bytes of a line.

A line that isn't one of these changes nothing. The answer is one line with `refused`,
which says why, and `do` with the command of that line. `do` is absent when the line has none
that the program can read. A refused `loop` says nothing about a `start`. An `enter` for
another run than the one in the state, or than the last `start` of the connection, is refused
too.

### A count-in without an end

Somebody who teaches a loop plays when they are ready. Until then, each beat of the count-in
is a bar of its own on the cable, with a Time Signature of one beat and the Bar Marker 0. So
the click ticks each beat in the same way, drums and bass wait, and bar 1 can begin at any
beat. Nothing goes out about the chords meanwhile.

`enter` ends it. With the last tick before its `beat` go the Time Signature of the real
meter, the Bar Marker 1, and Start, and the chords of bar 1 go out a beat earlier, as at any
other start. So that `beat` can be no earlier than the one after the next. Otherwise bar 1
begins a whole number of bars later, by the meter that somebody asked for last. The first
`enter` of a run counts, and a later one does nothing. In a run with a usual count-in, it
does nothing either.

`stop` ends such a clock with the beat. `change` works as usual, and the number of beats is
for bar 1. After an hour, the clock stops with the reason `NobodyPlayed`.

### What the conductor sends

The state comes in one line as soon as a client connects, after each change, at the
first tick of each bar, and every 10 seconds.
[`testdata/conduct-state.jsonl`](testdata/conduct-state.jsonl) has an example of each.

| Field | What it is |
| --- | --- |
| `state` | `stopped`, `starting` while the stream to the `Sink` opens, `running` from the first tick on, or `stopping` until the end of the bar |
| `run` | The last `start`, also one that failed |
| `reason`, `message` | Why the clock isn't running, when nobody stopped it. Absent otherwise |
| `loop` | `true` when the program has a chord loop. Absent otherwise, as after a restart |
| `beatsPerMinute`, `beats`, `unit` | What plays, and not what somebody asked for. Absent before the first tick of a run. In a count-in without an end, `beats` is the one that bar 1 gets |
| `bar` | The bar that plays, or the last one: its `number`, and the `position` and `nanoseconds` of its first tick. The count-in is the bar 0 |
| `listening` | Is there while the count-in has no end. Its `beat` is the one that plays, from 1. The state comes at the first tick of each beat then, and `bar` has the place of that tick |
| `changes[]` | Each start, and each beat from which on the tempo, the meter, or the clock of the `Sink` was another one: `run`, `bar`, `beat` from 1, `position`, `nanoseconds`, `sampleRate`, `beatsPerMinute`, `beats`, and `unit`. The newest is the last, and only the last 1,000 are there |
| `changes[].newClock` | `true` when the clock of the `Sink` began anew. Values of `position` before and after this entry have nothing to do with each other. Absent otherwise |
| `changes[].listening` | `true` for an entry in a count-in without an end. Its `bar` is 0, its `beats` 1, and its `beat` counts from the first beat of the count-in. Bar 1 always has an entry after it, with the real meter. Absent otherwise |
| `changes[].end` | `true` in the entry for the end of a run, which has only `run`, `end`, `position`, and `nanoseconds`. Absent in every other entry |

`position` is a frame on the clock of the `Sink`, and `nanoseconds` the same moment on
`CLOCK_MONOTONIC`. Both are the moment at which the tick goes out. Every other tick of a
run follows from the last entry before it, with the bars and the beats. With `n` ticks
between the two, and `96 / unit` ticks in a beat:

```
position + round(n * sampleRate * 60 / beatsPerMinute / (96 / unit))
```

The inputs of the interface have a clock of their own in PipeWire. So
to find a place in the files of a session, compare `nanoseconds` with the
[`clock` of the recorder](README.md#the-clock-in-the-state). That is exact only for two
moments close to each other. For an older entry, take the `bar` of the newest line,
and count back with the difference between the two values of `position`. That works back to
the last entry with `newClock`. An entry of an earlier `run` can come from a program that
ended, so count over the start of a run only when `position` and `nanoseconds` say the same
time between the entries before and after it.

The files can have less sound than the time that passed, because the interface was silent
before a `newClock`. The bars after that entry are then at another place in the files than
the beats say, so take the place of the entry itself.

Each run that had a tick has one more entry, when it ends:

```json
{"run":"2026-12-29T20:14:07Z","end":true,"position":62640000,"nanoseconds":1295010020000000}
```

The run has no tick at `position` or after it. For a stop at the end of a bar, that is where
the next bar would begin. For a stop at once and for a fault, it is the moment of the Stop, or
the first tick that didn't go out when that is earlier. `position` is on the same clock as
the entry before. The entry comes with the state `stopped`. An end counts among the last
1,000, and a run whose first entries are gone can still have its end. When the program is
killed, its last run has none.

The list is empty after a restart of the program.

| `reason` | What happened |
| --- | --- |
| `SinkMissing` | The `Sink` gave no clock within 6 seconds of the `start`. It never starts later. The message names the node |
| `SinkLost` | The `Sink` is gone, or its clock said nothing for more than 0.5 seconds. The message names the node |
| `DeviceFailed` | The MIDI device didn't open, or refused a message |
| `DeviceFull` | The MIDI device takes no more, because a follower doesn't read it |
| `Late` | The machine gave the program no time for half a second |
| `NobodyPlayed` | A count-in without an end went on for an hour |
| `Ending` | The pod ends |

Every end sends Stop, unless the MIDI device is gone.

## What goes out

1. Time Signature and Bar Marker of the bar 0, and 20 ms later its first tick.
2. 24 ticks in each quarter note. In one write with the last tick of a bar go the Time
   Signature and the Bar Marker of the next one, and before the bar 1 also Start. In a
   [count-in without an end](#a-count-in-without-an-end), each beat is a bar.
3. Stop, where the first tick of the next bar would be. The bar has no Bar Marker then.

4. With a chord loop, the
   [message about a bar](../../midi-operator/docs/content/docs/reference/clock-messages.md#the-chords-of-a-loop),
   after the first tick of the last beat before that bar. Half a beat later comes the one for the
   bar after it.

After the bar 8190, the Bar Marker says "running, bar number unknown", because MIDI has no
higher number. Such a bar has no message about its chords either.

### The chords of a bar

`src/conductor/chords.rs` says what a bar has, from its number alone. `src/conductor/prompter.rs`
remembers what the followers know about the bar that plays and the next two. After each tick
it compares the two, and says one bar again when they differ. So a new loop, a new meter,
`off`, and a loop that comes back all work in the same way.

The ticks never wait for such a message on the way out. It is a `write` of its own, after the
tick's. On a real MIDI cable it takes 8 ms, though, and a tick that comes in the meantime waits
in the cable. So the program sends none:

- in the tick that has the Bar Marker of the next bar, and none within 9 ms of it or of another
  message about chords
- when the next tick is due in less than 9 ms, or in less than half a tick when ticks are
  closer together than that. After a pause of the machine, the late ticks go out first
- about a later bar while the clock stops at the end of this one

Above about 310 quarter notes per minute, two ticks are closer together than the message is
long, on a real cable. The tick after it is then late by up to 3 ms at 480, as it is after the
Time Signature and the Bar Marker of each bar. A virtual cable has no such limit.

The second chord of a bar begins at the beat after its middle: beat 3 of 4 and of 3, and beat
4 of 6 and of 5. A bar of one beat has only the first.

## How it keeps the time

The stream to the `Sink` is silent, and open only while the clock runs. It is in no group
with the `Source`, because a session would get a gap otherwise. In each cycle, PipeWire
says which frame the interface is at, and at which time. The program follows that slowly,
counts on from it, and sleeps until the time of the next tick. So the ticks don't wait
for a cycle, and the length of PipeWire's buffer adds nothing to them. A thread of
PipeWire that wakes up late moves them by about a hundredth of its delay.

The sound that a program plays into the same frame leaves the interface one buffer
later. The conductor doesn't add that, because it differs between the programs. It is
the same for every tick.

A tick that is late goes out at once, and none is left out. When the `DeviceClass` of the
claim for the `Sink` allows realtime priority, the thread that sends has `SCHED_FIFO` 10,
so it runs before every program with an ordinary priority. That is below PipeWire's
threads. Otherwise, the thread has an ordinary priority too. The log says which.

While the clock runs, the thread that sends waits for no lock of the other threads. When a
client sends a command, or a reader takes the state, at the time of a tick, the tick goes
out and the command or the state follows some milliseconds later.

A break in the sound doesn't stop the band. The interface can lose a stretch of sound,
or PipeWire can give the `Sink` another clock or another rate, or the stream can be gone
for up to 0.5 seconds. The ticks then go on by time, so the next one comes when it would
have come. Meanwhile the program measures the new clock, for a quarter of a second as at
the start. From the next beat on, the ticks count its frames, and that beat gets the
entry with `newClock`. Until then, `position` counts on from the clock before the break,
and `nanoseconds` is right all the time. A break is at least 2 ms in 4 cycles in a row. The
program follows a smaller one slowly, without an entry.

On 2026-12-29, `smoke/conduct.sh` ran on a laptop that also compiled other programs. It has
a timer as the interface's clock and a FIFO as the cable. A Python program read the time of
2,736 ticks for each length of PipeWire's cycle. These are the times between a frame and
its tick, with the wait of that program in them:

| Cycle | Median | 99% are below | Most |
| --- | --- | --- | --- |
| 64 frames | 0.08 ms | 0.21 ms | 3.3 ms |
| 256 frames | 0.09 ms | 1.25 ms | 3.4 ms |
| 1024 frames | 0.09 ms | 0.22 ms | 0.6 ms |
| 2048 frames | 0.09 ms | 0.23 ms | 1.1 ms |

With 6 programs that kept its two processors busy, the median was 0.08 ms and the most
1.4 ms. The first tick came 0.3 seconds after the `start`, because the program measures
the clock first, for a quarter of a second and at least 8 cycles.

The same check breaks the sound in the middle of a bar: it replaces the interface's
clock, stops PipeWire for 0.2 seconds, and replaces the `Sink`. In each case all 864
ticks came, and none was more than 5 ms from its time.

On 2026-12-30 it ran three times without and three times with a chord loop that changed in
each bar, for 30 seconds each, while the laptop compiled other programs. These are the times of
the program itself, from its log:

| Beats per minute | Messages in a run | Mean without and with them | Most without them | Most with them |
| --- | --- | --- | --- | --- |
| 40 | 15 | 0.02 to 0.03 ms, the same | 0.06 to 3.7 ms | 0.03 to 0.3 ms |
| 120 | 55 | 0.02 to 0.03 ms, the same | 0.1 to 0.8 ms | 0.1 to 0.2 ms |
| 480 | 235 | 0.03 to 0.05 ms, the same | 0.3 to 0.4 ms | 0.2 to 1.1 ms |

We haven't measured it on a sound card or through a virtual MIDI cable yet.
