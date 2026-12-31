# The bass

The bass is a program that plays on a MIDI clock. It follows the clock's chord loop,
or the chords that somebody holds on a keyboard. The image `midi-operator-bass` has
the program and its patterns. A `Sequencer` runs it, and [the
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

Program Change selects a pattern from the next bar on. A pattern plays only
while the clock has its meter. The notes are between E1 and D sharp 3, MIDI notes
28 to 51. After the last note of each bar, and at Stop, the bass sends All Notes Off
(controller 123) on its channel. So a note whose end got lost on the cable doesn't
silence it. This also ends the notes of somebody else who plays on the same
channel, so give the bass a channel of its own.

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
| `approach` | In a chord loop, a half step below the bass note of the next chord, or above it when the bass has no string that low. The fifth, when the next chord has the same bass note, or when there is no loop |

`approach` leads to the chord of the next note in the pattern, so it's the last
note before a change. **To choose what it is when no other chord comes,** write another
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

Run it in `midi-operator/`. It writes a MIDI file for each pattern, with the drums on channel 10, the bass
on channel 2, and the hand that plays the chords on channel 1. For three of them,
the hand also comes 40 ms early and 40 ms late. Two more files for each pattern have
the bass on a chord loop, `Am F C G` and `G C D C`. The second one has two chords in
each bar.
