---
title: recording-operator
---

# `recording-operator`

`recording-operator` records a practice, a rehearsal, or a concert from
the audio interface of your studio. You get one file for each
instrument, and you don't have to watch a computer while you play. You
create a `Recording`, play, and set `armed` to `false` at the end. The
operator then moves the files to your archive, such as a file server.

During the session, the audio goes to a disk of the machine that has
the interface, so a network failure doesn't interrupt it. If the pod
dies or the machine restarts, the recording continues in the same
files. The time without audio becomes silence on every track, and the
`Recording` counts it as a gap.

Start here:

* [Install](/docs/guides/install/) the operator, and create the two
  volume claims that it writes to.
* [Record a session](/docs/guides/record-a-session/) from start to end.
* [Start and stop with a keyboard](/docs/guides/start-and-stop-with-a-keyboard/),
  with a screen that shows whether the room is being recorded.
* [Play along to a song](/docs/guides/play-along/) from a phone, without the part
  that you play yourself.
* [Record a song in layers](/docs/guides/record-a-song-in-layers/), one part over
  the other.
* [Play with a click and drums](/docs/guides/play-with-drums/) that a synthesizer plays.
* [Troubleshoot a session](/docs/guides/troubleshoot/) that waits, has
  gaps, or isn't archived.
* Reference: every field of a [`Recording`](/docs/reference/recordings/), a
  [`Recorder`](/docs/reference/recorders/), and a
  [`Song`](/docs/reference/songs/).

Two other operators come first. [`audio-operator`](https://liken.sh/audio/)
publishes the audio interface, and
[`studio-operator`](https://liken.sh/studio/) keeps the names of what is
plugged into each channel.

* [The source](https://github.com/liken-sh/liken/tree/main/recording-operator)
* [The `liken` manual](https://liken.sh/docs/)
