# 111, The studio's programs in Rust

Built on 2026-12-31. The tuner is `recording-operator`
[plan 24](../../recording-operator/plans/completed/24-the-tuner-hears-pipewire.md), the chord finder
[plan 25](../../recording-operator/plans/completed/25-the-chord-finder-in-rust.md), and step 2
`midi-operator` [plan 06](../../midi-operator/plans/completed/06-the-sequencers-in-rust.md).

A person can notice three differences after `control`'s move:

- **An outage of the API server is on the page sooner.** The Go program looked at a watch that
  failed only once a second, so it said so up to a second later. After a first outage it also
  waited longer, and a watch that ran for less than two minutes didn't end that, so a second
  outage soon after showed up to 6.5 seconds later. Now a watch that ran for a second starts
  with the short wait again. A press then runs less often into a failure that the page doesn't
  say yet. In one long outage, the waits still grow to half a minute, because many machines can
  ask one server.
- **An API server that accepts connections and closes them at once** is noticed later after its
  return, for the same reason: each attempt counts as a failure of its own, and the next one
  waits longer.
- **A history with pads needs little memory.** The Go program had the whole history of a session in
  memory to take the notes of the pads out, and a long session with many notes could
  end it at its limit. The Rust program does it one instrument at a time.

The operators are in Go, and so are some programs that hear sound, play MIDI, or decide what
the screen shows. The recorder, the splitter, the conductor, and the screen's drawing are in
Rust. So the code for chords, for the clock, and for the state of a page exists on one side
only, and each new program that needs it on the other side needs a second copy.

This plan gives each language one job. **Go is for the operators:** they read and write
Kubernetes objects, and create pods. **Rust is for every program that touches sound, MIDI,
time, or the screen,** and for what a key does. `media-operator`, `library-operator`, and their
screens already have this split.

## What moves

| Program | Component | Uses |
| --- | --- | --- |
| Tuner | `recording-operator` | Sound of a `Source` |
| Chord finder, and the `Job` that names the chords of a session | `recording-operator` | Chords, sound of a `Source`, the recorder's files |
| Bass | `midi-operator` | Chords, the MIDI clock |
| Drums, player of MIDI files | `midi-operator` | The MIDI clock, MIDI files |
| Click | `midi-operator` | MIDI |
| `send-clock`, the sender of a clock without a `Recorder` | `midi-operator` | MIDI, time |
| `follow-clock` | `recording-operator` | The Kubernetes API, chords |
| `control` | `recording-operator` | The Kubernetes API, the keyboard, the meters of the mixer, the state of every other program |

The tools that check and draw the patterns of the drums and the bass move with them.

**The programs stay as they are divided today.** Each one keeps its pod, its container, its
arguments, and what it serves. `control` still decides what the page shows, and the screen still
only draws it, so a display that restarts loses no open song. Nobody should see or hear a
difference.

## The parts that several programs share

- **Chords.** One crate finds the chord in some notes, reads a name, and writes one. It takes the
  place of the Go package `midi-operator/chord`. The CRD keeps its pattern of the names. A
  test of the crate compares that pattern with the names that the crate reads, so they can't
  disagree.
- **The MIDI clock.** One crate has what `midi-operator/clock` has: the place in the bar, the loop,
  and the notes that still have to end.
- **Hearing a `Source`.** The recorder's code for the link to a `Source` and for its ring buffer
  becomes a crate, as `playback` is one. The recorder, the tuner, and the chord finder use it.
- **The mixer's meters.** `control` reads them from the mixer over the network, with
  `studio-operator`'s package `behringer`. The operator goes on using that package, so the protocol
  exists twice, and both sides read the same recorded packets in their tests.
- **The Kubernetes API.** `control` and `follow-clock` use the crates `kube` and `k8s-openapi`. Their
  watches go through `kube`'s reflector, for the reason that the operators use the one of
  client-go.

## Sound straight from PipeWire

The tuner and the chord finder get their sound from `audio-api` over HTTPS today. They will read
it from PipeWire, as the recorder does. That takes one server and two of its few taps out of the
way of every sound.

**They don't claim the `Source`.** A claim has a `Source` for itself, so a tuner with one would keep
every session waiting. The splitter, the player of the layers, and the conductor share one claim
for the `Sink` of the same mixer, and with it they have the PipeWire that also has the `Source`.
The tuner and the chord finder join them. The recorder's claim stays as it is.

- **`spec.tuner.playback` and `spec.chords.playback` name that `Sink`,** by an entry in the
  `Studio`'s `spec.playback`, as `layers` and `clock` do. Left out, it's the first entry. A `Studio`
  without one has no tuner and no chord finder, and `TunerReady` and `ChordsReady` say what to add.
- **They run on the machine with the audio interface.** Today they can run on another one.
- **When the mixer is off, their pods end,** as the splitter's does, and wait until it's back. The
  conditions and the page say that the mixer is away.
- **PipeWire's thread only copies.** The arithmetic has a thread of its own, behind the ring
  buffer. A program that comes late has to lose only its own sound. A session has to stay without a
  gap while the program is stopped with a signal, or step 1 isn't done.
- **The time of a sound comes from PipeWire's clock.** Today the chord finder subtracts a delay that
  was measured through `audio-api`.

## What stays the same on both sides

The operators keep the types of their objects, the conditions, and the pods. The programs in Rust need
some of the same facts. For each one, a file of examples is in `testdata/`, and the tests of both
sides read it: the arguments of a program, the lines of its state, the messages of the clock, the
list of a `Sequencer`, and the reasons of the conditions that `control` reads.

**A program in Rust must not lose a field that it doesn't know.** `control` writes the takes and
the layers of a `Song` as whole lists. So its types keep unknown fields, and a test sends an
object with every field of the CRD through them.

## Images

- The tuner, the chord finder, and the `Job` for the names of the chords are in the recorder's image.
- `control` and `follow-clock` get one new image without PipeWire, because they have a token for the
  API server.
- Each `Sequencer` keeps its image.

## The order

Each step can be released by itself. The Go program goes away in the commit that brings the
Rust one. Arguments and lines of state only gain fields, because a new program can meet an older one
for a moment.

1. The crate for chords. Then the tuner, which is the smallest and proves the claim, the crate for
   the `Source`, and the image. Then the chord finder and its `Job`.
2. The MIDI clock, the drums, the bass, the click, the player of MIDI files, and `send-clock`. The
   guide that explains how to write a `Sequencer` shows the Go code of the click, so it changes too.
3. `follow-clock`, with the client for the API server.
4. `control`: first the mixer's meters, then the rules of the pages, then the loop that joins them.

The Go package for chords goes away with the last program that uses it. Until then, both read one
file with all names and many hands.

## How we'll prove it

- **The same answers.** Before a Go program goes away, it writes its answers to a set of made-up
  sounds, notes, and key presses into files. The tests of the Rust program read these files. A
  pitch may differ in its last digits. For `control`, a case has the facts, the key, the page, and
  the writes.
- **The operator and `control` together.** Many Go tests run both in one process, which no test can
  do afterwards. So each side has the other's part as a recorded evening: the objects and the writes
  in their order.
- **The same time.** On a machine with a mixer and a synthesizer, we measure how long after a tick
  a note is there, and how long after a strum its name is there, before and after.
- **No gap.** A session records on a real mixer while the tuner and the chord finder run, and while
  each of them is stopped with a signal and goes on later.
- **Writes at the same moment.** Tests of `control` run against a fake API server in the test's
  process that refuses a write to an older version, ends a watch, and answers late. A key never acts
  on a watch that failed, and a refused write never repeats what somebody typed.

## What a studio measured

On 2026-12-31, a studio with an 18-channel mixer and a synthesizer ran the Go programs and then the Rust
ones. The full band is drums, bass, a click, and a MIDI file, while a session records and the
tuner and the chord finder listen. Each number is the mean of two runs, in thousandths of a
core and in MB:

| Program | Core, Go | Core, Rust | Memory, Go | Memory, Rust |
| --- | --- | --- | --- | --- |
| `control` | 249 | 69 | 21 | 7 |
| Chord finder | 82 | 39 | 17 | 12 |
| Tuner | 40 | 25 | 11 | 6 |
| Drums | 6.8 | 2.0 | 2.8 | 0.6 |
| Bass | 6.2 | 1.9 | 3.2 | 0.5 |
| Player of MIDI files | 5.8 | 2.2 | 1.9 | 0.4 |
| Click | 5.1 | 1.9 | 1.4 | 0.3 |
| `follow-clock` | 1.3 | 0.7 | 9.3 | 1.5 |

- **The same answers.** One scripted evening on the real keyboard and the pads showed the same 37
  pages with both. The band played the same notes. The `Job` for the names of the chords wrote the
  same bytes for 23 sessions, in 508 seconds in place of 934.
- **The same time.** The name of a chord was there 1.0 second after its strum, and 1.1 with Go.
- **No gap.** Sessions had none while the tuner and the chord finder were frozen and then killed,
  and none in five minutes while the screen's pod was deleted. After 20 seconds without the mixer's
  USB audio, every program went on by itself.
- **The ticks of the clock** went out at most 0.32 ms late, but for one of 1.79 ms in about 25,000.
  We don't know its cause. The conductor that sends them was in Rust before.

## What we set aside

- **A share of the `Source` for each program,** with `spec.sharedClaims`. It says best what they do.
  But then a session could wait because the listeners have all shares.
- **Only the chord finder, when it needs a larger model.** It's the only program with a measured
  reason. Then the chords would exist in both languages.
- **A small Go program in the screen's pod that does what `control` needs from the cluster.** An edit
  that is refused because somebody else changed the `Song` would have to go back to Rust,
  be made again there, and return. One program keeps that in one place.
- **The page's rules and its drawing in one program,** as in `library-operator`'s media browser. A
  display that restarts would lose the open song.
- **`audio-api` in Rust.** It also moves sound, but for people who listen with `kubectl` or a
  browser, and no session waits for it. It belongs to `audio-operator`.
