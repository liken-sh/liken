# 06, A calmer page

Proposed and built on 2026-12-26. We hadn't yet run it on a panel in a studio
when we wrote this. [Plan 07](07-a-quieter-tuner.md) replaced the box around the
letter and the quiet Ready page.

The screen had grown with each plan. It had a border, a heading, two time
axes, a clock for the session and one for the take, meters with held peaks at
the end of each row, two traces in each wave, and lanes for the pedal and the
wheel. Rows appeared when somebody played and moved the others. A player who
looks up from an instrument for a second has two questions: is this being
saved, and is my note in tune? Both answers were there, and neither was easy
to find.

The look is in `screen/README.md`. This plan has the reasons.

## The design

- **One header.** It has the state, one clock and the space bar. A fault of
  the whole room is a tile in it, and there is no tile while all is well.
- **A closed frame means that sound is being saved.** No other state has one.
  A frame around Interrupted or Starting can look like a session from the
  other side of the room.
- **Three columns: name, level, trace.** Everything that moves is on one time
  axis that ends at now.
- **Saved sound is a filled green wave and unsaved sound a grey outline.** The
  difference is a shape as well as a color.
- **Nothing moves.** Each input and each part has its row before anybody
  plays. The tuner has its place whether or not there is a note.
- **The tuner is the largest thing on the page.** One player has it at a time,
  the loudest one, and it changes hands with a delay.
- **The screen finds the notes by itself.** `control` names the nearest note
  of each instant, and a singer's vibrato passes the middle between two notes
  many times a second. The screen takes the note from the mean of the last 0.4
  seconds, and starts a new one when the pitch jumps or comes to rest
  somewhere else.
- **A hole is only a loss that the recorder reports.** A player who sees a hole
  throws the take away. When the screen itself heard nothing for a while, the
  recorder may have saved everything, so the rows are only empty there.
- **A box around the letter** fills as the note gets closer, from the floor for
  a flat note and from the ceiling for a sharp one. In tune it is solid. It can
  be read at a glance, and it doesn't need the color.

## What a page with many inputs does

The rows share the height. They get lower first, then the tuner does, and
below 26 pixels they go into two columns. 32 inputs and 16 parts fit, and no
row is left out. We preferred this to pages that change by themselves, because
a row has to be where a player saw it last.

A session keeps the number of rows that each synthesizer had at its start. A
sound with more parts shares the last row.

## A silent input isn't a fault

The old page wrote `no signal` in amber beside an input that had gone quiet.
We measured microphones in a quiet room through a mixer that sends 16 bits.
Most of the open ones gave only zeros, which is -150 dBFS, because the noise
of the room is below the smallest step. So neither a level nor a flag that
says "this is a microphone" can tell a broken cable from a microphone that
nobody uses. A screen that is amber on most evenings teaches people to ignore
amber. The name of a silent input is dim, and that's all we know.

Two faults are certain enough to stay:

- One side of a pair is dead while the other one plays. It counts only when
  the dead side had sound earlier, because a phone on a stereo input can play
  on one side.
- Somebody plays a synthesizer, and it gives no sound.

## What went

- **The history of the session.** Nobody plays by it, it made the live
  traces narrower, and the archive has the audio.
- **The meter at the end of the row.** The wave has the same level at the same
  place, and the number has the peak.
- **The take clock.** It guessed takes from silence, and with two clocks a
  reader has to work out which one counts.
- **The numbers of the inputs, patch codes, pan, and the lanes for the pedal
  and the wheel.** Someone who sets up the studio needs the first two, and the
  quiet Ready page has them. A pedal shows as the tail of a note and the wheel
  as a bend in it.

`control` still sends all of it, and the screen still reads it.

## What we set aside

- **A larger tuner on Ready.** The page would change its layout at the moment
  when a session starts.
- **A needle or a gauge beside the letter.** It is one more thing to look at,
  beside a letter that the player reads anyway.
- **An animated change between pages.** It draws the eye to the screen and says
  nothing.
- **Green while a session stops.** `control` can't promise that the sound after
  the press is in the files, so it is an outline from that moment, and the
  page says that the room may still be recorded.

## How it's proved

The state of the box, the place of the rows, who has the tuner, and each label
are plain functions of what the screen heard, with tests. The picture tests
check the frame of each state, that sound is filled only while it is saved,
and that no row moves when somebody plays. `make pictures` draws every
example.
