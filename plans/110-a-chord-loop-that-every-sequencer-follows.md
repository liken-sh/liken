# 110, A chord loop that every Sequencer follows

Proposed on 2026-12-30. On the same day, step 1 was built, and a part of step 2: the message on
the clock, the drums that keep the bars of their pattern with the loop, and the bass that plays
it. Then the page got the line of the loop, the keys to type it, and `L`, which learns it from a
MIDI keyboard. The chords in the file of a session, and steps 3 to 5, are still open.

Somebody plays Am, F, C, and G on a guitar, again and again. The drums and the bass of [root
plan 109](109-many-pods-play-one-session.md) can play with them, but the bass follows only a
hand on a MIDI keyboard. It hears each chord when it's already there, so it can't lead to the
next one. And a guitarist has no hand free for the keyboard.

We'll add a **chord loop**: a row of bars with up to two chords in each, which goes around while
the clock runs. A person teaches it by playing it once, or enters it by hand. Then every
`Sequencer` knows the chord of now, the next one, and where the loop begins again. Without a
loop, everything stays as it is.

## Who does what

| Job | Who |
|---|---|
| Keep the loop | The `Recorder`, in `spec.clock.loop`, beside the tempo and the meter |
| Know which bar of it plays, and tell the `Sequencer`s ahead of time | The conductor, on the `MidiClock` |
| Play to it | Each `Sequencer`. The bass plays the chord and leads to the next one, and the drums play a fill before the loop begins again |
| Hear which chord somebody plays, from keys or from sound | **The chord finder, new,** in a pod of its own |
| Turn a key, a pad, and what the chord finder heard into the loop | `control`, which writes the `Recorder` |

Three ways to fill the loop have one result, the same field. `kubectl` can write it too.

## The contract between the components

- **From a person to the clock:** `spec.clock.loop` of a `Recorder` ([`recording-operator` plan
  16](../recording-operator/plans/16-a-chord-loop-learned-by-ear.md)).
- **From the clock to a `Sequencer`:** one short MIDI message for each bar, about a beat before
  it, on the cable that every `Sequencer` has already ([`midi-operator` plan
  04](../midi-operator/plans/completed/04-a-clock-that-says-the-chords.md)). It needs no other cable, no
  new claim, and no change of a `Sequencer` object. Somebody can write a `Sequencer` of their
  own from the description of that message and a MIDI library.

The API server is in none of the timing. A chord goes through it once, when somebody learns or
corrects it, and the conductor then has the whole loop.

## The order

Each step is a release that is useful without the next:

1. **The page.** Rows as a tree, the pads beside their keys, a tuner that keeps its place, and
   an order for the `Sequencer`s ([`recording-operator` plan
   15](../recording-operator/plans/completed/15-a-page-with-a-tree.md)).
2. **The loop, and the bass on it.** First entered by hand or with `kubectl`, then learned from
   the MIDI keyboard. The drums keep the bars of their pattern with the loop.
3. **The chord beside the tuner.** While somebody plays, the page names the chord that it hears,
   with or without a loop or a clock. This shows every day how good the chord finder is with a
   guitar, before anything depends on it.
4. **The loop from the guitar,** with the same key.
5. **Drums that react:** a fill in the last bar, and a crash where the loop begins again. [`midi-operator` plan
   07](../midi-operator/plans/completed/07-forms-for-the-drums-and-the-bass.md) has the design, for the drums
   and the bass.

## What we set aside

- **A kind of its own for the loop.** A room has one loop at a time, and its tempo and meter are
  in the `Recorder` already. A list of loops to choose from can become a kind later.
- **The loop in the `MidiClock`.** The sender decides what is on a clock, as with the tempo. The
  conductor would need access to a second object, which belongs to the whole cluster.
- **A program that follows chords without a loop.** It hears a chord after the strum, so it's
  late each time. The bass does that for a hand on the keyboard, and goes on doing it.
- **A model that finds the chords.** A small piece of arithmetic hears the roots well enough to
  begin with, and needs no graphics card.

## Later

Sequencers that play live in a song (root plan 109, part 3) can take the loop from the session
of that song. A program that finds the chords of a recorded song would write the same list.
