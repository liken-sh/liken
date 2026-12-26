# 07, A quieter tuner

Proposed and built on 2026-12-26.

We played with the page of [plan 06](06-a-calmer-page.md) in a studio, and the
tuner was the part that got in the way:

- **The box around the letter distracted.** Its fill moved all the time, and it
  turned solid with a flash in the middle of a phrase.
- **The letter changed its size** when somebody else began to play. That told a
  player nothing.
- **The level was lost.** A player looks at the pitch, and the level of the same
  sound was in a row further down.
- **The chart had too much on it:** two lines at 20 cents, the names and results
  of old notes, a grey area for the error, and the raw pitch beside its mean.
- **The page changed its layout** when somebody started to play, because a quiet
  Ready had a table of the inputs.

The look is in `screen/README.md`. This plan has the reasons.

## The design

- **The color of the letter is the error.** Flat is red and sharp is blue, as
  light shifts to red or blue with its frequency. White is in tune. The color is
  soft, so a flat note doesn't look like the red frame of a session. It deepens
  with the distance and comes in slowly, so nothing on the page flashes.
  A note that is played again keeps its color, because the number and the words
  stay too.
- **The words never contradict the color.** `in tune` has some room at its edge,
  so that it doesn't flicker, and the letter is white for as long as the words
  say it. They change at the same instant as the color.
- **The letter has one size, and the box is gone.** The color needs no frame.
- **The trace has the color of its error at each place.** A player who looks up
  after a glide sees where the note was off.
- **The chart has only the note that sounds.** Older notes fade within 1.5
  seconds. The middle line and the band stay, because they are the scale.
- **The level of the player is a thin bar under the letter.** It falls slowly
  and has a tick at the highest level, so a glance is enough. It has the green
  of saved sound during a session. It has no color for a high level, because
  the wave and the label of the row already warn about one.
- **Ready has the layout of a session.** Nothing moves when somebody starts to
  play. What only the table had is now in small print after the names: the
  numbers of the inputs, the MIDI channel of each part, the place of its sound
  in the synthesizer, and the name of a set of parts. It is there in every
  state, for whoever looks for a cable or a sound.
- **The small print gives way.** The name and the level come first. A piece that
  doesn't fit is left out, and the numbers of the inputs go last, because a
  cable is what people look for most. What fits depends on the widest level and
  not on the level of the moment, so it doesn't come and go with the music.
- **A quiet Ready has all of its sentences whole.** Ready can be on for days, and
  then a sentence is how somebody learns why a session isn't saved. The rows of
  a full studio leave one line at the foot. Nobody looks at the chart of a quiet
  room, so its place has the sentences when that line is too short. The rows
  don't move, and the sentences go to the foot when somebody plays.
- **`no sound` leaves Ready after 10 seconds,** as `clip` does. Otherwise it
  would say for days that somebody once held a key with the volume down. It comes only when the
  levels of the instrument are known. Notes alone don't show a silence.

A `Recorder` without a tuner has an empty place above its rows. A chart that can
never show a note would look broken. Not ready has no inputs, so its page has
only the reason.

A quiet Ready page is one picture, as the table was. It draws again when
something on it changes.

## What went

- **The table of the quiet Ready page,** and with it `played from`, the
  keyboards that play an instrument. `control` still sends them.
- **The result of an old note.** The reading stays for 3 seconds after a note,
  and that is when a player looks up.

## What we set aside

- **The level on the middle line of the chart,** as a wave behind the pitch. Two
  things that move in one place were too busy.
- **A letter that gets brighter in tune.** A dim letter is hard to read, and it
  is dim just when a player needs it.
- **A letter that turns blue in tune.** The color then marks the good note, and
  doesn't say in which direction a bad one is off.
- **A dot on a scale under the letter.** It is one more thing to look at, and it
  shows what the chart shows.
- **Blue for flat and red for sharp.** That is cold and warm. The shift of light
  has the same direction as pitch: a lower frequency is redder.

## How it's proved

The colors, the edges of the words, the fall of the level, the room for the
small print, and the place of the sentences are plain functions with tests. The
picture tests check that the tuner looks the same alone and with other players, that a fast run doesn't
flash, that an old note is gone after 1.5 seconds, that the bar is green only
while its sound is saved, that the sentences of a full page have the place of
the chart only while nobody plays, and that each label has its place and its
small print in every state. A crowded page took 1.22 ms to draw, and 1.15 ms
before (medians of 40 runs each on a busy laptop).
