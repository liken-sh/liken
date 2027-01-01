# 27, A picture of the pads, and a key for the form

Proposed and built on 2027-01-01. Nobody has read the squares from some steps away on a real monitor
yet, and no pad has selected a form in a studio.

A pad does what a key does ([plan 14](14-pads-as-keys.md)), and the page says "pad 8" beside the
key J. Somebody with a guitar in their hands forgets which pad that is, and so they hardly use the
pads. Also, the drums and the bass of `midi-operator` have forms now (its
[plan 07](../../../midi-operator/plans/completed/07-forms-for-the-drums-and-the-bass.md)), and no key changes them.

## The key for the form

`\` selects the next form, and shift and `\` the one before.

- It writes `spec.form` of every `Sequencer` that the clock leads, that lists forms, and whose `status.form`
  is the one that changes, so drums and a bass stay together. One that plays another form stays as
  it is, because a person chose that by hand.
- The forms go around in the order of their numbers. Where the next one is the default of the pattern
  that plays, the key removes `spec.form`, so that a change of the pattern brings its own form again.
- A form in another meter than the clock is left out.
- The live view shows the form on a second line under the pattern. In a small row it comes after the pattern
  in the same line. A change that waits for the next bar looks like a pattern that waits.
- Without forms, the key does nothing and no page names it.

It works wherever `]` works, in the same way.

## The picture of the pads

The foot of each page draws the pads as they lie, and each square says what its pad does now:

| | | | |
|---|---|---|---|
| record | songs | teach loop | stop the drums |
| | next form | tap tempo | next pattern |

- **The keys that no pad has** stay at the right of the squares, as they are today, in two lines. `/`
  is the last of them. `[` is only in the list of all keys.
- **A pad that does nothing now** is a thin outline without words. So the picture keeps its shape, and
  a person learns one place for each pad.
- **Each square names its key,** because the computer keyboard does the same.
- **A square is red while a hit of it ends a recording,** and only then.
- **The space bar stays in the upper corner** with its long words, without "pad 5". Its square says
  `record` or `stop` too.
- **The marks of the time** go to the upper end of their lines on the live view, which makes the room for the
  second line. No other row, and neither the tuner nor the chords, loses a pixel.
- **A warning** takes the place of the other keys, and a long one also the lower line of squares. It never
  takes the one that says `stop`.
- **The list of all keys** has a larger map with the numbers that are printed on the pads, in place
  of "pad 5" in each line.
- **A recorder without `spec.pads`** has the foot of today, with `\` in it.

`spec.pads.rows` says how the pads lie: a list of rows from the top, each a list of notes from the left. The
default is `[[40, 41, 42, 43], [36, 37, 38, 39]]`. A note without a key is a pad that does nothing. The foot has
room for 2 rows of 4. A larger picture is only in the list of all keys, and the foot then names the
pads by their labels, as today. So does a pad that isn't in `rows`.

## Two other pads in the default

| | | | |
|---|---|---|---|
| 5 `space` | 6 `enter` | 7 `backspace` | 8 `j` |
| **1 `esc`** | **2 `\`** | 3 `b` | 4 `]` |

- **Pad 1 was `left`, a bar back in a song.** Pad 6 goes into the songs, and no pad came out again. The bar back
  stays on the computer keyboard, and a person who wants it on a pad gives `spec.pads.keys` a list.
- **Pad 2 was `right`.** On the live view, both arrows opened a bar of the chord loop for typing, which
  needs the computer keyboard anyway. A pad never opens a bar any more.
- **Pad 1 is below `stop`.** In a take and while a session is recorded, `esc` does nothing. Between the takes of a
  song, it says what it ends before somebody hits it.

## A quick second hit of `enter` counts once

Plan 14 let it count, because two quick hits open the songs and then a song. In a jam, a second hit by accident
then opens a song, which stops the drums. So `enter`, and `esc` with it, now follows the rule of `space`: a
second hit within 0.7 seconds does nothing. The key `enter` of the computer keyboard counts each press as before.

## How we'll know

- Each page has pictures in the tests: a jam, a recorded jam, a song at rest, a take, teaching a loop, the most
  crowded page, lost pads, a warning on each of them, and a recorder without pads.
- The words of each square come from the same place as the hint of its key, so that they can't differ.
- A test of each page hits all 8 pads and finds that only a pad with a word does something.
- Somebody reads the squares from some steps away on a real monitor.

## What we set aside

- **Two lines of hints with small dots for the place.** A dot can't be read from a few steps away, and the
  line can't say that a pad does nothing.
- **The drums below `stop`, for a neater order.** A hit that lands one pad too high would end a recording.
- **One pad with two meanings on one page,** such as an arrow that selects the form while the drums
  play. That's what people forget.
- **A number of pads for each row in place of `rows`.** It can't describe a keyboard whose notes lie in another
  order.
