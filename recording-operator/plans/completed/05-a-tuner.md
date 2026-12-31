# 05, A tuner

Proposed on 2026-12-25. Built on 2026-12-26. We haven't yet tuned a real
instrument with it, compared it with a pedal tuner, or recorded a session
beside it. The tuner has a program of its own since
[plan 13](13-the-tuner-is-a-program-of-its-own.md), and hears PipeWire in place of `audio-api` since
[plan 24](24-the-tuner-hears-pipewire.md).

The live screen shows how loud somebody plays, and nothing about how well in
tune. It will also show the pitch: the note, how many cents it is off, and
how it moved through the last seconds. A guitarist tunes with it, and a
player of a trumpet or a violin plays a long note, listens, and then looks at
how it was.

## The design

- **It runs all the time, without a key.** A player has both hands on the
  instrument. A press of a key for each look would also hide what the live
  page shows.
- **`spec.tuner` of a `Recorder` turns it on**, and `referenceHertz` in it is
  the pitch of A4, 440 unless somebody sets another. Without the field, the
  pod can't hear any sound. That matters, because the microphones are then
  open while nobody records, also when the screen is dark. `spec.live` never
  needs sound, so the two are apart. The manual says this first.
- **Only the pitch leaves the memory of `control`.** It keeps a fraction of a
  second of sound, and writes none.
- **It reads the sound through `audio-api`**, which gives an authorized
  program a stream of a `Source` without a claim. So the interface stays
  free, and the space bar starts a session as fast as before. `control`
  presents a token for the audience `audio-api`, and no other container of
  the pod can read it.
- **It can hear only the `Source`s of its `Studio`.** The operator writes
  their names into the one `ClusterRole` that the screens with a tuner have.
  All such screens of a cluster share it, so one can also hear the `Source`s
  of another `Recorder` that has a tuner.
- **The pitch has a place of its own at the top of the page**, with the name
  of its channel. It is there on Ready and during a session, and no row moves
  when somebody starts to play. Plan 06 has the page.
- **It shows the players, and not every microphone.** A microphone also hears
  the instrument next to it. A channel with the same note as a louder one, or
  an octave of it, shows none. The returns of an instrument in the `Studio`
  show none either, because its notes are known.
- **A held note lights a dark screen.** Half a second of one pitch is music,
  and a voice or a truck isn't. So a player never has to touch the keyboard.
- **A session never depends on it.** When the tuner can't listen, the page
  says so in one quiet line, and everything else goes on.

## What we measured

On 2026-12-25 a program outside the cluster read a mixer through
`audio-api` while a pod played a synthesizer. The sound of a note arrived 61
to 106 ms after the program asked for the note, and the request itself took
about 25 ms of that. That is fast enough to follow a peg that turns.

On 2026-12-26 we measured the detector that we built:

- In the tests, a synthetic plucked string was at most 1.7 cents off while
  another string rang.
- A wider run had about 1,500 synthetic plucks. The largest error was 9 cents,
  and 3 plucks got a wrong octave.
- The tuner listened to a real mixer with 18 channels in a quiet room for 30
  seconds and showed no pitch.

The detector can't tell a steady sung vowel from an instrument, so a voice that
holds one pitch for half a second lights a dark screen too.

## What we set aside

- **A pod of its own that claims the interface.** The recorder claims it
  too, so a session would wait for the tuner to leave.
- **A page of its own behind the key `T`.** That was the first design. It
  opened the microphones only on request, and was no use to somebody who
  practices, because each look needed a hand.
- **The pitch in the recorder.** It has the samples of a session already, but
  only during one, so there would be two tuners.
- **The master tune of a synthesizer on the page.** A guitar has to match it
  when it isn't 440 Hz, but `midi-operator` doesn't report it yet.
- **The mixer's spectrum meter.** Its bands are far wider than a few cents.

## How we'll prove it

Tests give the detector plucked strings of known pitch, from the low B of a
five-string bass to the high E of a guitar, with hum and with a second string
that rings, and long notes of a wind instrument with a vibrato. On a machine
with a mixer, compare it with a pedal tuner, and record a session beside it
that has no gaps.
