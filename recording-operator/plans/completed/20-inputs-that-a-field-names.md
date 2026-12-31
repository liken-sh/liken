# 20, Inputs that a field names

Proposed and built on 2026-12-31. Nobody has played with it in a studio yet.

The tuner left out two kinds of channels, the returns of an instrument and a backing track, and no
field said so. The chord finder heard only the backing track of `playAlong`. So a guitar had no
chords, and a person who wanted another choice had none.

Which inputs these two programs hear is now a list in the `Recorder`. An input is the same as
every other one until that list says otherwise.

## The fields

```yaml
kind: Recorder
spec:
  tuner:
    inputs: [guitar, vocal]
  chords:
    inputs: [phone, guitar, jv-2080]
```

- **One rule finds a name in both lists:** a channel, a group, an instrument by its `returns`, or
  a backing track. For the chord finder, all channels of a name are one sound. For the tuner,
  each channel stays by itself, because two strings on two channels have two pitches.
- **Without `tuner.inputs`, the tuner hears every channel that the `Recorder` records.** The exceptions
  are gone. A studio where the phone takes the tuner from a player sets the list.
- **`chords.inputs` is the switch of the chord finder.** `chords.off` is gone, and so is the finder
  that came with `playAlong`. A program that listens all the time runs because somebody named what
  it listens to.
- **The order of `chords.inputs` says whose chords are on the line,** when several inputs have one.
- **A wrong name makes the condition `False`, and the other inputs go on.** A name that is wrong
  after a change of the `Studio` takes nothing from the person who plays the others.
- **All inputs of a list are on one interface,** because a program hears one stream. The channels
  of a session have the same rule.

## The chord finder

Each input has an ear of its own, and all of them hear the same stream. `GET /state` has a list
with an entry for each input.

One thing still depends on what an input is: the time at which people hear it. The channels of the
backing track of `playAlong` come out of the splitter some seconds later, and everything else is
heard at once. The net needs those seconds, so it runs only there. `PlayAlong` in the schema says
what the splitter does, and `chords.inputs` says what follows for the chords.

`BenchmarkChordsProgram` measures a second of sound, with the net on the first input. We ran it on
2026-12-31 on a laptop with 22 processor threads, where other programs ran too:

| Inputs | Load average 11 to 13 | A busier laptop, in another run |
| --- | --- | --- |
| 1 | 20 to 25 ms of one core | 66 ms |
| 4 | 37 to 40 ms | not measured |
| 5 | 42 to 43 ms | 169 ms |

By that, four inputs take about 140 ms on the busier laptop. The pod requests 200m, because it also
reads the stream, and the machine of a studio can be slower. An ear has less than 1 MiB of memory.
The tuner looks at the three loudest channels only, so more channels cost it almost nothing.

## The notes of an instrument

While the keyboard of an instrument is connected and the listener reads it, the chords of that
instrument come from its notes. They are there at once, and they have the seventh. The names come
from the code that the bass uses for a hand. `control` does this, because it has the notes
already, so these chords aren't in the finder's state.

Keys have to be down together for 0.15 s. Two notes of a melody overlap for a shorter time.

## The line on the live view

It has the first input with a chord that somebody is sure of. An input that only sounds, such as
an open microphone, leaves the line to the next one in the list. The name of the input is where
the tempo is at other times.

## The chord in the tuner's place

An input in both lists has a note or a chord in the tuner's place. Plan 16 decided this from one
attack to the next. The programs report no attacks, so these rules use only what both say:

- **The tuner says whether a pitch is one that somebody plays.** The strings of a chord repeat
  together after the time of a much lower note. The detector finds that note, and called an A
  minor chord on six strings an A below the lowest string. A real string and a trumpet have some
  sound at their own pitch, at least a twentieth of their strongest partial. The common pitch
  of a chord has none, and a line of the tuner's state says `several` then.
- **A note that is the same for 0.2 s has the place.** Somebody who tunes sees the note, whatever
  the chord finder says about that one string.
- **A chord has the place when its name is the same for 0.1 s,** and the name of before stays until
  then. In a test with plucked strings, that was 0.9 to 1 s after the strum at first. Since the
  chord finder [listens for strikes](../16-a-chord-loop-learned-by-ear.md#one-instrument-alone), it's
  0.25 s for a change, and still 0.7 s for the first chord after a silence.
- **After a single note, only a newer chord counts.** The finder can also have a name for one string,
  and between two notes of a melody nothing has a pitch. Without this rule, `E` was there for
  0.2 s between two strings that somebody tuned.
- **A name that nobody is sure of any more stays for 1 s, and is dim for one more.** In silence it's
  dim at once, and gone after 1 s.
- **When a strum has no name after 1 s, the place has the common pitch,** as for an input that the
  chord finder doesn't hear.

With much distortion, the strings make a real tone at their common pitch. The tuner can't tell it
from a played one, and shows the note.

## Teaching a loop

`L` learns from every input of `chords.inputs`, notes and sound alike. For each half of a bar, the
first input in the list that has a chord for more than a third of that time counts.

- **A chord from sound can get its name up to a second late,** and a half bar at 120 beats per minute
  lasts a second. The finder says when a chord began. So the page asks for the last halves again
  for 2 s, and puts each chord into the half where it began.
- **The loop doesn't wait for its last chord.** It goes around at once, and the chord is written into
  it when it has a name. Waiting would silence the bass in the first bar of the new loop. When
  somebody changed the loop meanwhile, theirs stays.
- **A `Recorder` without `chords.inputs` can't be taught,** and `L` says so. Before this plan, any
  MIDI keyboard could teach. Now its instrument has to be in the list, as every other input.
  Somebody can still type a loop, and play a chord into an open bar.

## What we set aside

- **A chord of a MIDI keyboard in the tuner's place when nobody plays an input of the tuner.** Plan
  16 had this. It would be an exception for one kind of input. An instrument that is in both lists
  has it, by the same rule as a guitar.
- **A finder for each input,** as a pod. Each would take a tap of the machine, and there are 4.
