# 13, The tuner is a program of its own

Proposed on 2026-12-29. Nothing is built.

`control` reads the keyboard and decides what the page shows. It also has a token that
lets it hear every microphone, and it streams all channels of the mixer all the time to
find the pitch of the loudest ones. Those are two jobs. [Root plan
109](../../plans/109-many-pods-play-one-session.md) gives each job a process of its own,
and the pod that reads the keyboard shouldn't be able to hear the room.

Processor time isn't the reason. The detector took 0.1% of a core of a laptop in a quiet
room, and 2% with three players.

## The design

- **A pod of its own,** `<recorder>-tuner`, for a `Recorder` with a screen and
  `spec.tuner`. It's the operator's binary with the argument `tuner`, and has a
  `ServiceAccount` of its own, which can hear the `Source`. The screen's pod loses that
  right and its volume for `audio-api`.
- **The operator gives it the `Source`, the channels, and the reference pitch** as arguments,
  as the listener gets its ports. So it reads nothing from the API server.
- **It serves its state as JSON lines** on `GET /state`, as the listener does. A line has each
  channel with a note, its pitch in hertz, how far it is from the note, and when it was
  last played. It also has `state` and `message`, which the page shows today, such as why the
  tuner failed. A line comes for each block of sound while a channel has a note, also when
  nothing changed, because `control` drops a pitch after 300 ms. `control` needs the pitch to tell a microphone's echo from a player in a
  take, and the time to light a dark screen.
- **`control` takes the last line and never waits for one.** A tuner that is gone, silent,
  or late shows no pitch. The age of a line is the time since it arrived, and `remoteClock`
  translates "last played", because the tuner can be on another machine. Without a line, the
  page says `starting` for 10 seconds, and then `failed` with the message of `TunerReady`.
- **It gives way to a session.** Its priority is below a recorder's. While the `Studio` isn't
  ready for a moment, the operator keeps the pod and its arguments, as `control` goes on
  today.
- **`TunerReady` keeps its reasons,** and gets the ones of a pod that doesn't start.
  `Recorder.status.tunerAddress` has the address.

Nothing on the page changes, and neither do the numbers of the detector. `control` keeps
the levels and the notes, and computes nothing from them.

It depends on no other plan, so it can be built at any time.

## What we set aside

- **A second container in the screen's pod.** It would share that pod's `ServiceAccount`.
- **The tuner in Rust.** The detector works and has its tests, and a new language would
  be a new detector.

## How we'll prove it

The tests of the detector move with it. A test of `control` ends the tuner while somebody
presses keys. On a machine with a mixer, we compare the pitch on the page, the delay from a
note to its letter, and the names that new layers get, before and after.
