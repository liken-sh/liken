# 12, Play with sequencers

Proposed on 2026-12-29, and all four builds were built on 2026-12-29. "What ran on
a mixer" at the end has the drills of 2026-12-30. The jam of ten minutes hasn't run, and
neither has a comparison of how long a session takes to start with and without the clock.
[Root plan 109](../../../plans/109-many-pods-play-one-session.md) has the whole idea, and
[`midi-operator` plan 02](../../../midi-operator/plans/completed/02-a-clock-and-sequencers.md) the
clock and the kind `Sequencer`.

Somebody with a guitar wants drums. They press `J`, the page counts one bar, and the
drums come in. With a click in the room, they hear the count too. They play, press space
when it gets good, and later open that session as a song with its bars in the right
place.

There are four builds, and each one is useful without the next.

## Build 1: the conductor

```yaml
kind: Recorder
spec:
  clock:
    name: desk              # a MidiClock
    playback: computer      # the interface whose speed the clock has
    beatsPerMinute: 96
    beats: 4
    unit: 4
    startAt: "2026-12-29T20:14:07Z"
status:
  clock: { running: true, startAt: "2026-12-29T20:14:07Z", beatsPerMinute: 96, beats: 4, unit: 4 }
```

A manifest has `name` and `playback`. The keys write the others, as they write
`playAlong.without`, and a manifest leaves them out. No field is required by the schema,
because the fields of the keys stay behind when somebody takes `clock` out of a manifest.

**`startAt` starts a jam, and taking it away stops it.** The conductor starts on a time
that is within 10 seconds of its own, before or after, and that it hasn't used. Any other
time does nothing, and `status.clock` says that it was refused and why, with its `startAt`, `reason`, and `message`, so the page can
show it. So a machine that restarts at night doesn't start the drums, and nobody has to
reset a field. A new time while the clock runs does nothing. Without a tempo or a meter,
it plays 100, in 4/4. `kubectl patch` works as the key does.

**`stopImmediately: true` beside an absent `startAt` stops without the rest of the bar.** The
page needs that when somebody opens a song. The next press of `J` sets it
back to `false`.

The conductor is a pod of its own with two containers. The operator's binary, as
`follow-clock`, has a token that can read this one `Recorder`, watches it, and passes on what
it says. `recorder conduct` sends the clock, and has no token. The pod needs neither
`control` nor the player.

- **It claims the `Destination` of the `MidiClock`,** and shares the `Sink`'s claim with the
  player and the splitter. It has claims of its own business only: when its MIDI device
  is missing, nothing else waits.
- **It keeps a silent stream to the `Sink` open while the clock runs,** and sends each tick
  at a frame of that stream. In a quiet room no other program keeps the interface
  running. So the beat never drifts from the layers. The stream is in no group with the
  `Source`, as the player's isn't, because that cut a session once.
- **It makes no sound.** The click is a `Sequencer`, and the page counts in big numbers.
- **It repeats the meter and the number of the bar in each bar,** so a sequencer that comes
  late joins in the right place. `beatsPerMinute` counts the clicks, as in a song, so it
  counts eighths in 6/8.
- **A new tempo** counts from the next beat, and a new meter from the next bar. When the
  clock stops, it stops at the end of the bar.
- **A break in the sound doesn't stop the band.** When the interface loses a stretch of
  sound, or its stream is gone for up to 0.5 seconds, the ticks go on by time. From the next
  beat after the new clock is measured, they count its frames, and the list of changes
  says that the clock of the interface began anew there.
- **A fault that lasts ends the clock with Stop:** a `Sink` that is gone for longer, or a full
  MIDI cable. It doesn't start again by itself, and `status.clock` says why. A MIDI device
  that goes can't get a Stop, so there `midi-operator` sends it.
- **Its priority is below a recorder's,** as the player's is, so a session takes its place on
  a full machine.

`ClockReady` says whether the room can jam, and why not: no such `MidiClock`, one that
something else sends, one on another machine, or a mixer that is off. The `Sink`'s claim stays
while the conductor, the player, or the splitter needs it, and a changed `Sink` replaces the
conductor's pod too.

## Build 2: the page

The rows of the sequencers are below the inputs, one for each `Sequencer` that follows
this clock in the `Recorder`'s namespace. They don't need `spec.layers`: a room without it
has the rows of the sequencers and their keys, and no row of an input can be selected.
While the clock runs, the beat, the bar, and the tempo have the place of the tuner's
letter. The chart of the pitch goes on.

```
 Ready                                             space  record the room
 96 bpm · 4/4
 2        bar 5
 1  guitar     in 1         ~~~~~~~~
 2  vocal      in 9
 3  drums                   rock · straight eighths
 − = tempo   B tap   R 4/4   [ ] pattern   J stop the clock   / keys
```

| Key | What it writes |
|---|---|
| `J` | `clock.startAt`, or takes it away when `status.clock` says that the clock runs |
| `−` `=`, `B`, `R` | The clock's tempo, by one or by tapping, and its meter. Only while it runs |
| `[` `]` | `pattern` of the selected `Sequencer`, or of several that go together. With shift, the next style |
| `M`, a digit | `muted` of that `Sequencer` |

- **The patterns of several programs go together.** A bass names its patterns after the drum
  patterns that they are for. Without a selected `Sequencer`, `[` `]` go through the list of
  the one that was changed last, or of the first one with styles. Every other one that plays
  the same pattern and has the next one too moves with it, in the same bar unless the bar ends
  between the writes. A selected one changes alone.
- After a press, `J` waits for the status to change, for at most 5 seconds. A second press
  within 0.7 seconds does nothing, as with the space bar.
- A start that the conductor refuses is news only while `J` waits for it. A conductor that
  begins in the morning refuses the start of the evening before, too.
- The bar with the level is away while the clock runs. Below the beat it looks like the way
  through the bar.
- `B` can also be the bass of a phone song. `J` and `[` `]` come before a part of the song only
  with `spec.clock`, and `B` and `R` only while the clock runs. The line with the parts is dim
  then. The tempo is written once, after the last tap.
- A row shows the name of a pattern with a space for each hyphen, and the object keeps the
  name. A `Sequencer` without `pattern` shows no words there.
- `control` only writes these fields. It sends nothing to the conductor or to a sequencer.
  A row shows a new value at once, and what the object says when the write failed.
- The bar is in no status, because it changes too often. `control` reads it from the
  conductor's `GET /state`, whose address is in `status.conductorAddress`, as the player's
  is. It counts the beats from there with its own clock, and never past the end of the
  bar. Without the conductor, the page says `playing`.
- A `Role` for each `Recorder` names what the keys may patch: this `Recorder`, and the
  `Sequencer`s that follow its clock. The operator changes the names when a `Sequencer`
  comes or goes.
- A synthesizer in Performance mode can have 16 parts. With more than 4, only the ones that
  something plays have a row: the channel of a `Sequencer`, and one that a keyboard played in
  the last 5 minutes.
- An input and a `Sequencer` can have the same name, so the page tells rows apart by kind
  and name.
- The screen stays lit while the clock runs. After 30 minutes without a key and without a
  person's sound, `control` stops the clock. That never ends a `Recording`.
- **Opening a song stops the jam,** at once and not at the end of the bar, because the song's
  count-in can follow right away. The song has its own click and its own tempo keys.

## Build 3: in a session

- **Space never touches the clock.** The sequencers play on when a session starts or
  ends.
- **The sound** is in the tracks of the synthesizer that they play. A keyboard on the same
  outputs is in the same tracks. The guide will say how to give the drums outputs of
  their own.
- **The notes of each `Sequencer`** go into files of their own, in the directory `pods/` of
  the session. A second recorder saves them, in a pod of its own, as the song of plan 08
  has one. It has no tracks, so it learns to save a session without them. It shares the
  `Sink`'s claim and keeps a silent stream there for the interface's clock, and `alignTo` puts
  its notes on the session's time. So a session that starts from a `Recorder` with a clock
  names that `Recorder`, in `spec.clock.recorder`, and always gets `logClock`. These notes
  begin a few seconds after the session. The session's recorder never claims a sequencer's
  port. When it did, a missing cable would hold up its start for 10 seconds and then cost the
  notes of the keyboard. The pod of the notes waits for its cables as long as it takes, and
  `PodsCaptured` says so.
- **Its sequencers are chosen once,** when the session has audio and the first `Sequencer`
  that follows the clock has a port, because a pod can't get another claim later. One that
  comes after that is in the next session. Nothing here depends on when a `Sequencer`
  plays, so one that listens and answers later needs no change.
- **The tempo is saved.** The conductor reports each start, and every beat at which the tempo or
  the meter changed, on the interface's clock, and at most the last 1,000 of them.
  `follow-clock` passes on the newest 200 in its `GET /state`, because a line there has at
  most 64 KB. The operator follows that stream, so it reads each change as it comes and needs
  no second path. It turns them into frames of the session's files with what the recorder
  says each second about its own clock, and writes `Recording.status.tempo`, a list of
  `{ frame, beatsPerMinute, beats, unit, startAt, bar, beat }`. The last three say which
  beat of which start it was, because the bars of a song need that. When the clock stopped, the last
  entry of that start has `endFrame`, and no bar comes after it. The first entry is
  the first bar that begins in the files, also when the jam began earlier, and it can be the
  count-in, the bar 0. `session.yaml` gets the list too. When the conductor restarts, the
  entries that nobody had read are lost, and nothing else. A clock on another machine than
  the recorder's gives no tempo, because the two have no time in common.

A session that begins with a take of a song has no `spec.clock`. The take follows the click
of its song, and the sequencers don't play.

## Build 4: a jam as a song

A session with one tempo opens as a song with its click, its grid, and its bars. Place 0
is then the last bar line before the first sound, and not the first sound itself. Each
track with sound is a layer already, as today, so the drums are one. The click is on, as in
every new song. A tempo or a meter that a song can't have opens without bars.

When people are heard for more than a minute after the clock stopped, the click begins muted,
because a song's bars and its click can't end before the song does.

A session whose tempo changed, or with two starts, opens without bars, as every session does
today. Its numbers are in `status.tempo`, and the next plan makes bars from them. A start
that ended before the first sound doesn't count, because nobody played to it. So `J`, a stop,
and `J` again still give bars.

## What must not change

The space bar, a session, a song, and the page work when the `MidiClock`, the conductor,
or every `Sequencer` is missing or fails. A session starts as fast as without them, also
when they have every virtual cable. For that, `midi-operator` keeps the first card for
recordings, and the claim for the ports of the sequencers is never the session's.

`AGENTS.md` lists what the keys write. This plan added the clock and the `Sequencer`, and
`control` got the right to patch those two.

## What comes right after

The next plan has the first two, and begins by changing the code that stands in their way:

- **Sequencers that play live in a song,** and become a layer with the first take. An
  attempt makes one layer today, and the player doesn't say its tempo.
- **A song with several tempos.** Five programs assume one.

After that comes **a pattern for each section** ([plan 11](11-names-and-sections-of-a-song.md)).

## What we set aside

- **The player as the conductor.** It would be one program less. A player that fails
  would then stop the drums.
- **`control` or the operator that tells the conductor what to do.** A jam would then stop
  with a pod that has another job.
- **`running: true`.** Nothing could tell a new press from one of last night.
- **The click of a song as a pod, now.** The player makes it exactly to the sample. Root
  plan 109 says when a pod can take over.
- **Drums that follow the phone.** A phone sends no beat. The foot says so when a song
  plays, and `J` works all the same.

## How we'll prove it

The conductor runs in a test against PipeWire without a sound card, and each tick is
compared with its frame. The keys and the rows are tested as the others are. A test ends
the conductor, `control`, and each sequencer in the middle of a session, and compares the
files with a session that had none of them.

On a machine with a mixer: a jam of ten minutes, with a session in the middle that starts
while no cable is free, and with two changes of the tempo. We'll compare how long the
session takes to start with and without the jam, and how far each drum in the files is
from its bar. Then the maintainer plays.

## What ran on a mixer

On 2026-12-30, with a mixer of 18 channels on USB and a hardware synthesizer on MIDI:

- **The clock started in the middle of a session.** The stream for the notes and the conductor
  used the playback of the mixer while it recorded. The session of 44 s had no gap.
- **A session of 28 s with the drums and the bass** had no gap, and all of their 191 notes were at
  most 0.5 ms from the grid that the session saved.
- **It opened as a song with its bars.** All 47 clicks of the song were 0.1 ms from that grid, and
  a new layer began at the first sample of its bar.
- **The drums sound 18 to 20 ms after their note.** The MIDI cable, the synthesizer, and the mixer
  take that time. So the click of the song is ahead of the recorded drums by as much, and we
  haven't decided whether the song should move its bars.

On the same day we decided that it does. The player measures the time between the notes of the
Sequencers and their sound in the files, and `control` moves the bars of the song by it when a
session is opened. In three sessions from that mixer it measured 18.2, 19.3, and 19.2 ms.
