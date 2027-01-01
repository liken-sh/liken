---
name: write-a-form
description: "Write a form for the drums or the bass of midi-operator: a text that says when the fills, the crashes, the change to the ride, and the walks of the bass come in the larger circles of a song, such as every 8, 16, and 32 bars. Look at it with the show command, listen to it as MIDI files, and add it to an image. Use when the drums or the bass should do more, less, or something else at the end of a part, when a fill comes in the wrong bar of a chord loop, or when a style needs a form of its own."
---

This skill is the guide at https://liken.sh/midi/docs/guides/write-a-form/, emitted for agents. Before the first command that reaches a cluster, run `kubectl config current-context` and confirm that it names the cluster the person means. A `liken` command that takes a deployment directory reaches that directory's cluster, whatever the context is.

# Write a form

A pattern is the groove, and a form is what a drummer does around it: a fill at the end of 8
bars, a crash after it, the ride cymbal for the second half. The image
`midi-operator-drums` has five forms, and each one works on every pattern in its meter:

| Number | Form | What it does | It's the default for |
|---|---|---|---|
| 1 | `plain` | The pattern, and nothing else | every other style |
| 2 | `signpost` | Short and long fills, a crash after the long ones, and the ride after 16 bars | `rock` |
| 3 | `hold-the-one` | No fills. Turns leave something out, and a break comes after 32 bars | `funk` |
| 4 | `trading` | Two fills in turn with a small lift between them | `soul` |
| 5 | `breath` | Turns are waits, and the 32 bars end with a stop | |

The default holds for patterns in 4/4. A few patterns have `plain` as their own default,
because they're fills already or have room for somebody else. While somebody teaches the
clock a [chord loop](https://liken.sh/midi/docs/guides/follow-a-chord-loop/), the drums always play `plain`.

The bass has forms with the same names and numbers, and [the last section](#a-form-for-the-bass)
says how they differ.

## 1. Look at a form

```sh
docker run --rm ghcr.io/liken-sh/midi-operator-drums:<version> show signpost --loop 12
```

```
signpost on a loop of 12 bars, 48 bars until it begins again

   1  .... .... ...S
  13  .... .... ...L
  25  rrrr rrrr rrrS
  37  rrrr rrrr rrrB

  .  the pattern
  S  each 8 bars: play one of short-snare, short-gap, short-toms
  L  each 16 bars: play one of long-run, long-steps, then crash 8, then hard
  r  after each 16 bars: change time to ride
  B  each 32 bars: play one of big-answers, big-run, then crash 9, then hard
```

Each character is a bar, and each line goes once around the loop. Leave `--loop` out for a
song without one.

## 2. Write the text

Name the file `<number>-<name>.txt`, such as `106-two-halves.txt`. Our forms are
[in the repository](https://github.com/liken-sh/liken/tree/main/midi-operator/drums/forms).
Forms of ours can come with each release, so take a number from 100 to 127 if yours stays
with you.

```
# A lift and a fill take turns, and the ride comes after 16 bars.
default for blues

each 8 bars:  play lift, roll in turn, then crash 7
each 16 bars: change time to ride
strength 6
ghosts 80%

part lift from beat 4
hat   ... ... ... 5.5
snare ... ... ... 7.7
kick  ... ... ... 8..

part roll from beat 3
snare     ... ... 567 ...
high-tom  ... ... ... 88.
floor-tom ... ... ... ..8
kick      ... ... 8.. 8..
```

First come the settings:

- **`default for blues`** makes it the form of this style when nobody chooses one. The line
  can have several styles, each style has at most one form, and a file without the line is
  never a default.
- **`meter 3/4`** is the meter of the form. Without it, it's 4/4. In another meter, the drums
  play `plain`.
- **`strength 6`** makes each note up to 6 softer or louder, by chance, of MIDI's 127. The
  kick, the snare, and the crash vary less, because they carry the beat. It can be 0 to 20.
- **`ghosts 80%`** plays 8 of 10 ghost notes of the pattern's snare, and chance chooses them. The
  notes of a part always play, and so does a snare that keeps the time, as in a train beat.

## 3. Choose the circles

`each 8 bars:` says what happens in the last bar of every 8. The number can be 2, 4, 8, 16,
32, or 64, and each one has a single line. When two circles end in the same bar, the longer
one plays.

`play` puts a part into that bar:

| After `play` | What the drums do |
|---|---|
| `fill` | They play this part every time |
| `one of a, b, c` | Chance chooses |
| `the pattern` | They play on, and leave this turn to somebody else |
| `a, b in turn` | The parts take turns. With `, from either` after it, chance chooses who begins |
| `a and b` | Both parts play in one bar. They need other beats or other drums, because the second one takes the place of the first |
| `lift, 1st of 2` | They play the first of two turns, and leave the second one to somebody else, such as the bass |

`then` says what comes on beat 1 after the bar. `then crash 8` adds a crash cymbal, and
`then hard` makes the kick and the snare a step louder. Both come only when these drums
played the turn before.

`change` changes the groove after the circle, and the next time changes it back. So
`each 16 bars: change time to ride` has the hi-hat in the first 16 bars, and the ride in
the next 16:

| After `change` | What changes |
|---|---|
| `time to ride` | The drum that keeps the time, and with the hi-hat also its open strokes. When the pattern has the ride already, it goes to the hi-hat. A snare that keeps the time stays |
| `pattern to half-time` | The pattern, to another one in the same meter |
| `bar 2 of 4 to hole` | One bar of every 2 or 4, to a part |
| `add claps` | A part comes on top of every bar |
| `add claps in bars 1 2 3 of 4` | It comes on top of these bars only. It can be bars of 2 or 4 |
| `ghosts to none` | The pattern's snare leaves its ghost notes out |

A line can have several of these, with commas between them.

When the longest circle ends, the form begins again: chance chooses anew, and `in turn`
and `1st of 2` start with the first one. For a `change`, that's after twice its bars, because
it has to change back. So parts that take turns need a longer circle beside them. In the
example that's `each 16 bars: change`, and the form begins again after 32 bars.

**On a chord loop, a circle always ends with the loop.** A loop of 4 bars goes around twice
for 8 bars. On a loop that the circle doesn't divide, the bars are counted back from the
loop's end. So on 12 bars, a turn of every 4 bars comes in the bars 4, 8, and 12, and one of
every 8 bars comes only in bar 12. `show` prints where they are.

## 4. Write the parts

A part is one bar, in the same notes as a pattern: one character for each step, `1` to `9`
for how loud, a dot for a rest, and `f` for a flam.
[The README of the drums](https://github.com/liken-sh/liken/blob/main/midi-operator/drums/README.md#write-a-pattern-as-text)
has the names of the drums. 16 characters are sixteenths, and 12 are triplets. The part swings
as the pattern does that it plays with. On a pattern that is written in triplets, such as most
of the blues, straight eighths and sixteenths move to the triplets. One fill in triplets
makes no such pattern.

- **`part lift from beat 4`** takes the place of the pattern from beat 4 on, and the pattern
  plays before it. `from beat 4.5` begins on the "and". Without it, the part is the whole bar.
- **`part space only snare`** takes the place of the snare only, and the other drums go on.
- **`part lift for disco, train-beat`** has other notes for these patterns. Write it after
  `part lift`, which is for all the others. It begins on the same beat and takes the same place.

Put a kick under a fill, so that people who play along keep the beat. When a part leaves a
hi-hat open, the foot closes it on the next beat where the hi-hat has no stroke.

## 5. Add it to an image

```dockerfile
FROM ghcr.io/liken-sh/midi-operator-drums:<version>
COPY 106-two-halves.txt /forms/
RUN ["/drums", "index"]
```

The last line checks the form and writes the list that the operator reads. A mistake stops
the build, with the file and the line. To see the form before you build:

```sh
docker run --rm --user "$(id -u)" -v "$PWD:/work:ro" ghcr.io/liken-sh/midi-operator-drums:<version> \
  show /work/106-two-halves.txt --loop 8
```

To listen to it, put it into `drums/forms/` of a clone of the repository, and run this in
`midi-operator/`:

```sh
cargo run -p drums --example preview /tmp/preview two-halves half-time-shuffle 8
```

It writes a MIDI file of 33 bars with that form, that pattern, and a loop of 8 bars. Without
the pattern, you get a file for each one that the form is a default for.

[Run a sequencer](https://liken.sh/midi/docs/guides/run-a-sequencer/) shows how to run your image.

## A form for the bass

The image `midi-operator-bass` has the same five forms, and you write one in the same way. Give
your form the number and the name of the drums' form that it goes with. Then the turns of
both come in the same bars.

```
# The bass answers the lift of the drums every 8 bars, and climbs into the second half.
default for blues

each 8 bars:  play walk
each 16 bars: play climb, then hard
strength 5

part walk from beat 3
root     .... .... 7--- ....
approach .... .... .... 7---

part climb from beat 3
third    .... .... 7--- ....
fifth    .... .... .... 7-..
approach .... .... .... ..7-
```

- **A line has a step of the chord and not a drum,** and `-` holds a note.
  [The README of the bass](https://github.com/liken-sh/liken/blob/main/midi-operator/bass/README.md#the-steps)
  has the steps. `approach` leads to the next chord, and `next-root` plays its root early.
- **A chord can change in the middle of a part.** When a chord of the loop begins there and the
  part has its fifth or its third, the bass plays the root.
- **The bass plays one note at a time.** When a part begins, a note of the pattern that still
  sounds ends. An `add` comes only where the bass has a rest, and it ends before the next
  note.
- **`then hard`** makes the first note of the next bar a step louder, when it's on beat 1.
- **`strength`** varies all notes alike.
- **The bass has no `only`, `then crash`, `time to`, or `ghosts`.** `index` and `show` say so,
  with the line.

To leave the turn to the drums where they fill, write `play the pattern` for that circle. A bass
that [hears the drums](https://github.com/liken-sh/liken/blob/main/midi-operator/bass/README.md#what-the-bass-hears)
then leaves room for the fill, and it always plays the whole part of its own form.

Look at the form with `show` of the image `midi-operator-bass`, copy it to `/forms/` there, and
end the Dockerfile with `RUN ["/bass", "index"]`. In a clone of the repository, put the form
into `bass/forms/` and the one of the drums into `drums/forms/`. This writes a MIDI file of both, on
a loop with a chord for each bar:

```sh
cargo run -p bass --example preview /tmp/preview forms two-halves half-time-shuffle C F C G
```
