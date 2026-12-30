---
title: midi-operator
---

# `midi-operator`

`midi-operator` connects the MIDI instruments that are plugged into
your `liken` machines. Plug a USB keyboard and a synthesizer into one
machine, declare one `MidiConnection`, and the keyboard plays the
synthesizer. A pod can also claim a port, to record what a keyboard
plays or to play a synthesizer itself.

If you know Kubernetes and not MIDI: MIDI is how instruments send each
other the notes you play, as small messages with no sound in them. A
keyboard sends them and a synthesizer turns them into sound. A device
can have several *ports*, and each port carries one stream of messages.

If you know MIDI and not Kubernetes: you don't patch cables in a
program that has to stay open. You write down which port feeds which,
and the cluster keeps that true when a machine restarts and when you
plug an instrument back in.

The notes stay in the Linux kernel, in its MIDI router, the ALSA
sequencer. The operator makes and removes connections, and no note
passes through it, so restarting the operator doesn't interrupt the
music.

Start here:

* [Install](/docs/guides/install/) the operator.
* [Connect instruments](/docs/guides/connect-instruments/), and find
  out why a connection isn't working.
* [Read and select sounds on a JV-2080](/docs/guides/connect-a-synthesizer/).
* [Claim a port](/docs/guides/claim-a-port/) from a pod.
* [Share a beat](/docs/guides/share-a-beat/) between programs and drum
  machines, and [run a sequencer](/docs/guides/run-a-sequencer/), such as
  the drums, on it.
* See the fields of each kind, and the devices that a pod can claim, in
  the [reference](/docs/reference/).

* [The source](https://github.com/liken-sh/liken/tree/main/midi-operator)
* [The `liken` manual](https://liken.sh/docs/)
