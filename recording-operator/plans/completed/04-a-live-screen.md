# 04, A live screen

Proposed and built on 2026-12-25. We haven't yet run it with a mixer and a
synthesizer on a cluster.

The screen shows a bar for each track during a session, and nothing before
it. You'll be able to see the music move across it: the last seconds of
every track on one time axis, the whole session beside it, and the notes of
a synthesizer above the sound that they made. While somebody plays and
nothing is recorded, the same page shows it, and says that nothing is
saved.

The look is in `screen/README.md`. This plan has the parts behind it.

## Before a session, no sound is captured

Until now, nothing listened between sessions. A `Recorder` can now ask for
a live screen:

```yaml
spec:
  live: { levels: true, notes: true }
```

- **Levels** come from the mixer, which measures its own inputs and sends
  the numbers over the network. No program opens the audio, so nobody can
  hear the room through it, and the interface stays free for a session. An
  interface that isn't a mixer has no levels before a session.
- **Notes** come from a small pod, the listener, that claims the
  instrument's `playedFrom` ports. It serves them and writes nothing.

Neither is stored or logged. Without `live`, nothing changes.

The listener is a pod of its own, because a pod that claims an unplugged
keyboard can't start. The screen and the space bar must not depend on it.

## A dark screen

Notes, or sound on an instrument's channels, light a dark screen, and they
start the time until it goes dark again. Sound on any other channel keeps a
lit screen on but never lights a dark one, because a conversation would.

## One line, one clock

Each line of `GET /screen` stays the full picture. A line gets the time
`now`, and for each instrument the notes that sounded since the line
before, each with its start and its end, and the controllers and the parts.
A note that is held is in every line, so a line that is lost loses no note
off. `control` asks the recorder for `GET /overview` and passes it on.

The levels and the notes come from different programs, maybe on different
machines. Each of them sends its own clock with each line, and `control`
translates it with the smallest delay it has seen.

## The parts of a synthesizer

A synthesizer such as the JV-2080 mixes up to 16 parts to two outputs. The
parts, with their patches, levels, and pans, come from the `Synthesizer`.
No signal has the sound level of one part. So the screen shows the notes
of each part, and the waveform of the mix.

When keys go down and the instrument's channels stay silent, the screen
says `no sound`. A volume at zero, a cable, or a mute is the usual reason.

## What we set aside

- **A listening pod with the audio.** It could hear a conversation, and a
  session would wait for the interface.
- **Levels through `studio-operator`.** An update of the operator would
  stop them.
- **A stream of note events.** A lost note off would leave a note on the
  screen.

## How we'll prove it

`screen/testdata/` gets a line for each new state, and `make pictures`
draws them. A fake mixer sends meters. On a machine with a synthesizer, a
pod plays it while a session runs, and `kubectl liken display capture`
shows the notes above their sound.
