# 09, A song in layers

Proposed and built on 2026-12-28. The player was proved on a private PipeWire with a
virtual mixer: six takes landed 0.000 ms from their place, and the session had no gap.
The rule for who played was checked against the levels of three real sessions. Still to
run on a real mixer: the round trip with a cable, and an evening with the keyboard.

One person plays a rhythm guitar, then a second one over it, then sings, then
adds a bass. Each time they hear what they played before. Today a session is one
performance, and nothing plays it back. We want to record a song in layers from
the screen and the keyboard that the studio has, with an instrument in hand.

Six playable designs were compared, and a seventh one took the best of each. The
maintainer played that one through three rounds. It is the reference for the
page and the keys below.

## What we know

- **A new session is too slow for a new take.** In eight sessions, 1 to 9
  seconds passed between the key and the first saved sample. So a take can't be a
  `Recording` of its own.
- **Players hear themselves through the mixer,** and not through the computer. A
  delay in our playback disturbs nobody. It only decides where a layer belongs.
- **The two sides of one interface share a clock,** so layers don't drift apart.
  What is left is one constant: the round trip from the return to the input.
- **The archive takes the files away.** After a session, its audio is only in the
  archive, which can be a network share.

## The design

### A song

```yaml
kind: Song
metadata: { name: desk-2026-12-28-200100 }
spec:
  recorder: desk
  sampleRate: 48000
  title: Harbor Lights                 # optional. Without it, the page shows the date
  click: { beatsPerMinute: 96, beats: 4, unit: 4, muted: true, countInBars: 1 }
  grid: { beatsPerMinute: 96 }         # the tempo that the layers were played to
  flags: [{ letter: A, name: chorus, at: 1152000 }]
  layers:
    - { id: l1, name: guitar, take: t1, muted: false, soloed: false }
  takes:
    - { id: t1, number: 1, layer: l1, inputs: [guitar], recording: { name: desk-2026-12-28-201400, uid: 5b0e… },
        from: 960000, frames: 2304000, at: 0 }
status:
  recordings:
    - { name: desk-2026-12-28-201400, uid: 5b0e…, archive: { claimName: archive, directory: … } }
```

A **layer** is one musical line, and a **take** one attempt at it. A take is a
stretch of a `Recording`: which inputs, from which frame, how many, and at which
frame of the song it belongs. Nothing ever changes a file. So every take stays,
a wrong input can be corrected afterwards, and a song can go on another day.

- A take without `frames` has no end yet. It is written as soon as the player says
  where it began, so a program that dies in the middle of it loses nothing. Such a
  take ends at the next take of that `Recording`, or at the `Recording`'s end. It
  is being played only while the player says so.
- `at` can be negative, when somebody began in the count-in.
- `over` names the take that this one replaces a stretch of, with a fade of 5 ms
  at each edge.
- `thrownAway` hides a take. The sound stays.

The operator writes `status.recordings`, and keeps an entry after somebody deleted
the `Recording`. Its files are named by the uid in the outbox and by the directory
in the archive, so a take would lose its sound without them. A `Song` never owns a
`Recording`, and deleting one touches no audio.

The keys write the spec, with the field manager that they already have for the
parts of a song. `kubectl` can write it too, for example to name a layer. So a key
is a change to the spec and not a new spec. It goes out with the
`resourceVersion`, and after a conflict it is made again on the newer one. A take
is sent until it lands. Every other key counts for 5 seconds.

Opening an old session creates nothing. Its layers are the inputs that have sound,
and the first take or edit creates the `Song`. For that, the archive keeps the
recorder's `overview.jsonl`, because reading two hours of 18 channels to find the
silent ones takes minutes.

### The recorder runs on

The first take of an evening starts a `Recording`, and it goes on between the
takes until somebody presses esc. So the next take starts at once. The screen has
a thin red frame between takes, because the room is being saved, and the full red
frame during a take.

The `Recording` has `spec.song`, which can't change. `control` finds the open song
through it after a restart. It has no `playAlong`, because the phone is silent all
evening.

A song that nobody closes would fill the disk. `control` therefore ends its
`Recording` after 30 minutes without a key, a take, or a sound above -45 dBFS on any
track. When it doesn't know the levels, it ends nothing. This is an exception to the
rule that only a person or a time limit ends a session, and holds only for a
`Recording` with `spec.song`.

Space while the recorder starts takes the take back. A take that waits for a
recorder expires after 20 seconds, because it would otherwise start when nobody
expects it.

The archive is the one of every session, with all channels. `session.yaml` also
gets the takes as they were at the end, so that an audio workstation can place them
without the cluster. Later edits are only in the `Song`.

### The player

The recorder's program gets a command, `recorder play`, which runs in a pod of its
own. It knows the files, the gap log and the clocks already. It plays the layers and
the click on a return of the mixer. A `Recorder` turns it on:

```yaml
spec:
  layers:
    backingTrack: phone       # whose returns to play on
    roundTrip: 6ms            # measured once. See below
```

A `Studio` without a phone names a backing track that has only `returns`
([`studio-operator` plan 03](../../../studio-operator/plans/completed/03-mute-an-input.md)).

- **It shares the claim for the `Sink` with the splitter,** and PipeWire adds their
  sound. The claim keeps the name that it has today, which is a hash of the
  request, and goes only when neither of the two needs it. Returns on two mixers
  are two claims.
- **It never keeps a session from starting.** An outbox that only one pod can mount
  gets no player, and the condition `LayersReady` says why.
- **Its stream is open while a song is open,** and silent between the takes. A stream
  that starts with each take would have to find the clock again each time.
- **It reads the outbox and the archive, and writes to neither.** It reads the outbox
  only up to the frame that the recorder has saved. It reads ahead, because a share
  can stall for seconds. A stall makes a layer silent for a moment and never late,
  because the others and the new take go on.
- **It plays a file at the rate of the song,** and converts a session with another
  rate.
- **It makes the click,** counted in samples on the song's own time. The click is
  in no file.
- **It computes the wave of each layer** for the screen. For an old session, the
  archive's `overview.jsonl` is there at once, and the finer wave comes later.

`control` tells it what to load and what to play, and sends all of it again after
each new connection, as it does for the splitter.

### Where a take belongs

The return and the inputs are two sides of one card. They run at one speed, but
PipeWire counts each from a start of its own. The splitter compares the two once,
to within 3 ms. A layer needs better than that, and there is more time for it.

- The recorder says, with each line of its state, which frame of its files belongs
  to which position of the input's clock.
- The player compares the two clocks for as long as its stream is open, and takes
  the median. It says which frame of the song went out at which position of the
  input's clock, and how sure it is.
- `control` subtracts one from the other when the take ends. So a doubt of the first
  second doesn't stay in the layer.

After an underrun, a new quantum, or a gap whose length is an estimate, both say
where they are again. A take with such a break becomes two takes, one behind the
other in the same layer, when the places differ by more than 1 ms.

Part of the way isn't on any of these clocks: the converters and the USB of the
mixer. PipeWire knows the buffers, and the player adds them. For the rest, somebody
connects an output to an input once and runs `recorder measure`, which plays a burst
and finds it in the `Source`. The result goes into `roundTrip`. Without it, the page
says once that layers can be some milliseconds late.

### What somebody played

The take gets the inputs that somebody played. `control` compares the levels of all
tracks during the take with what each one had before it. It takes the input that
rose most, and then the whole pair, instrument, or group of the `Studio` that the
input belongs to, so three drum microphones are one layer. An input that was nearly
as loud for some seconds is in the take too, such as the voice of somebody who sings
and plays the guitar. An input that has the note of a louder one is what a
microphone hears of its neighbor, and doesn't count.
The tuner alone can't decide this: it has no answer for drums and synthesizers. The
page names the input, and `i` changes it, also afterwards. The rule has to pass on
the tracks of real sessions before the page uses it.

A microphone near a loudspeaker hears the earlier layers. That can't be repaired
later, so the manual says when to use headphones.

### The page

One page has the main screen and a song. Both have the header, the tuner, a list
of rows with a key cap, a name and its input, and one line of key hints at the
foot. Nothing moves while somebody plays, except the time and their own sound.

- **Main screen:** the rows are the inputs, and the chart is the last seconds, as
  today. One row is lit, and up and down move it.
- **Songs:** the songs and the last sessions, with their length and their date.
- **A song:** the rows are the click and the layers, and the chart is the whole
  song. Earlier layers are slate. Green stays for sound that is being saved now,
  and grey for sound that nobody saves.
- **The count-in** is a big number in the place of the tuner's letter.
- **Help:** `/` or `?` shows the keys of the page that is open.

The header has the state, the clock and one fact, such as `vocal, take 2`.

`control` decides the rows, their keys and the lit one, and the screen draws them.
Two columns, the low page, the line of the parts, and the faults of a row stay as
they are. A fault at the foot comes before the key hints. The page isn't black while
a song plays, and the waves of the layers have a request of their own, as the
overview has.

### The keys

| key | main screen | songs | a song |
|---|---|---|---|
| space | record, stop | record a new layer of the lit song | record a new layer from here, stop |
| enter | songs | open | listen, stop |
| backspace | | | new take of the lit layer. In a take: start over |
| up, down | light an input | choose | light a layer |
| 1 to 0, and with shift 11 to 20 | mute that input | | mute that layer |
| m, s | mute the lit input | | mute or solo the lit layer |
| left, right | | | move by a bar, or by a second without a grid. Held: faster |
| shift with left or right, home | | | the flag before or after, the start |
| f, n | | | a flag here or not, its next name |
| c, `-`, `=`, b, r, k, g | | | the click: hear it, tempo, tap, beats, count-in, back to the layers' tempo |
| t, x, i | | | next take, throw away or bring back, other input |
| esc | | back | stop saving the room, then close |

Without a tempo, 4 seconds without a click come before a take. A layer over others
ends by itself when the song is over and nobody has played for 4 seconds.

All keys go through one queue in the order of the presses, and each one belongs to
the page that was there when somebody pressed it. A key works on the page that shows it. The letters of the parts work on the main
screen, and those of a song in a song. The kernel still sends only the keys that
do something now. That is more than before: digits and enter now do something on
the main screen, and somebody who types a password there can mute an input. Nothing
logs a key or says which input it was.

**No key loses music.** `start over` keeps what was played. A second press right
after a stop does nothing. A take without sound is no take, and the page says so.

### Mute and solo

A mute changes what people hear, and never what is saved.

- **A layer:** the player's gain. A solo wins over a mute, and the click goes on.
- **An input on the main screen:** the mixer's own mute, as a command of the
  `Mixer`. The badge shows what the mixer reports, so it's also right when
  somebody presses the button there. When the USB tap of an input is behind the
  mute, a mute would silence the recording. The key then does nothing, and the
  page says why. The same goes for a tap that the mixer didn't report. A muted
  input stays muted in a song, and the row of the new layer says so.
- **There is no solo for inputs.** A mixer's solo reaches only its headphones, so
  the key would seem broken to somebody who listens to loudspeakers.

### A tempo

A song whose first layer was played to a click or a count-in has a grid, with
beat 1 at the start. Without a grid, beat 1 is where a take begins. Layers never
stretch: another tempo moves only the click, and its row then shows both.

A live session has no click and no count-in.

## What must not change

The space bar, the session, and today's page work without any of this. When the
kind `Song`, the player, or the `Mixer`'s commands are missing, only their page or
their key is missing. A program from before this plan can read every file of a
session with a song, except `session.json` of that session.

## What we set aside

- **A `Recording` for each take.** Too slow, and an archive `Job` each time.
- **Finding the input from the level alone.** It failed with a guitar in the
  vocal's microphone at a tenth of its level.
- **All files in memory.** An old session can be two hours of 18 channels.
- **The player in the splitter.** A studio without a model needs layers too, and a
  model that hangs must not stop them. The two share the code that plays to a
  `Sink`.
- **The place of a take from its first moment.** One comparison of the clocks can be
  wrong by 2 ms.
- **Playing in the session's pod.** Nothing may put the audio of a session at risk.
- **Typing names on the page.** The kernel would have to send every key.

Later, each with a plan of its own: files of each layer that all start at 0:00,
for a workstation. A mix in one file. A layer from the parts of a song that
somebody played along to. A line made of pieces of several takes.

## How we'll prove it

Tests cover the keys and the places of the takes with a fake player. The player's
own tests run against PipeWire without a sound card. They play a known file,
capture it, and compare the frames of the two.

On a machine with a mixer: record a click that goes out of an output and into an
input, as a layer over itself, and measure the distance in the files. It has to
stay below 1 ms, also after PipeWire, the player, and the mixer
restarted, and with another quantum. Record
a song of five layers. End each pod in the middle of a take, and look for gaps.
Then the maintainer plays a song.
