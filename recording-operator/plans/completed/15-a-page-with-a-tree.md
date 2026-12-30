# 15, A page with a tree

Proposed and built on 2026-12-30. Nobody has read the page from the other end of a room yet.

Three things came out differently. The digits stay with their rows from 5 seconds after the page
opens, so a row that comes or goes moves no digit under somebody's finger. A microphone of a
group has a number only when a second one is loud too. And the examples in `screen/testdata`
have 7 rows below others. A test of the layout covers 8 to 14.

This is the first step of [root plan
110](../../../plans/110-a-chord-loop-that-every-sequencer-follows.md). It needs no chord loop, and
leaves room for one.

The main page has a row for each thing that makes a sound, and nothing says what belongs
together. The drums and the bass play the synthesizer, and their rows are at the other end of
the page from its sound. The rows of the `Sequencer`s are in the order of the alphabet, so the
bass is above the drums. While the clock runs, the number of the beat takes the place of the
tuner. And the foot names keys, while somebody with a guitar has only pads.

## The design

- **A tree.** A synthesizer's row has its sound, and below it, joined with thin lines, is
  everything that plays it: first its `Sequencer`s, and then its other parts. A drum kit has its
  microphones below it in the same way. A `Sequencer` that plays something else, or that plays
  through a `selector`, has a row of its own at the end.
- **The tuner keeps its place while the clock runs.** The tempo, the meter, the bar, and the
  beat are in small text below it. Only the count-in still has the large number, because there
  somebody waits for their entry.
- **The foot shows the pad beside its key,** such as `B` `pad 3` `tap`, from `spec.pads`. A pad
  has no place where its key does nothing.
- **An order that somebody chooses.** `spec.clock.sequencers: [drums, bass, click]` in the
  `Recorder` has the names of `Sequencer`s in the order of their rows. The others come after
  them, by their names, and a name that nothing has is ignored. Without the field, all are in
  the order of their names, as today. The keys never write it.
- **Less ink.** A line, a word, or a frame stays only when somebody would miss it from across
  the room.

**The digits follow the rows,** as today. In a room whose `Sequencer`s change their places,
another digit mutes the bass. That's the price of the tree, and it's paid once.

## How it fits into 1080 pixels

The studio that we drew has four inputs, three microphones, a phone with its parts, a
synthesizer, three `Sequencer`s, and one part. With the line for the chords of [plan
16](../16-a-chord-loop-learned-by-ear.md), its rows fill the page to the last pixel. A row of the
first level is 46 pixels high there, and one below it 40. So more rows make all of them lower:

| Rows below another one | First level | Below it | What gives way |
|---|---|---|---|
| 7, as drawn | 46 | 40 | Nothing |
| 8 | 43 | 37 | Nothing |
| 9 or 10 | 40 to 38 | 35 to 33 | The names below another one get the smaller text, 26 in place of 30 |
| 11 to 14 | 36 to 31 | 31 to 27 | All names get the smaller text |
| 15 or more | | | Two columns, as a crowded page has today |

The loop's line takes 68 pixels, and only while there is a loop or somebody teaches one. Nothing
is hidden to make room, because a row that comes and goes moves all the others.

## What we set aside

- **A field `order` on each `Sequencer`.** Two rooms can show the same one in different places,
  and a number in three objects is harder to read than one list.
- **The order in which they were created.** Nobody sees why it changes after one was deleted.
- **Frames around the groups.** We drew them, and they are more ink for the same thing.

## How we'll prove it

Root plan 109's rules for the page hold: the test with every key passes without a change except
for the digits, and we compare a picture of each page before and after. The examples in
`screen/testdata` get a room with 8 and with 11 rows below others, and a test checks that no
name is smaller than 26. Then people read the page from the other end of the room.
