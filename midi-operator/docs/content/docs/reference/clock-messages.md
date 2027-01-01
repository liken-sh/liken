---
title: Clock messages
weight: 35
toc: true
---

# Clock messages

A [`MidiClock`](/docs/reference/midiclocks/) carries these messages. All
of them are standard MIDI, except the one for a chord loop. The bytes are
hexadecimal.

| Message | Bytes | Meaning |
| --- | --- | --- |
| Timing Clock | `F8` | a tick, 24 in each quarter note |
| Time Signature | `F0 7F 7F 03 02 04 nn dd cc bb F7` | the meter |
| Bar Marker | `F0 7F 7F 03 01 lo hi F7` | the number of the bar that begins at the next tick |
| Start | `FA` | the next tick is beat 1 of bar 1 |
| Stop | `FC` | the clock ends, and every note with it |
| [Chords of a loop](#the-chords-of-a-loop) | `F0 7D 6C 6B 01` … `F7`, 24 bytes | the chords of one bar, for a clock that has a chord loop |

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

## The chords of a loop

A clock can have a chord loop: a few bars whose chords go around for as
long as it runs. It then says the chords of each bar before the bar
begins. Standard MIDI has no message for that, so this one is of
`liken`'s own. `7D` marks a SysEx that belongs to no maker, for uses that
aren't published, so another program can send a `7D` message with another
meaning. Look at the first five bytes.

| Byte | Value | Meaning |
| --- | --- | --- |
| 0–3 | `F0 7D 6C 6B` | the start, with the letters `lk` |
| 4 | `01` | the version. Ignore a message with another one |
| 5, 6 | `lo hi` | the number of the bar, as in the Bar Marker, from 1 to 8190 |
| 7 | 1 to 32 | the place of this bar in the loop, from 1 |
| 8 | 1 to 32 | how many bars the loop has. 0 says that the bar is in no loop, and takes back what the clock said about it before |
| 9 | 0 to 127 | how often the loop went around before this bar. After 127 comes 0 |
| 10 | 0 or 1 | 1 in the first round of a loop that somebody is teaching. A bar has only the chords that were heard so far |
| 11–16 | six numbers | the first chord |
| 17–22 | six numbers | the second chord, or zeros |
| 23 | `F7` | the end |

A chord has these six numbers:

| Number | Meaning |
| --- | --- |
| 1 | the beat of the bar on which it begins, from 1. 0 means that there is no chord |
| 2 | the root, from 0 for C to 11 for B |
| 3 | the lowest note, counted the same way. It isn't the root in a chord such as C/E |
| 4 | the third, in half steps above the root: 3 for minor, 4 for major, 5 in a sus4, 2 in a sus2, and 0 when the chord has none, as in A5 |
| 5 | the fifth, in half steps above the root: 7, 6, or 8, and 0 when the chord has none |
| 6 | the seventh, in half steps above the root: 10, 11, 9 for a sixth or a diminished seventh, and 0 when the chord has none |

So bar 9, the third of a loop of 4 bars, with C on beat 1 and G on beat 3, is
`F0 7D 6C 6B 01 09 00 03 04 00 00 01 00 00 04 07 00 03 07 07 04 07 00 F7`.

- **Each bar stands for itself.** When a chord goes on from the bar
  before, the message has it again, on beat 1. So a follower that comes
  late knows the chord at the next bar.
- **The clock says each bar at least twice:** at the first tick of the
  last beat before it, and half a beat after the bar before it began. So
  a follower knows the chord of the next bar when it plays its last beat.
- **The newest message about a bar counts.** When somebody changes the
  loop, the clock corrects the bars that it said already, also the one
  that plays.
- **After Stop, forget all bars.** The next Start counts from bar 1 again.
- **A clock without a loop never sends this message.**

[Follow a chord loop](/docs/guides/follow-a-chord-loop/) shows how a
program reads it.

## For a sender

- Claim the clock's `Destination`. Only one claim can have it.
- Send the Time Signature and the Bar Marker again in each bar, right
  after the last tick of the bar before. A follower that comes late
  needs them.
- Write each message with a `write` of its own.
- Send ticks only between the first Bar Marker and Stop, and leave less
  than half a second between two of them. The slowest tempo is just over
  5 quarter notes a minute.
- When your program stood still for less than half a second, send the
  late ticks at once and go on. After more than that, send Stop.
- Send Stop before you end. Without it, the operator sends one to every
  follower when the next tick is half a second late.
- Send the chords of a loop right after a tick, in a `write` of its own,
  and never in the tick that has the Bar Marker. On a MIDI cable, 24 bytes
  take 8 ms, and a tick waits for them. So leave a tick between two long
  messages, and leave the message out when the next tick is close.
- Never send notes on this cable. Every follower would get them.

## For a follower

- Read all the time. The kernel keeps 4,096 bytes for a program that
  doesn't read, and drops what comes after that. The program then counts
  the wrong beat until the next Bar Marker.
- A read can return a part of a message or several of them. A tick can
  come between the bytes of another message, as MIDI allows.
- The kernel leaves out a status byte that repeats. After `C9 05`, a
  second Program Change can be only `05`.
- Take the clock for gone when the next tick is half a second late, and
  end your notes. Expect that tick as long after the last one as the one
  before took, but at most 100 ms, so that a note doesn't sound on for
  long at a slow tempo. A program that waits for 600 ms after each tick
  is simpler, and as good. One that waits for only 500 ms can stop while
  the sender still goes on, and is silent until the next Bar Marker.
- A `Sequencer` also gets Program Change messages here, for its
  [pattern](/docs/guides/write-a-sequencer/#list-its-patterns). When its image
  lists forms, it gets Control Change 3 for its
  [form](/docs/guides/write-a-sequencer/#list-its-forms) too. Ignore a
  controller that you don't know.

## What the operator reads

The pod on the clock's machine listens to it. It reports the tempo and
the meter in the status of the `MidiClock`, and it needs the Bar Marker
to [mute](/docs/guides/run-a-sequencer/#mute-it) a sequencer at the
beginning of a bar. It doesn't pass the clock on: the kernel carries
each message from the sender to every follower, so a restart of the
operator interrupts no clock.
