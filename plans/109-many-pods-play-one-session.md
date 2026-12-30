# 109, Many pods play one session

Proposed on 2026-12-29. The first two changes of shape under "The order" are built, and so are the
parts 1 and 2. A session on a real mixer has had both.

A studio has people who play into a mixer. We want programs to play with them:
drums, a bass, a pad, an arpeggio over a held chord. Each program will be a pod
of its own. Some will send notes, and some will make sound. All of them will play
in time, and a session will save each one apart from the others, beside the people.

A musician will add one by applying one small object, and start all of them with
one key. An author will publish one as an image, without code of ours in it.

## Who does what

Kubernetes decides what runs and where. MIDI says when each beat is, and
PipeWire carries the sound. The API server is in none of the timing.

- **A `MidiClock`** will be the beat of a room. One program sends it, and any
  number of pods and devices follow it. It exists without a recorder.
- **A `Sequencer`** will be a pod that plays patterns of notes on the clock. The
  notes go to a synthesizer, which can be hardware or an `Instrument`.
- **An `Instrument`** will be a pod that makes sound. It can play the notes of a
  keyboard or of a `Sequencer`, follow the clock by itself, or both. Musicians
  know such a program as a virtual instrument.
- **The `Recorder`** will say how fast the clock goes and whether it runs. A small
  program of its own, the conductor, sends it at the speed of the audio interface,
  because recorded layers play at that speed.
- **A session** will save the notes of each `Sequencer` and the sound of each
  `Instrument` in files of their own, on the session's timeline.

A microphone, a guitar, and a phone stay inputs of the mixer. The interface
delivers all of its inputs as one stream, so a pod for each one would only add
places where a session can break. The screen shows inputs and pods in one list,
with one way to mute them.

## One process for each job

No program will do two of these jobs. Each one runs in a pod of its own, and can
crash, restart, or be replaced without the others:

| Job | Program |
|---|---|
| Save the inputs of the mixer | the recorder, one pod for each session |
| Save what the instruments play | a second recorder, beside the session's |
| Play the layers of a song | the player |
| Split a song from a phone | the splitter |
| Send the beat | **the conductor, new** |
| Play notes, or make sound | **one pod for each `Sequencer` and each `Instrument`, new.** The click is one of them |
| Read the notes of the keyboards for the screen | the listener |
| Find the pitch for the tuner | **the tuner, new.** The program that reads the keys does it today |
| Turn keys into changes, and choose what the page shows | `control` |
| Draw the page | the screen |

They meet in the objects of the API, the MIDI router, and PipeWire, and some serve
their state for others to read. A key changes an object, and the program whose job it
is follows that object. So `kubectl` can do what a key does, and a room without a screen
can have a band.

A session comes first. Every program that plays has a lower priority than a recorder, and
none can take a cable, a device, or a claim that a session waits for.

## The click

The click is the smallest program that follows a clock, so it will be our first example
and the one that the manual builds. It's a `Sequencer`, and it only sends notes. What
it plays makes the sound: a drum of a hardware synthesizer at first, and an `Instrument`
later. On a synthesizer that a session records, the click is in the recording too. On an
`Instrument` it has a file of its own, or none.

The click of a song stays in the player for now, where it's exact to the sample. Once we
have measured the click on an `Instrument` with a real mixer, and it's never more than
1 ms from its beat, it will replace the player's click. The player will then only play
layers.

## The clock carries no sound

A MIDI clock ticks 24 times in each quarter note. At 120 beats per minute, that is
once in 1,000 samples. So it can say which beat it is, and not how fast the samples
go. Everything that plays into one mixer already shares the interface's clock
through PipeWire. A pod that makes sound needs both, and gets each from a claim.

Both are on one machine, the one with the interface. The claims put the pods there.

## The order

Some of today's code has to change its shape first. Each of these changes keeps what
people see and hear, and lands before the feature that needs it:

- **The router keeps two lists,** the connections that people asked for and the ones in the
  kernel. They were one, and a clock doesn't fit in it. Built on 2026-12-29.
- **[The tuner leaves `control`](../recording-operator/plans/completed/13-the-tuner-is-a-program-of-its-own.md).**
  Built on 2026-12-29.
- **Bars and tempo get one home.** Five programs work out bars from one tempo today, each
  for itself. A song will have a list of tempos, and one place will turn it into bars.
- **An attempt can make several layers.** Today it makes one.

**The page keeps working as it does, at every step.** People play with it, so each commit
leaves everything on it usable: recording with the space bar, the tuner, the levels and
notes, the phone and its parts, the songs, the layers, and the mutes.

- A change of shape alters no example in `recording-operator/screen/testdata`, no test of a
  key, and no picture that the screen draws from those examples. If one has to change, it
  isn't only a change of shape.
- A room with no `Sequencer` and no `spec.clock` has the page of today. New rows, keys, and
  words show up only with them.
- A key gets another meaning only where a plan says so. Those are `N` and `F` in
  [plan 11](../recording-operator/plans/completed/11-names-and-sections-of-a-song.md), and `B` while
  the clock runs.
- Before the first change, a test gets a fixed list of every key that works on each page, also
  while a song plays, and what it asks for. Today a key that leaves a page leaves the help
  too, and no test sees it: we took six away, one at a time, and all tests passed.
- Before a step goes to a studio, we compare pictures of each page from before and after,
  and record a session and a layer on a real mixer.

Three plans improve the page of today and need no clock, so they come before all of this:
[names and sections](../recording-operator/plans/completed/11-names-and-sections-of-a-song.md),
[pads as keys](../recording-operator/plans/completed/14-pads-as-keys.md), and the tuner. The parts
after them, in their order:

1. **[`midi-operator` plan 02](../midi-operator/plans/completed/02-a-clock-and-sequencers.md):**
   `MidiClock`, `Sequencer`, and two sequencers for a hardware synthesizer, a click and
   drums. It begins with the router.
2. **[`recording-operator` plan 12](../recording-operator/plans/completed/12-play-with-sequencers.md):**
   the conductor, the rows and keys of the sequencers, their notes in a session, and a
   jam that becomes a song.
3. **Songs with several tempos, and sequencers that play live in a song.** They get a plan
   of their own, which begins with the last two changes above.
4. **`Instrument`,** with a plan in each component that it touches, after the
   experiment below. The experiment needs only part 1.

Drums will gain the most from an `Instrument`. A synthesizer on a MIDI cable played four
notes of one beat over 14 ms, and a program can play them in the same sample.

Parts 1 to 3 have nothing that an `Instrument` would need to change. A `Sequencer`
names what it plays by its kind, the clock has any number of followers, and a
session's files have a directory for what pods played.

## MIDI also controls the pods that make sound

An `Instrument` gets everything that has to happen in time over MIDI, on the same cables
as a `Sequencer`: the beat, the notes, Program Change for the sound, and Control Change
for what a knob does. Most software instruments work this way already. A knob on a
keyboard can then turn a filter in a pod, and a session can save that with the notes.

Three things don't go over MIDI:

- **The sound,** which PipeWire carries.
- **What runs, and with which settings,** which is in the object.
- **Mute and level,** which belong to the pod's node in PipeWire. So they work for every
  program, also for one that ignores MIDI.

MIDI gives no answer. So whether a pod works is in its status, and never guessed from what
was sent.

## Pads, knobs, and a joystick as controls

A keyboard often has pads, knobs, and a joystick. They can do two different things, and
only the second one needs something new:

- **Play a pod.** A knob that turns a filter, or pads that play drums, are MIDI for a pod. A
  `MidiConnection` carries them, and nothing has to know what they mean.
- **Run the room.** A pad does what a key of the page does, such as record, listen, or start
  the jam. `control` already gets every note of the keyboard from the listener, so this
  needs no new program: [`recording-operator` plan
  14](../recording-operator/plans/completed/14-pads-as-keys.md).

## What `Instrument` still needs

- **A way into the mix that the recorder can hear alone.** Every pod plays on the
  same two channels of the mixer, and there they are one sum. So `audio-operator`
  will give a claim a stereo node of its own, mix it to those channels, and let a
  recorder capture it before the mix.
- **Two sides that stay apart in PipeWire.** One node that joined the `Source` and
  the `Sink` gave a session a gap each time it started or stopped
  ([`recording-operator` plan 08](../recording-operator/plans/completed/08-play-along.md)).
- **A second recorder for them,** as the split song of plan 08 has. No pod that
  plays may cost the session anything.

The experiment: four pods play into a mixer on nodes of their own, while a session
records 18 channels. We kill and start each one, look for gaps in the session, and
measure how far each file is from the sound that came back through an input. It has
to stay below 1 ms, and nobody has measured that on a real mixer. The result decides
the design of the node.

## What we set aside

- **The beat from the player.** It has the right clock already. But a player that
  fails would then stop the drums, and a room without songs would need one.
- **One kind for every participant, also for people.** An object for a guitar would
  do nothing that the `Studio` doesn't.
- **One kind for notes and sound.** A sequencer and an instrument are two things to a
  musician, and any sequencer can play any instrument.
- **Several machines.** MIDI clock is made for one cable. Ableton Link is made for a
  network, and a `MidiClock` could follow it later.
- **A clock that follows a person's playing.** One wrong guess moves everybody.
