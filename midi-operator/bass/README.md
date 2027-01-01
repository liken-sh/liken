# The bass

The bass is a program that plays on a MIDI clock. It follows the clock's chord loop,
or the chords that somebody holds on a keyboard. It can also hear the drums. The image
`midi-operator-bass` has the program, its patterns, and its [forms](#forms). A `Sequencer` runs it, and [the
manual](https://liken.sh/midi/docs/guides/run-a-sequencer/#a-bass-that-follows-your-chords)
says what to play. [Plan
03](../plans/completed/03-a-bass-that-follows-chords.md) and [plan
04](../plans/completed/04-a-clock-that-says-the-chords.md) have the reasons. Any container
that sets these variables can run the program:

| Variable | What it names |
|---|---|
| `MIDI_DEVICE_CLOCK` | The MIDI device that the clock comes from |
| `MIDI_DEVICE_OUT` | The MIDI device that the notes go to. It can be the clock's |
| `MIDI_CHANNEL_OUT` | The channel of the notes, from 1 to 16 |
| `MIDI_DEVICE_CHORDS` | Optional. The MIDI device of the keyboard. It can't be the clock's. Without it, the bass plays only a chord loop |
| `MIDI_CHANNEL_CHORDS` | Optional. The channel of the chords. Without it, every channel counts but 10 |
| `MIDI_DEVICE_DRUMS` | Optional. The MIDI device of the drums. Without it, the bass [hears no fill](#what-the-bass-hears) |
| `MIDI_CHANNEL_DRUMS` | Optional. The channel of the drums. Without it, it's 10 |

The bass takes only notes from the keyboard and the drums. Their ticks, Start, Stop, and
Program Change count for nothing. Either device can be silent for hours.

Program Change selects a pattern from the next bar on. Control Change 3 selects a form in the
same way, with the number of the form, or 0 for the default of the pattern or its style. A
number that the image doesn't have changes nothing. A pattern plays only while the clock has
its meter. The notes are between E1 and D sharp 3, MIDI notes
28 to 51. After the last note of each bar, and at Stop, the bass sends All Notes Off
(controller 123) on its channel. So a note whose end got lost on the cable doesn't
silence it. This also ends the notes of somebody else who plays on the same
channel, so give the bass a channel of its own.

## Forms

A form says what the bass does in the larger circles of a song, such as a walk into the next
part every 8 bars. Ours are text in [`forms/`](forms/). They have the numbers and names of [the
drums' forms](../drums/README.md#forms) and are the default for the same styles, so that a bass
and drums on one clock mark the time together:

| Number | Form | What the bass does |
|---|---|---|
| 1 | `plain` | The pattern, and nothing else |
| 2 | `signpost` | It walks into the next part every 8 bars, pushes into the next beat early after 16, and climbs the chord after 32 |
| 3 | `hold-the-one` | It runs every 8 bars, where the drums leave room. Bar 2 of 4 answers in the second half |
| 4 | `trading` | It has a run where the drums have no fill, and a busier line after 16 bars |
| 5 | `breath` | It walks every 4 bars, and holds a long note every 8 |

`plain` plays while somebody teaches a loop, and when the form has another meter than the
pattern. The guide [Write a form](../docs/content/docs/guides/write-a-form.md#a-form-for-the-bass)
describes the text. This prints what a form does on a loop of 12 bars, for a name or for a
file:

```sh
cargo run -p bass -- show bass/forms/004-trading.txt --loop 12
```

### What the bass hears

With a form, the bass leaves room when the drums fill. It compares the last bar of every 4 with
what the drums played before. Two new strokes within a beat are a fill, when both are loud, a 4
or more in the notation, and the last 8 bars without a fill had neither, nor the last two ends of 4 bars. The kick,
the snare, the toms, and the crash count. A hi-hat, a ride, or a cowbell doesn't, because a
drummer who changes those changes the sound and not the groove.

The bass then leaves out the rest of the pattern in that bar, but not the note that leads to
another chord, and plays the next beat 1 louder. It always plays the whole part of its own
form. What it hears never adds a note. A fill that only shows in the last eighth of the bar
changes nothing.

The bass needs the end of 4 bars before it knows the groove. It starts again after Stop, after a bar
where the drums are silent, and with another pattern. With `plain`, it listens to nothing.

### A chord in the middle of a bar

A part of a form is for any chords, and a loop can go to another one while the part is on its
fifth or its third. The bass then plays the new root there, so that the change is heard. A
pattern alone plays what is written.

## Write a pattern

The patterns are text in [`patterns/`](patterns/), in the notation of [the
drums](../drums/README.md#write-a-pattern-as-text). `tempo`, `meter`, `swing`,
and `bars` are the same. In place of a drum, a line has a step of the chord:

```
# The root with the kick, and room for the snare. Bar 4 leads back.
tempo 104

bars 1 3
root 8--- --.. 8.7- --..
bar 2
root 8--- ..7. 8--- --..
bar 4
root      8--- ..7. 8--- ....
low-fifth .... .... .... 7---
```

- **A digit** begins a note, from `1` for the softest to `9` for the loudest.
  Each `-` after it holds it for one more step, and a dot is a rest.
- **One note at a time.** Two lines can't have a note at once, except with [`approach`](#the-steps).
- **In a shuffle,** write `swing 8 66.67`, also where the drums have a line of
  triplets. The bass takes a new chord at each eighth, and has to know where the
  second one is.

### The steps

| Step | The note |
|---|---|
| `root` | The root, or the bass note that the hand asked for, on the lowest place that the bass has |
| `third` | The third, or the fourth of a sus4. The fifth, when nobody played either |
| `fifth` | The fifth, above the root |
| `low-fifth` | The fifth below the root. Above it when the bass has no string that low |
| `seventh` | The seventh or the sixth. The octave, when nobody played one |
| `octave` | An octave above the root |
| `next-root` | In a chord loop, the root of the next chord, for a note that comes early. The root of this one, when there is no loop |
| `approach` | In a chord loop, a half step below the bass note of the next chord, or above it when the bass has no string that low. The fifth, when the next chord has the same bass note, or when there is no loop |

Both `approach` and `next-root` go to the chord of the next note in the pattern, so they're the
last notes before a change. **To choose what `approach` is when no other chord comes,** write another
step in the same place, with the same digit and length. That's the only place where two
lines have a note at once:

```
root     7- .. .. ..
third    .. 6- .. ..
fifth    .. .. 7- ..
seventh  .. .. .. 6-
approach .. .. .. 6-
```

This line walks up to the seventh, or into another chord. Without a loop, it always
plays the seventh. Use it where a player would walk, as in jazz, blues, and country. A
punk line stays on its root. Keep `root` for the first note of a bar, so that the bass
arrives.

A pattern can take all the lines of another one, and keep its own tempo and
swing:

```
tempo 164
swing 8 64
like texas-shuffle
```

**Each pattern has the number, the name, and the meter of a pattern of the
drums.** For a new one, write both. The numbers from 97 on are free for your own.
**Two lines say how a [form](#forms) uses the pattern,** and both are the same as [in the
drums](../drums/README.md#write-a-pattern-as-text). `form plain` is the form when nobody
chooses one. Write it where the pattern of the drums has it. `fill 4, else 2` says that bar 4
only goes with the fill of the drums, and that bar 2 plays there with a form. Leave it out when
your bar 4 also fits the groove.

To add a pattern to the image:

```dockerfile
FROM ghcr.io/liken-sh/midi-operator-bass:2027.1.5-001
COPY metal/097-double-kick.txt /patterns/metal/
RUN ["/bass", "index"]
```

## Listen to a pattern

```sh
cargo run -p bass --example preview /tmp/preview
```

Run it in `midi-operator/`. To listen to the forms, add the word `forms`:

```sh
cargo run -p bass --example preview /tmp/preview forms
```

This writes four MIDI files of 68 bars on a chord loop, with the drums on channel 10, the bass on
channel 2, and soft chords on channel 1. The bass hears the drums. For one file of your
own, name a form, a pattern, and a chord for each bar, such as `forms signpost half-time Am F C G`.

Without the word, it writes a MIDI file for each pattern, with the drums on channel 10, the bass
on channel 2, and the hand that plays the chords on channel 1. For three of them,
the hand also comes 40 ms early and 40 ms late. Two more files for each pattern have
the bass on a chord loop, `Am F C G` and `G C D C`. The second one has two chords in
each bar.
