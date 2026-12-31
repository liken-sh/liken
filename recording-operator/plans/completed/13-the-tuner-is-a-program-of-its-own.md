# 13, The tuner is a program of its own

Built on 2026-12-29. The tests hear the real tuner as a stream, with a fake `audio-api`
and a fake cluster. The numbers of the detector are the same as before, and so are the
pitches on the page and their times in a simulated room.

[Plan 24](24-the-tuner-hears-pipewire.md) moved the tuner to Rust and to PipeWire later. It has no
`ServiceAccount` any more, and runs on the machine with the audio interface.

What is different from the design below:

- **The reference pitch isn't an argument.** `control` names the note from the pitch in
  hertz, so an edit applies at once and replaces no pod. A line has no distance from a
  note either.
- **A line has no time, also not for "last played".** It says whether somebody holds a note
  now, and `control` counts from the arrival. So a clock that is behind has no effect, and
  nothing goes through `remoteClock`.
- **The tuner hears the sound only while somebody reads its state.** `control` does so
  while there is something to hear, and starts again at once when a mixer comes back.
- **While the `Studio` isn't ready, an update still replaces the pod,** with the arguments of
  before. The first pod can also start then, if the `Studio` still names the `Source`.
- **The pod prefers the node of the screen,** and leaves a node that doesn't answer after 15
  seconds. `TunerReady` has the reason `TunerUnreachable` then.

These drills haven't run: the comparison on a machine with a mixer that "How we'll prove
it" asks for, an update on a real cluster, a session that takes the tuner's place on a full
machine, and a machine that loses its power.

`control` reads the keyboard and decides what the page shows. It also has a token that
lets it hear every microphone, and it streams all channels of the mixer all the time to
find the pitch of the loudest ones. Those are two jobs. [Root plan
109](../../../plans/109-many-pods-play-one-session.md) gives each job a process of its own,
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
