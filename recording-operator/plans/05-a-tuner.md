# 05, A tuner

Proposed on 2026-12-25. Nothing is built.

The screen is already in front of the person who holds a guitar. A press of
`T` on its keyboard will turn it into a tuner: the note, large enough to
read from a few feet away, and how many cents it is off.

## The design

- **It listens only when you ask.** Between sessions the
  [live screen](completed/04-a-live-screen.md) captures no sound, and a tuner can't
  work without it: the mixer's meters have levels and no pitch. So `T`
  starts it, the page says that it's listening, and it stops at the next
  `T`, at the space bar, or after a minute with no note. It keeps no audio.
- **It reads the sound through `audio-api`**, which gives an authorized
  program a stream of a `Source` without a claim. So the interface stays
  free, and the space bar starts a session as fast as before.
- **It follows the channel that plays.** Pluck a string, and the loudest
  channel is the one that you see, by its name. It skips the channels of an
  instrument in the `Studio`, because a synthesizer has its own tuning.
- **The reference is A = 440 Hz**, and a field of the `Recorder` will
  change it. When a `Synthesizer` reports another master tune, the page
  will say so, because the guitar has to match it.

## What we measured

On 2026-12-25 a program outside the cluster read a mixer through
`audio-api` while a pod played a synthesizer. The sound of a note arrived 61
to 106 ms after the program asked for the note, and the request itself took
about 25 ms of that. That is fast enough to follow a peg that turns.

## Open question

- Should a session be able to show it too, for a tuning between two takes?
  The rows would then keep moving behind it.

## What we set aside

- **A pod of its own that claims the interface.** The recorder claims it
  too, so a session would wait for the tuner to leave.
- **The mixer's spectrum meter.** Its bands are far wider than a few cents.

## How we'll prove it

Tests give the detector plucked strings of known pitch, from the low B of a
five-string bass to the high E of a guitar, with hum and with a second
string that rings. On a machine with a mixer, compare it with a pedal
tuner.
