# 04, A clock that says the chords

Proposed and built on 2026-12-30: the message, the place in the loop for the drums and the
bass, and the bass. The fills and crashes of the drums aren't built. They are step 5 of root
plan 110, with the design below.

Two things about the step `approach` came out differently:

- **It leads to the chord of the pattern's next note,** which isn't always the next chord of
  the loop. When the pattern has another note before the change, this one doesn't lead. The
  target is the chord's bass note, so the bass leads to E before C/E. The lowest string has
  nothing below it, so the bass leads down to it from the F above.
- **It may share a place with another step,** with the same digit and length. The other step
  plays when no other chord comes, and without a loop. So 16 of the 29 lines now lead to the
  next chord somewhere, and all of them play without a loop what they played before.

The drums and the bass of the release 2026.12.30-006 played the same bytes with and without the
messages. We ran that by hand, 396 times for each, because the code of a release isn't in the
tree. The ticks on the MIDI cable of a drum machine haven't been measured yet, and nobody has
played to the loop.

[Root plan 110](../../../plans/110-a-chord-loop-that-every-sequencer-follows.md) has the whole
idea. This plan has the message with the chords, and what the bass and the drums do with it.
[`recording-operator` plan 16](../../../recording-operator/plans/16-a-chord-loop-learned-by-ear.md)
has where the chords come from.

[Plan 03](03-a-bass-that-follows-chords.md) wanted to send the next chord as held
notes, one bar early, on an entry `ahead` of `spec.hears`. Nobody built that. This plan replaces
it.

## The message

The sender of a `MidiClock` can say what the chords of a bar are. It's a SysEx message of 24
bytes, on the clock's cable:

```
F0 7D 6C 6B 01  bar bar  place length round state  chord chord  F7
```

| Bytes | Meaning |
|---|---|
| `7D 6C 6B 01` | 7D is MIDI's number for a message without a maker. Then come the letters `lk` and the version |
| `bar bar` | The number of the bar that this is about, as in the Bar Marker: the low 7 bits first |
| `place`, `length` | The place of that bar in the loop, from 1, and how many bars the loop has |
| `round` | How often the loop has gone around since it began, from 0. After 127 it's 0 again |
| `state` | 0 for a loop that plays, and 1 while somebody teaches it |
| `chord`, twice | 6 bytes: `beat` from 1, `root` and `bass` from 0 for C to 11 for B, and then `third`, `fifth`, and `seventh` in half steps above the root |

- **A half step is all that a program needs.** The third of a chord is the note `root + third`,
  so nobody has to know the names of chords. Am is `1 9 9 3 7 0`. A 0 means that the chord
  doesn't have that note, or that nobody knows it.
- **A bar with one chord** has 0 as the `beat` of the second one. A bar before the first chord
  that anybody knows has 0 in both.
- **It comes at the last beat of the bar before.** At that beat's first tick the sender
  describes the next bar, and half a beat later the one after it. So a program always knows the
  chord that comes after the bar that plays. One that starts late joins at the next bar, or at
  the one after it.
- **A correction comes at once.** The sender repeats the bars that changed, also the one that
  plays. The newest message about a bar counts.
- **A bar without a message has no loop,** and neither has one with the `length` 0. The sender
  needs the second form only to take back a bar that it described already, when somebody turns
  the loop off. Without a loop it sends what it sends today. After the bar 8190, MIDI has no
  number for a bar, so there is no message either. That's more than four hours at 120.

A program that doesn't know this message ignores it. We read the parsers of our click, our
drums, our bass, and the operator, and each one leaves out such a message in the releases of
today. A drum machine on a `MidiConnection` from the clock leaves it out too, because it isn't
from its maker. On its cable the message takes 8 ms. Two of them at once could hold up a tick at
a fast tempo, so there is half a beat between them.

### Why not another way

| Way | Why not |
|---|---|
| **Held notes on a port of their own** | Every `Sequencer` needs one more cable, and the sender too. A conductor, a click, drums, a bass, and the recorder of their notes have all 8 cables of the second and third card today. More cards take a restart of the machine. And notes can't say where the loop begins again |
| **Held notes on the clock's cable** | They need no cable. But a drum machine or a synthesizer that follows the clock would play them |
| **HTTP from the conductor** | A `Sequencer` has only MIDI, and works without a network. The message would also arrive at any time, and not in order with the ticks |
| **A file, such as a `ConfigMap`** | The kubelet can take a minute to update it |
| **"Set Chord Name" of MIDI 2.0** | It's the only standard message for a chord. A virtual cable carries the bytes of MIDI 1.0, which has no form for it |

Notes stay the way in which a hand says a chord, through `hears`. A small `Sequencer` could play
the loop as held notes for an arpeggiator. It would need nothing more than this message.

## What a pattern does with the loop

**The place in the loop decides which bar of a pattern plays,** and not the number of the bar.
Somebody can begin a loop at bar 7. The fourth bar of a pattern leads back to its first one, and
that has to happen at the end of the loop. So the last bar of a loop plays the last bar of the
pattern, whatever the length. A loop that is shorter than the pattern goes around until it's as
long, and that whole stretch counts as one. Otherwise a loop of one bar would play the way back
each time. `round` says where in it a bar is, also to a program that just began. The drums and
the bass share the code for this. It's in the same release as the bass, because otherwise the
two would disagree about the bar.

**The bass:**

- With a loop, it plays the chord of the message, and ignores the hand on the keyboard.
- **The step `approach` now leads to the next chord,** from a half step below its root. That's
  what plan 03 wanted `ahead` for. In a bar with two chords, the next one can be in the same
  bar. Before the same root, and without a loop, `approach` stays the fifth.
- **Its lines have to be written for this.** Only 2 of the 29 lines that we wrote have an
  `approach` today, both at the end of bar 4. A walk to the next chord suits jazz, blues, and
  country, and not a punk line. So we go through the lines by hand, and let people hear them. A
  rule that changes the last note of every line would be less work and wrong in half of the
  styles.
- While somebody teaches the loop, it's silent.
- Without a third, its step `third` plays the fifth, as today.
- In a bar without a loop, it follows the hand, as today.
- **`hears` becomes optional for it.** Without an entry `chords`, it plays only with a loop.
  Today it ends with an error. A guitarist without a MIDI keyboard saves a cable that way.

**The drums,** in the last step:

- In the last bar of the loop, they play the fill of their style. On beat 1 of the next time
  around, they add a crash.
- With a loop of fewer than 4 bars, they do it only at the end of the stretch above, so never
  more often than each 4 bars.
- They play the fill also while somebody teaches the loop, so that everybody hears the end
  coming.
- All fills are in 4/4 today, so 3/4 and 6/8 get only the crash. Somebody who chose a fill as
  the pattern gets that one, as today.

The click changes nothing.

## Steps

They are parts of the steps of root plan 110:

1. With step 2: the message in the packages `chord/` and `clock/`, the place in the loop for
   both, the bass, and a page of the manual with the message and an example of a few lines. The
   names of chords, such as `Am` or `C/E`, get their reader in `chord/` too, because
   `recording-operator` will import it.
2. With step 5: the drums.

## How we'll prove it

- One list of bytes is in the tests of the conductor, of the bass, and of the drums.
- The bass and the drums of the last release run in a test on a clock with the new message, and
  play the same notes as without it.
- The bass plays every pattern on every kind of chord with a next one, and stays in its range.
  Its last note before a change is a half step from the root where the pattern has `approach`.
- A bass joins in the middle of a loop, a chord is corrected 1 tick before and after its bar, a
  loop goes away while it plays, and a loop of 1, 3, 5, and 12 bars goes around under a pattern
  of 4.
- The preview of plan 03 renders the bass with a loop and drums, for people to hear.
- On a real clock with a drum machine: do the ticks stay even on its MIDI cable at 200 beats per
  minute?

## What isn't known

Whether a fill each 4 bars is too much. People have to play with it. The rule can become 8 bars
without a change of the message.
