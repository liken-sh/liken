# The drums

The drums are a program that plays drum patterns on a MIDI clock, and an image,
`midi-operator-drums`, that has the program and its patterns. A `Sequencer` runs
it ([plan 02](../plans/completed/02-a-clock-and-sequencers.md)). The program needs three
variables, and any container that has them can run it:

| Variable | What it names |
|---|---|
| `MIDI_DEVICE_CLOCK` | The MIDI device that the clock comes from |
| `MIDI_DEVICE_OUT` | The MIDI device that the notes go to. It can be the same one |
| `MIDI_CHANNEL_OUT` | The channel of the notes, from 1 to 16 |

The notes follow the General MIDI drum map. Program Change selects a pattern
from the next bar on. A pattern plays only while the clock has its meter.

## The numbers

Each style has twelve programs, and 97 to 128 are free for your own patterns. A
number never changes its pattern after a release, because people store it.

| Style | Programs |
|---|---|
| `rock` | 1 to 12 |
| `blues` | 13 to 24 |
| `funk` | 25 to 36 |
| `soul` | 37 to 48 |
| `jazz` | 49 to 60 |
| `country-folk` | 61 to 72 |
| `ballad` | 73 to 84 |
| `latin` | 85 to 96 |

## Play your own MIDI files

Name each file `<style>/<program>-<name>.mid`, start from the image, and list
the files again:

```dockerfile
FROM ghcr.io/liken-sh/midi-operator-drums:2027.1.5-001
COPY metal/097-double-kick.mid /patterns/metal/
RUN ["/drums", "index"]
```

The last line checks every file. It fails the build with the reason when the
drums can't play one, and it writes `/sequencer.yaml`, where the operator reads
the names.

- The file has one meter and one drum part. The notes can be on any channel.
- The tempo in the file is the one that the pattern feels best at. The clock
  decides how fast it plays.
- The number and the name can't be those of another pattern. To replace one of
  ours, `COPY` your file over it.

## Write a pattern as text

Our patterns are text in [`patterns/`](patterns/), and the build makes a MIDI
file from each. To add one, write a file in the directory of its style, with
the next free number:

```
# A comment that says what a guitarist can expect.
tempo 104
late snare 4

bars 1 2 3
hat   7.5. 6.5. 7.5. 6.5.
snare .... 8... .... 8..2
kick  8... .... 8.6. ....
bar 4
snare .... 8... 6677 8899
kick  8... .... 8... 8...
```

- **`tempo`** is in quarter notes a minute, also in 6/8.
- **`meter 3/4`** sets the meter. Without it, it's 4/4.
- **`bars 1 2 3`** says which bars the lines below it are in. A bar can be in
  several sections, and all their notes play.
- **A line of a drum** has one character for each step, and all steps have one
  length. 16 steps in 4/4 are sixteenths, 8 are eighths, and 12 are triplets.
  Spaces are only for the eye. `1` is the softest stroke and `9` the loudest, a
  dot is a rest, and `f` is a flam. On a snare, 2 and 3 are ghost notes.
- **`swing 8 62`** moves every second eighth to 62 percent of the way from one
  beat to the next. 50 is straight, and 67 is a triplet. `swing 16 58` does it
  with sixteenths. A line of triplets stays as it is.
- **`late snare 8`** and **`early ride 3`** move a drum by milliseconds. The
  first beat of a bar is never early, because another pattern may play the bar
  before.

The drums are `kick`, `snare`, `rim`, `clap`, `hat`, `pedal`, `open`, `ride`,
`bell`, `crash`, `splash`, `floor-tom`, `low-tom`, `mid-tom`, `high-tom`,
`tambourine`, `cowbell`, `shaker`, `claves`, `guiro`, `long-guiro`,
`high-bongo`, `low-bongo`, `mute-conga`, `open-conga`, `low-conga`,
`high-timbal`, and `low-timbal`. Close an `open` hi-hat with `hat` or `pedal`,
as a drummer does. The synthesizer then ends its sound.

A pattern is 2 or 4 bars long. In a fill, each bar works alone, because the
number of the song's bar decides which one plays. With a
[chord loop](../docs/content/docs/guides/follow-a-chord-loop.md), the place in the loop
decides it, and the last bar of the loop plays the last bar of the pattern.

`make test-drums` in `midi-operator/` plays every pattern on a clock and compares
the notes with the text. It also finds two patterns of a style that are nearly
the same.
