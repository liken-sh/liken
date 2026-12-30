# 18, The notes of the sequencers on the live view

Proposed and built on 2026-12-30.

The live view has a row for each `Sequencer`. Its name is bright while it plays, and its
notes are in the row. The only notes that `control` got between sessions came from the
listener, which reads the ports in `playedFrom`. So no row of a `Sequencer` ever had notes,
the drums were dim while they played, and a bass that rested was bright. The examples of the
pages had the notes in a place where no real line has them.

## The design

**A second listener reads the sequencers.** It is a Deployment of its own with the same
program, `<recorder>-sequencer-listener`. It exists with `spec.live.notes` and `spec.clock`,
while the conductor runs and a `Sequencer` that follows the clock has a port. A pod can't get
another claim later, so it starts again when a `Sequencer` comes or goes. The listener of
the keyboards and the pads doesn't change at all.

**It takes one virtual cable for each `Sequencer`, and the music goes first.** A conductor
that starts finds these cables free. While a `Sequencer` on the machine has the reason
`NoFreeCable`, the listener ends and gives its cables back, and `LiveReady` says so. While one
has the reason `Starting`, no listener starts, and one that runs takes no more cables. Its pod
has the low priority of the conductor.

**A session needs no more cables than before.** Its second recorder already claims a cable
for each `Sequencer`. As soon as the session is active, the listener gives its own claim back
and uses the one of the session, because two pods on one machine can share a claim. With a
click, drums, and a bass that hears a keyboard, the machine needs 8 cables for programs with
the live view, during a session and between them. Without the sharing, it would be 11, and
three cards have 8.

**The notes that a session saves go before the live view.** On a machine without spare
cables, the session's second recorder waits until the listener's pod is gone, for 8 seconds
at most. The operator reads the number of free cables from midi-operator's `ResourceSlice`.
With enough of them, or when it can't read the number, the recorder starts at once.

**It can't delay a `Sequencer` or the clock.** The kernel copies each message to the cables
that listen, and drops what the reader of a cable doesn't take in time. The one who sends
never waits for a reader.

**The line has a list of its own,** `sequencers[]`, with the name, the notes, and whether it
is a drum set. The notes aren't among those of the instrument, because nobody pressed those
keys: they don't light a dark screen, they don't keep the clock going, and a note without
sound isn't a fault of the keyboard. An unplugged keyboard doesn't take them away either.
Two sequencers on one channel each have their own.

**A `Sequencer` without an entry is one that nobody hears.** Then its name follows the clock,
as before the notes came. Silence on the port of the keyboard says nothing about it. An entry
without notes is a rest, or a mute: a muted `Sequencer` still plays for the file of a session.

## What we set aside

- **The ports of the sequencers in the one listener.** Each `Sequencer` that comes or goes
  would take the pads and the notes of the keyboard away for some seconds, and so would a
  machine without a free cable.
- **The notes from the session's second recorder.** It has them only during a session, and
  its work is the file.
- **Notes that a `Sequencer` or the conductor reports itself.** They need no cable. But a
  `Sequencer` can be anybody's program, and its port is all that it has to have.
- **A name that always follows the clock.** It needs no pod, but it says that a bass plays
  while it rests.

## Limits

- The notes stop for some seconds when a `Sequencer` comes or goes, and when a session starts
  or ends.
- One that comes during a session isn't in the session's claim, so it has no notes on the
  live view until the end.
- When the session's second recorder gets no cables, the live view has no notes of the
  sequencers during that session.
- A mute takes the notes away at once, and the sound ends with the bar.

- While a `Sequencer` on the machine stays in `Starting`, a listener that ended doesn't come
  back, and a new `Sequencer` has no notes. `LiveReady` has the reason `SequencerStarting` and
  names the one that it waits for.
- `LiveReady` stays `True` while a session has no audio yet, although the notes are missing.
  `False` would post an `Event` at the start of each session.

## What came out differently

The first version stayed away only during `NoFreeCable`. But midi-operator says `Starting` as
soon as the listener's cables are free, and the kubelet tries the pod of the `Sequencer`
again 10 to 15 seconds later. The listener came back in between and took the cable, again and
again. midi-operator doesn't say whether a `Sequencer` that starts has its cable, so the
listener waits for all of them.

The recorder of a session had the same wait of the kubelet. Its pod could start before the
listener had given its cables back, and `drums.mid` lacked the first 10 to 15 seconds. That
is why it now waits for the listener's pod.

## What is proven

A small virtual machine ran the kernel's virtual MIDI driver with two readers on one cable:

- Both got every byte of 500 notes.
- One that stopped reading lost its own messages. The other one got all 24,000 bytes, and
  the slowest write took 0.04 ms.
- A reader that opened and closed the cable 20 times, while notes played, took nothing from
  the other one.
- One cable has room for 16 readers.

The rest of the tests run against the fake API server and the fake listener. No real machine
has run these yet: two pods that share one claim, the change from the listener's claim to the
session's and back, and the time that the kubelet needs to free the cables.
