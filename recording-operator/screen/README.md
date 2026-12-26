# `studio-screen`

`studio-screen` shows whether a studio is being recorded, on a monitor that
someone with an instrument can read from across the room.
`recording-operator` runs it beside `control`, in the pod of a `Recorder`
that has a `spec.screen`. `control` watches the cluster and the space bar,
and this program draws what `control` serves. It has no input, no Kubernetes
access, and no audio.

[Plan 01](../plans/completed/01-a-screen-with-a-space-bar.md) has the design
of both.

## What it shows

| State | The border | The page |
| --- | --- | --- |
| Ready, quiet | None | The mixer inputs, the instruments and their sounds, and what became of the last session |
| Ready, playing | None | Live levels, notes and pitches, and the reminder that nothing is being saved |
| Ready, and no session can start | None | The words Not ready, why, and what to do. There is no hint about the space bar |
| Ready, and `control` asks for a dark screen | None | Nothing. Every pixel is black |
| Starting | A thin pale line | That no audio has been saved yet |
| Recording | Solid red | The session clock, the take, gaps and live rows |
| Interrupted | Solid amber | The reason, and the length so far |
| Stopping | Dashed red | That the room may still be recorded |
| Unknown | Dashed amber | Whether a session may be running, and why the screen can't tell |

A solid border is certain and a dashed one isn't. The state is always
written out too, so nobody has to tell the colors apart.

### Reading the rows

During a sound check, play a note or bring an input above -60 dBFS. When
`control` sends live readings, the table gives way to grey rows. It comes
back after 30 seconds without music. Grey audio is unsaved. Levels from the
mixer stay grey, even while stopping. Once recording begins, a line
separates the sound check from the saved audio in green. Stopping before
the first sample leaves the sound check alone.

The session clock counts recorded time. When you join a running session,
the next report from the recorder can correct both the clock and the
start of the time axis. The take clock counts from the first peak above
-50 dBFS, pauses in silence and starts a new take after eight quiet
seconds. It doesn't split the recording.

The left column shows the session so far. The right one shows the last
11 seconds on a 1920 × 1080 panel. Both use wall time. A labelled amber
band marks a gap in the recording. A break in the stream leaves blank
space where the screen has no readings. A stereo pair has its left channel
above the line and its right below. The darker trace shows the peak, the
lighter one the mean power over 150 ms. With peaks alone there is one trace.

The meter rises at once and falls 20 dB in 1.5 seconds. A mark and a
number hold the highest peak for two seconds. Below -60 dBFS the number
becomes `–`.

- **Silent** lists inputs never heard since the last session ended. Check
  this list during sound check and again when it lights up for the first
  30 seconds of recording. An unplugged microphone can be on this list.
- **no signal** in amber means a previously heard input stayed below
  -80 dBFS for ten seconds. Check its cable, phantom power and mute.
- **CLIP** on red means a peak reached -0.1 dBFS in the last ten seconds.
  Red marks remain on the saved sound and beside the meter.
- **keys, but no sound** means a key was down for two seconds without
  sound above -60 dBFS from its instrument.

A bracket groups an instrument's notes with its sound. The recorder can
save the sound even when it can't save the notes. An amber message names
each affected instrument. Its live notes stay grey like the sound check
and the session column keeps only the notes that were saved.

Each part gets a staff when it first plays. Bright notes are held, thin
tails show sustain, and the ticks at the right show pan and level. In a
crowded session the wheel and pedal lanes disappear first. If some parts
have to share space, the title gives the count. A newly played part can
replace one that has rested for 30 seconds.

### Reading the pitch

With a tuner, an input that holds one note for half a second gets a staff
above its sound, on Ready and during a session. This alone also brings the
live rows on Ready.

- **The trace** runs along a middle line, which is the nearest note in tune.
  Above it the pitch is sharp and below it flat. The faint band is 2 cents
  wide on each side, and the other lines are at 10, 20 and 50 cents. The
  scale is wider near the middle, where a player corrects the last cents.
- **Each new note** starts again at its own middle line, with its name above
  it when there is room. After a note of half a second or more, its mean
  stands beside its name, without the attack.
- **The large name** at the left is the note now, with the cents and the word
  `flat`, `sharp` or `in tune`. The number is the mean of the last 0.4
  seconds, so a vibrato is read at its middle. It changes at most four times
  a second.
- **In tune** means within 2 cents, and it lasts until the number would be 3.
  The word then stands on a light plate. The bar at the end of the trace,
  which is as long as the note is off, becomes a level line.

When the note ends, the name dims. It goes after 8 seconds, and the trace
moves on to the left. The session column has no pitch, because the recorder
doesn't save it. All names have sharps and no flats.

The end of the trace is dim where the sound wasn't saved, for example while a
session stops. An amber band hides it like everything else in a gap.

The staff takes what height the other rows can spare. At most three inputs
have one. When there is no room, the name and the cents stand at the left end
of the sound in the row, and no input loses its row. An input that gets a
staff keeps it for the session, but another one can take its place after 30
seconds without a note.

`A4 = 440 Hz` at the foot is the pitch that the notes are measured against.
When the tuner can't listen, a grey line at the foot says why.

## The stream

The program reads `GET http://127.0.0.1:8081/screen`, which answers with one
JSON object on each line. Each line is the full picture. `testdata/` has an
example of every state, and the tests of both programs read those files.

| Field | Meaning |
| --- | --- |
| `state` | `ready`, `starting`, `recording`, `interrupted`, `stopping`, or `unknown` |
| `now` | Milliseconds on control’s monotonic clock, also used for the start and end of notes |
| `live` | Enables the live rows between sessions |
| `studio` | The name of the `Studio` |
| `message` | Why the state is what it is, or a warning. It can come with any state |
| `dark` | `true` asks for a black screen. It comes only with `ready`, and never with a `message` |
| `session.name` | The name of the active `Recording` |
| `session.seconds` | The length of the session. The screen counts on between lines while the state is `recording` |
| `session.gaps` | How many times audio was lost |
| `session.free_seconds` | How long the disk will last at this rate, available only during a session |
| `tracks[].number` | Input number on the mixer |
| `tracks[].name` | The name of a track, in the order of the session |
| `tracks[].peak` | The highest level since the line before, in dBFS |
| `tracks[].rms` | Mean power since the previous line in dBFS |
| `instruments[]` | Each instrument's `name`, return `tracks`, `connected` flag, `playedFrom` ports, `selection` and patch `bank` |
| `instruments[].saving` | `true` while the recorder saves this instrument's notes. A missing field means `false` |
| `instruments[].parts[]` | Performance part `number`, MIDI `channel`, `patch`, `bank`, `drums`, `level` and `pan`. Omitted in Patch mode |
| `instruments[].channels[]` | MIDI `channel`, `notes` as [key, velocity, start, end] with a null end while held, `controllers` by number and `bend` from -1 to 1 |
| `tracks[].pitch.note` | The MIDI number of the nearest note, 69 for A4. `tracks[].pitch` is absent while the channel has no clear single pitch |
| `tracks[].pitch.cents` | How far the pitch is above that note, from -50 to 50 |
| `tracks[].pitch.hertz` | The pitch. The screen doesn't show it |
| `tuner.state` | `starting`, `listening`, or `failed`. The field `tuner` is absent when the `Recorder` has none, and with the state `unknown` |
| `tuner.reference` | The pitch of A4 in hertz |
| `tuner.message` | Why the tuner can't listen. It comes only with `failed` |
| `last.state` | `saving`, `saved`, `failed`, or `empty` |
| `last.directory` | The directory of that session in the archive |
| `last.message` | Why that session isn't in the archive. It comes with `failed`, and with `saving` when something went wrong |
| `unsaved` | An older session, with the same fields as `last`. Its `state` is `failed`, or `saving` with a `message` |

The screen pairs adjacent inputs named `X-left` and `X-right` and the
two returns of an instrument. It uses the parts supplied by control and
assumes a pitch bend range of two semitones each way. Patch changes are
visible only when the screen witnessed the change.

On connection with a session, when its name changes, and when the gap
count changes, the screen requests `GET /overview` beside the
stream. It merges only a matching `session`. Track `peaks` and `means` start
at second `from`. Each instrument channel lists `seconds` as a second
number and pairs of key and milliseconds down. Gaps give the start and
duration in seconds. `control` also sends the markers of a session, which
the screen doesn't show.

The lines fill in the time since the overview. The screen keeps up to
12 hours of per-second history, with finer audio detail for the first
five minutes it observes from the start. After a restart those minutes
can look coarser. Without an overview the live rows take the whole width.
With older control the screen uses arrival times, shows all recording
inputs and keeps the table on Ready.

An absent field means that there is nothing to say. A track has no `peak`
when nothing is being measured. An explicit null peak means silence.
A `ready` line that has a `message` and no
`tracks` is from a studio that can't start a session, for example because the
mixer is off. The screen then says Not ready and leaves out the hint about
the space bar.

`last` is always the newest session that is over. `unsaved` is there when an
older one isn't in the archive because of a fault. When there are several,
`control` sends one that needs a person before one that is tried again, and
the newest of those.

| `last.state` | The screen says |
| --- | --- |
| `saving` | That the session is being saved. With a `message`, that it isn't saved yet, and the message, which starts with the time of the next try when there is one |
| `saved` | The directory beside Ready |
| `failed` | That the session needs help, and the message |
| `empty` | That the session has no audio |

With `unsaved`, both sessions are on the page:

- When nothing is wrong with `last`, the sentence is about `unsaved`. The
  heading says what became of `last`: that it is saved, that it is being saved,
  or that it has no audio.
- When `last` has a fault too, the sentence is about `last`. A short one after
  it says that an older session isn't saved either, and names its directory.

An older screen ignores `unsaved` and says only what became of `last`. An
older `control` never sends it.

A screen that doesn't know a `last.state` says nothing about the session, so
an older one shows only Ready for `empty`. It also ignores the `message` of
`saving`.

Long messages get smaller, wrap to a second line and then lose their end.

`control` decides when the screen is dark, and the rest of a dark line is
still the full picture. During an update, the two programs can be of
different versions, and the screen is then lit. An older screen ignores
`dark` and shows Ready, and an older `control` never sends it. The screen
also ignores `dark` in a line with another state or with a `message`. A
dark screen lights up for Unknown like any other, so it is never black
because the stream ended.

The screen ignores a field that it doesn't know. It also ignores a `tuner`
or a `pitch` that makes no sense, because no audio depends on them. It shows
Unknown in each of these cases, and never the state of an old line:

- The line has a `state` that it doesn't know, or it can't read the line.
- The line contradicts itself: a `ready` line that has a `session`, or a
  `recording` line that has none.
- The stream ended or didn't open. It tries again every half second.
- No line has arrived for 5 seconds. `control` has to repeat its line at
  least every second when nothing changes.

The first reason stays on the screen until the next good line. A line can be
at most 1 MiB long, and a longer one ends the stream. When `session.seconds`
stays the same for 5 seconds during Recording, the time stands still until it
changes.

## Running it

The pod passes no flags. `--help` lists the ones for a workstation. This
shows an example in a window of its own:

```sh
(printf 'HTTP/1.1 200 OK\r\n\r\n'; while cat testdata/recording.json; do sleep 1; done) | nc -l -N 127.0.0.1 8081 &
cargo run
```

| Variable | Meaning |
| --- | --- |
| `IDLE_WINDOW_GRACE_SECONDS` | How long the program waits for a window, or shows an old picture, before it starts again. The operator sets it. Unset, the program waits forever |

When the compositor restarts, the program loses its window and can't get
another one. With the variable set, its first process runs the rest as a
child and starts the child again when the compositor answers. The container
then doesn't restart, and the kubelet's backoff doesn't leave the monitor
dark.

## When it can't draw

A compositor keeps showing the last picture of a program that no longer
draws, and that picture could say Ready while a session runs. So the program
ends when its window has been out of date for longer than
`IDLE_WINDOW_GRACE_SECONDS`, and the kubelet starts the container again. This
happens after a lost GPU device or a driver that hangs. A window that is
covered, or whose monitor is off, still draws and stays.

| Exit code | Meaning |
| --- | --- |
| 1 | The compositor went away, and the grace period isn't set |
| 2 | A flag is wrong |
| 7 | The compositor gave the program no window within the grace period |
| 8 | The window showed an old picture, or a signal such as SIGSTOP stopped the program |

## How often it draws

The page draws only when something on it changes. While meters move, it
draws at most 20 times a second. A dark screen is one picture, and the
program goes on to check that its window is up to date.

## Checks

`make test` runs what CI runs. It needs `cage`, `wlr-randr`, and a Vulkan
device, and Mesa's lavapipe is enough. `make pictures` writes a PNG file of
every example to `target/pictures/`. Look at them after a change to the page.

The single lines in `testdata/` are also fixtures for control. The live
examples in `tests/examples/testdata/` have several JSON lines each.
`tests/examples/song.rs` fills in the intervening levels and notes and
builds a matching overview. `tests/examples/melody.rs` adds the pitches of a
player from `melodies.json`. To replay another stream, pass its lines and
an optional overview document to `Studio::replay` in the picture tests.
The last line sets the clock. Use `Studio::wait` to advance it.

To measure the CPU time to build a frame after the caches are warm, run

```sh
cargo test --release --locked --test examples crowded_frame -- --nocapture
```

This averages 20 frames with 18 tracks and 16 parts. It includes layout
and canvas drawing and leaves out GPU readback and PNG encoding.
