# 06, The sequencers in Rust

Proposed and built on 2026-12-31: the click, the drums, the bass, the file player, and `send-clock`
are Rust programs. A drill is pending: a synthesizer that plays from them for an evening, with the
time from a tick to its note measured before and after.

This is step 2 of [root plan 111](../../../plans/completed/111-the-studio-in-rust.md), which says why every
program that plays MIDI moves from Go to Rust. Nobody should hear a difference. So each program
keeps its image's name, its environment, its files, its log, and `/sequencer.yaml`, and an image
that somebody made from the drums or the bass still builds.

## The crates

There's one crate for each Go package that went away, in the same directory.

| Crate | What it does | Who uses it |
| --- | --- | --- |
| `clock` | Follows a MIDI clock, reads the messages of a chord loop, and sends notes. It has the program `send-clock` | the drums, the bass, the file player |
| `grid` | Reads the text of a pattern, and writes `/sequencer.yaml` | the drums, the bass |
| `midifile` | Reads and writes MIDI files | the drums, the file player |
| `click`, `drums`, `bass`, `file-player` | The programs | |

They're one workspace, with one `Cargo.lock`. `chord` stays outside of it, because the programs of
`recording-operator` link that crate too.

**The click uses none of the others.** The manual explains it step by step to somebody who writes a
sequencer in another language. Its tests play it on the clock of `clock`, so it can't drift away from
the rest.

## One thread that waits for everything

A follower waits in one `ppoll` for the clock, for the keyboard, for its next note, and for the end of
the program. A handler turns `SIGTERM` into a byte on a socket, so the same call sees that too. The
Go programs had a goroutine for each. Now nothing can come between a tick and its note but the
kernel's scheduler.

- **The handler comes before the devices.** To open a device can take time, and Linux drops a signal
  that process 1 of a container has no handler for. The program would then play on until the kubelet
  kills it.
- **What is due comes before the clock.** When a note's time has passed, the follower plays it
  before it reads more of the clock, also when bytes wait. Otherwise a tick could skip a late note.
- **The file player reads its files in a second thread,** because a disk or a network can be slow.
  It hands over whole songs that never change.
- **A follower allocates nothing from bar to bar,** because an allocation can wait for the kernel. The
  tests count.
- **A write that waits gives up half a second after `SIGTERM`.** A synthesizer that's gone reads
  nothing, and the kubelet waits for the program. `send-clock` does it now too.

**No real-time priority.** The operator drops every capability of these pods and gives them a low
CPU weight, because their images can be somebody else's. The Go programs had the same limits. On a
laptop whose processors all had other work, the old and the new programs were equally late. When a
machine shows that it isn't enough, that's a decision about the pod, for every image, and not one for
these programs.

## `send-clock` is in the operator's image

The operator starts the pod of a `MidiClock` with `spec.internal` from its own image, with the command
`/send-clock`. The image has the program beside `/midi-operator`.

**Set aside: an image of its own,** and **set aside: the image of the click.** The operator finds its own
image in its own pod, so the two always have the same version, and a person who mirrors our images
has nothing to add. Another image would need a setting for its name in the `Deployment`.

## The images

`Dockerfile.sequencers` builds all four programs in one stage, and has a target for each image. They
link the C library statically, as `celestial`'s servers do, so an image is one program on
nothing else. `static-libc.sh` puts the licenses of that library and the record of its version into
the image, for the scanners. Those files make up more than half of an image. The programs are smaller
than the ones in Go.

## How we proved it

The Go programs answered first. Each of their tests that played on a clock became a script with the time
of every byte, and what the program wrote and logged, to the nanosecond. The Rust programs play
these scripts on a fake clock, from `testdata/recordings.txt` of each crate, and have to write the same.
The notations and the MIDI files, also broken ones, have files of answers of their own.

Then both got the same random clocks, hands, chord loops, pattern files, and MIDI files, tens of
thousands of them, outside of the repository. Each difference that this found has a case in the
tests now. The tests also play random clocks, hands, and damaged files from fixed seeds, without an
answer from Go: no note may stay on, and none may be outside of its bar.
