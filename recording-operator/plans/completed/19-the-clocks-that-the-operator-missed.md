# 19, The clocks that the operator missed

Proposed and built on 2026-12-30.

`status.tempo` needs to know where the files are right after each break in the sound. The
recorder's `GET /state` said that only for the present moment. So of two breaks while the
operator was away, it placed only the last one, and the bars between the two were off by the
first loss. That is less than 100 milliseconds, because the recorder makes a gap of a longer
one and the bars then stay on the sound. When the clock also stopped more than a minute
before the operator came back, the session lost its whole tempo, and opened as a song without bars.

## The design

**The recorder keeps its clock for each second,** and `GET /clocks` has the last 4 hours of
them, as the moment and the frame. That takes 230 KB. A thread of its own gets them as a
client of the state, so the thread that saves the audio does nothing more than before, and
never waits for this one's lock.

**The operator replays what it missed.** When the first line of the state comes, or the next
one after a pause, it asks for the clocks before that line. Each change that the conductor told
is then placed with the first clock after it, and with what the conductor had said by then. This
is the same code that places a change as it happens, and it goes on from the last entry of the
status. So a second replay adds nothing.

**A change with no clock in the 15 seconds after it is left to the lines that come,** as
before this plan. The two crystals drift apart, and a clock from a minute later can be off by
more than an entry needs. So after a pause of the connection, a break that moved no bar would
get an entry. A change has no such clock when the recorder restarted since, or when it is more
than 4 hours old.

**Without an answer, everything is as before.** A recorder from before this plan answers with
404. An operator from before it doesn't ask. The operator waits 5 seconds at most, and only for
a session with a clock.

**One case can be worse than before.** When the recorder no longer has the clocks right after a
break, and another tempo or a new start is close to it, the entry of that tempo or start can be off
by the lost sound, or an entry can be missing. In a simulation in which the recorder had only
the last 40 or 100 seconds, that was so in 4 and in 13 of 3,000 jams. With all of the clocks,
the bars were right in every one.

## What we set aside

- **The places from the gap log or `session.yaml`.** The losses that move the bars are the
  ones that have no gap there. The detector's test shows it for two losses of 20 and 30
  milliseconds.
- **The clock beside each gap in the gap log.** It has the same hole, and an older recorder
  refuses a log with a new field.
- **The clocks in the outbox.** They would outlast a restart of the recorder. But that is one
  more file that the thread of the audio shares a disk with, for a restart during an absence.
