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

Control Change 3 on the same channel selects a [form](#forms) from the next bar on. Its
value is the number of the form, and 0 is the default of the pattern or its style. A number
that the image doesn't have changes nothing.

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

## Forms

A form says what the drums do in the larger circles of a song, such as a fill every 8 bars
and the ride after 16. Our forms are text in [`forms/`](forms/):

| Number | Form | The default for |
|---|---|---|
| 1 | `plain` | the other styles |
| 2 | `signpost` | `rock` |
| 3 | `hold-the-one` | `funk` |
| 4 | `trading` | `soul` |
| 5 | `breath` | |

A number never changes its form after a release. `plain` adds nothing to the pattern. It
plays while somebody teaches a loop, and when the form has another meter than the pattern.
The guide [Write a form](../docs/content/docs/guides/write-a-form.md) describes the text.

This prints what a form does on a loop of 12 bars, for the name of a form or for a file:

```sh
cargo run -p drums -- show drums/forms/002-signpost.txt --loop 12
```

And this writes MIDI files of the forms on the patterns of their styles, so that you can
listen to them:

```sh
cargo run -p drums --example preview /tmp/preview
```

After the directory you can name one form, one pattern, and the bars of the loop, such as
`signpost half-time 12`. Run both in `midi-operator/`.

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
the names of the patterns and the forms.

- The file has one meter and one drum part. The notes can be on any channel.
- The tempo in the file is the one that the pattern feels best at. The clock
  decides how fast it plays.
- The number and the name can't be those of another pattern. To replace one of
  ours, give your file its name, such as `rock/001-straight-eighths.mid`.
- Your beat 1 can be up to 40 ms early. It still belongs to its bar, and a fill doesn't
  take it away.
- In one of our styles, your pattern gets the form of the style. A text can have a
  line `form plain`, and a MIDI file can't, so choose the form in the `Sequencer`.

## Write a pattern as text

Our patterns are text in [`patterns/`](patterns/), and the drums read it when they start.
Your own can be text too: name the file `<style>/<program>-<name>.txt`. To add one
of ours, write a file in the directory of its style, with the next free number:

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

Three more lines say how a [form](#forms) uses the pattern:

- **`time ride`** is the drum that keeps the time, which a form can change. Without the
  line, it's `hat`, and its open strokes go with it. Soft strokes of this drum are no ghost
  notes, so a form leaves none of them out. With `time snare`, as in a train beat, the time
  stays where it is, because nobody else plays the backbeat.
- **`fill 4, else 2`** says that bar 4 is a fill. A form has its own fills, so it plays bar 2
  there. With `plain`, the fill stays.
- **`form plain`** is the form of this pattern when nobody chooses one. Write it into a fill,
  and into a pattern that gives the room to somebody else.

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
the same. `testdata/plain.txt` has a checksum of what each pattern plays with `plain`. When
you change a pattern, the test prints the new one.
