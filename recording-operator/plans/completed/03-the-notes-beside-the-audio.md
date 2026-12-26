# 03, The notes beside the audio

Proposed and built on 2026-12-25. On that day the recorder ran with a real
PipeWire and with the kernel's virtual MIDI ports, and we killed it in the
middle of a session. The MIDI file had all 46 notes, each within 0.05 ms of
the time at which it was played, and every sample of the audio was right.
On a JV-2080, the time from a note to its sound varied by about 1 ms over
24 notes.

On the same day the recorder ran alone in a pod with claims for an XR18 and a
keyboard's MIDI port, and recorded a JV-2080 for two minutes. The MIDI file
had all 57 notes, spaced as they were played to within 0.12 ms, and the sound
of a note began about 29 ms after it. The operator itself hasn't recorded an
instrument on a cluster yet.

A recording of a synthesizer has its sound and not its notes. With the
notes, you can fix a wrong one, or play the take again with another patch.
A `Recording` will save a standard MIDI file for each instrument of its
[`Studio`](../../../studio-operator/plans/completed/01-instruments-and-the-mixers-settings.md),
beside the WAV files and on the same clock.

## Audio never waits for MIDI

The recorder's pod gets a second `ResourceClaim`, for the instrument's
`playedFrom` ports and the port that the synthesizer sends its own changes
on. A pod that claims a port that is gone stays `Pending`. So the operator
claims only the ports that exist when it creates the pod. When it can't
have them, for example because the machine has no free virtual cable, it
creates the pod without that claim. The condition `NotesCaptured` says what
is missing. It isn't part of `Continuous`, `Capturing`, or `Archived`.

## One clock

The kernel can put the time of each message on what a program reads from a
raw MIDI device, on `CLOCK_MONOTONIC`. PipeWire gives the time of each
audio cycle on the same clock. On 2026-12-25 we read a claimed port of
`midi-operator` this way as an ordinary user, and the kernel's time was
within 0.2 ms of the time at which the program read the message.

The recorder notes, every few seconds, which frame of the audio belongs to
which time. The frame of a note is between two of these anchors. That also
follows the drift between the interface's clock and the machine's.

## Files that survive a crash

The recorder appends each message and each anchor to `notes.jsonl` in the
outbox, and syncs it with the audio. A crash loses no more notes than
audio. The clock starts again at a reboot, so each run of the recorder has
its own anchors.

`recorder archive` writes `<instrument>.mid` from that file. It is of
format 1, with a track for each port and MIDI channel, and the patch's name
on the track. One tick is one frame of the audio, with a constant tempo, so
the notes line up with the WAV files in a DAW with no tempo map. A note
that is held where the recorder stopped ends there. The archive verifies
the file as it verifies a track, and lists it in `session.yaml`.

A cable that overflowed, or a port that left, is in the log and in the
count of `GET /state`.

## The whole session at a glance

The recorder also keeps the highest level of each track for each second of
the session, and the lowest and highest note of each MIDI channel. It
writes them to the outbox, so they survive a restart, and serves them as
`GET /overview`. [Plan 04](04-a-live-screen.md) draws them.

## What we set aside

- **Writing the MIDI file during the session.** Its header has a length,
  and a crash would leave it wrong.
- **A second pod for MIDI.** Two programs would write to one session.
- **960 ticks for each quarter note.** The steps would be 0.5 ms long.

## How we'll prove it

Tests read captured frames of the kernel, kill the recorder between any two
writes, and compare the file's times with the audio's. On a machine with a
synthesizer, a pod plays 50 short notes during a `Recording`. The start of
each sound in the WAV file is then compared with the note in the MIDI file.
The spread is what matters, because the synthesizer needs a moment to
answer.
