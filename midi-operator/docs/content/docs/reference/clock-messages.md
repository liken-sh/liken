---
title: Clock messages
weight: 35
toc: true
---

# Clock messages

A [`MidiClock`](/docs/reference/midiclocks/) carries these messages. All
of them are standard MIDI. The bytes are hexadecimal.

| Message | Bytes | Meaning |
| --- | --- | --- |
| Timing Clock | `F8` | a tick, 24 in each quarter note |
| Time Signature | `F0 7F 7F 03 02 04 nn dd cc bb F7` | the meter |
| Bar Marker | `F0 7F 7F 03 01 lo hi F7` | the number of the bar that begins at the next tick |
| Start | `FA` | the next tick is beat 1 of bar 1 |
| Stop | `FC` | the clock ends, and every note with it |

Time Signature and Bar Marker are messages of MIDI's Universal Real Time
SysEx. The third byte, `7F`, means every device.

**Time Signature.** `nn` is the number of beats in a bar. `dd` says
which note is a beat, as a power of 2: `02` for a quarter note and `03`
for an eighth. `cc` is how many ticks one click of a metronome takes,
and `bb` is `08`. So 4/4 is `F0 7F 7F 03 02 04 04 02 18 08 F7`, and 6/8
is `F0 7F 7F 03 02 04 06 03 0C 08 F7`.

**Bar Marker.** The number has 14 bits, the low 7 in `lo` and the high 7
in `hi`. Bar 1 is `01 00`. The last bar of a count-in is 0, `00 00`, and
the one before it is -1, `7F 7F`. The number -8192, `00 40`, says that
no bar runs.

## The order

A clock with a count-in of one bar in 4/4, and then bar 1:

| Messages | What happens |
| --- | --- |
| Time Signature, Bar Marker 0 | The count-in is next |
| 96 ticks | The count-in. A click plays, and drums wait |
| Time Signature, Bar Marker 1, Start | Bar 1 is next |
| 96 ticks | Bar 1 |
| Time Signature, Bar Marker 2 | Bar 2 is next |
| 96 ticks, and so on | |
| Stop | The end, at any time |

Without a count-in, the clock begins with the Time Signature and the Bar
Marker of bar 1, and Start.

## For a sender

- Claim the clock's `Destination`. Only one claim can have it.
- Send the Time Signature and the Bar Marker again in each bar, right
  after the last tick of the bar before. A follower that comes late
  needs them.
- Write each message with a `write` of its own.
- Send ticks only between the first Bar Marker and Stop, and leave less
  than half a second between two of them. The slowest tempo is just over
  5 quarter notes a minute.
- Send Stop before you end. Without it, the operator sends one to every
  follower after half a second with no tick.
- Never send notes on this cable. Every follower would get them.

## For a follower

- Read all the time. The kernel keeps 4,096 bytes for a program that
  doesn't read, and drops what comes after that. The program then counts
  the wrong beat until the next Bar Marker.
- A read can return a part of a message or several of them. A tick can
  come between the bytes of another message, as MIDI allows.
- The kernel leaves out a status byte that repeats. After `C9 05`, a
  second Program Change can be only `05`.
- A `Sequencer` also gets Program Change messages here, for its
  [pattern](/docs/guides/write-a-sequencer/#list-its-patterns).

## What the operator reads

The pod on the clock's machine listens to it. It reports the tempo and
the meter in the status of the `MidiClock`, and it needs the Bar Marker
to [mute](/docs/guides/run-a-sequencer/#mute-it) a sequencer at the
beginning of a bar. It doesn't pass the clock on: the kernel carries
each message from the sender to every follower, so a restart of the
operator interrupts no clock.
