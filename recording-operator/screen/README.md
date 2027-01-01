# `studio-screen`

`studio-screen` shows whether a studio is being recorded, on a monitor that
someone with an instrument can read from across the room.
`recording-operator` runs it beside `control`, in the pod of a `Recorder`
that has a `spec.screen`. `control` watches the cluster and the space bar,
and this program draws what `control` serves. It has no input, no Kubernetes
access, and no audio.

[Plan 01](../plans/completed/01-a-screen-with-a-space-bar.md) has the design
of both. [Plan 06](../plans/completed/06-a-calmer-page.md) and
[plan 07](../plans/completed/07-a-quieter-tuner.md) have the reasons for the
look of the page, and [plan 08](../plans/completed/08-play-along.md) for the parts of a
song.

## What it shows

| State | The frame | The page |
| --- | --- | --- |
| Ready, quiet | None | The tuner and the rows without sound, and what became of the last session |
| Ready, playing | None | The tuner and live rows, and that nothing is saved |
| Ready, and no session can start | None | The words Not ready, why, and what to do. There are no rows, and the space bar isn't offered |
| Ready, and `control` asks for a dark screen | None | Nothing. Every pixel is black |
| Starting | None | The tuner and live rows, and that nothing is saved yet |
| Recording | Closed and red, with the header in it | The session clock, the tuner and live rows |
| Interrupted | None. The header is amber | For how long nothing has been saved |
| Stopping | Dashed red | That the room may still be recorded |
| Unknown | Dashed amber | Whether a session may be running, and why the screen can't tell |

Only sound that is being saved has a closed frame. The state is always
written out too, so nobody has to tell the colors apart.

The header has the state, the clock of the session and what the space bar
does. A fault of the whole room gets a tile there. The tile is amber when
somebody can still act, as with `muted, only silence is saved`, `no keyboard`,
`20 min of disk left`, `notes not saved` or `session not saved`. It has amber
text on black when it is over, as with `0.4 s lost at 42:06` or `audio lost 3
times`. The foot has the longer sentences. When the header has no
room for a tile, its words are in amber at the foot instead.

When the rows fill the page, the foot has only one line, which can be too short
for all of the sentences. As long as nobody plays on Ready, they are then in the
place of the chart, larger and whole. They go to the foot when somebody plays.
Under a low tuner, the last of them can still be at the foot.

Ready, Starting, Recording, Interrupted and Stopping have one layout. When
somebody starts to play, and when a session starts or stops, the rows and their
traces stay where they are.
Until `control` names the tracks of the session, the rows are those of the
page before.

### Reading the rows

Each row has a name, a level and a trace. During a sound check, play a note or
bring an input above -60 dBFS, and it moves in its row. All traces and the tuner share one
time axis. It ends at now, at the right edge, and has the last 13 seconds on a
1920 × 1080 panel. `10 s` and `5 s ago` are at the upper end of their lines, above the tuner.
Without a tuner, they are above the rows, or above the chords of a loop.

- **A filled green wave** is saved sound, and **a grey outline** is sound that
  nobody saves. A row changes from one to the other at the moment when the
  saving started or stopped.
- **The height** is the peak. The part above -12 dBFS is pale. The number is
  the highest peak in view, and there is none below -40 dBFS.
- **The name** is bright while the input has sound above -40 dBFS, or while the part or
  the `Sequencer` plays notes, and for 3 seconds after that. While nobody listens to a
  `Sequencer`, its name is bright as long as the clock runs. A name that is muted is
  never bright.
- **The digit** before a name is the key that mutes the row. It has no box around it,
  because every row has one.
- **The small print after the name** says where the sound comes from. An input
  has its number on the mixer, or both numbers of a pair, such as `17·18`. The
  sound of a synthesizer that plays several parts also has the name of the whole
  set, as in `8·9 · Harbor Set`. A part has its MIDI channel and the place of its
  sound in the synthesizer, as in `ch 1 · PR-A 12`. In Patch mode there is only
  the place, because the stream has no channel then. A song that people hear
  directly has the word `direct` before its numbers. The small print is otherwise the same
  in every state. When it doesn't fit between the name and the widest level, the
  last piece is left out, and then the one before it, also while there is no
  level.
- **An amber hole** through all rows is audio that the session lost, as the
  recorder reports it. Where the screen heard nothing from `control`, the rows
  have no trace. The session may have all of that sound.
- **A stereo pair** has one row, with the louder side at each instant.
- **The sound of a synthesizer** comes first, with its level and its mute. Thin lines
  lead from it to what plays it: one row for each `Sequencer`, and one for each part that
  a person plays. A part that a `Sequencer` plays has no row of its own.
- **Notes** are in the row of whoever plays them. The height of a note
  is its key and its thickness how hard it was struck. An instrument with more than
  4 parts has a row only for the ones that something plays. The notes that sound
  now are bright, a thin tail is what the pedal holds, and a bend bends the
  note. A note that is over at once still has a mark of 3 units. Drums are short marks.
  The notes of a `Sequencer` come from its own port, so two of them on one channel each
  have theirs. A muted one has none.
- **A person who plays the channel of a `Sequencer`** has their notes in its row too. When
  two play that channel, the notes are in the row of the one that isn't muted and has a
  pattern. A `Sequencer` that somebody has to repair plays nothing, so the person's notes
  are in the row of another one, or in a row for the part. While one is `starting`, that
  row doesn't come, because it would go away again after some seconds.
- **`disconnected`** means that no keyboard of the instrument is plugged in. It is in the
  row of the part, or in the small print of the sound when only `Sequencer`s play. There,
  a long name gets smaller to leave it room.
- **Two synthesizers on the same inputs of the mixer** are a group with one key and one
  mute. Each has a row with the same wave and the same level, because the mixer has only
  one sound of them. The screen can't tell which of the two a `Sequencer` plays: what a
  person plays on its channel of the first one is in its row, and the notes of the other
  one are in rows for its parts.
- **The pattern** of a `Sequencer` is at the left end of its notes, and its form below it, or
  after it when the row is low. Neighbors that play the same pattern in the same form have them
  once, between their rows. When a `Sequencer` doesn't play, the reason
  has the place of the notes.
- **A `Sequencer` without a known sound** has a row like an input, below all others. The
  `Studio` has no instrument for its synthesizer then, or a selector chooses it.
- **A group of inputs**, such as the microphones of a drum kit, has a row with its name,
  its mute, and the level of its loudest input, and a row below it for each of them with
  its trace. An input of a group has a number of its own only when another one is also
  above -40 dBFS. What is wrong with an input is always in its own row.

Every input has its row from the start, and no row moves during a session.
When a sound with more parts is chosen during a session, the last row takes
the ones that are left, such as `3 more parts`. A sound with fewer parts
leaves empty rows. Only a synthesizer that nobody but `Sequencer`s played has no row for a
person. It gets one when somebody plays, and the others move once.

With more inputs, the rows get lower. On a page 1080 pixels high, the tuner
gets lower too when a row would have less than 36 pixels. When it would then
have less than 26, the rows stand in two columns, each with its own time axis.
What belongs together stays in one column when there is room.
32 inputs and 16 parts fit in that way.

A song that is split into its parts has a line under its row, and the rows
share what is left of the height. That line is 46 pixels high on a page of 1080,
and 34 when the page has the low tuner.

A fault takes over the whole label of a row:

- **`clip`** on red means that a peak reached -0.1 dBFS. It stays until the
  session ends, and for 10 seconds when there is no session. The trace has a
  red mark at the clip.
- **`left silent 0:14`** on amber means that one side of a pair had sound
  earlier and has been below -80 dBFS for 10 seconds, while the other side
  plays. Check its cable, its phantom power and its mute.
- **`no sound`** on amber means that a key was down for two seconds and the
  instrument gave no sound above -60 dBFS. During a session it stays until the
  sound comes, and without one for 10 seconds after the key was let go. An
  instrument whose levels the stream doesn't have gets no such warning.

A single input that gives no sound is only dim. Its numbers are the same when
nobody uses it and when its cable is broken, so look at the names while
everyone plays.

### Reading the parts of a song

A `Recorder` that splits a song from a backing track has one more line, under
the row of that track. It has its place all the time, also while the song is
silent.

- **The keys and the names** are the parts of the song. A part that is out is dim
  and struck through. Its key brings it back. A part that this song doesn't have
  looks like the others, and one that no key controls has only its name.
- **The wave and the level** of that row are what the player hears: the song
  without the parts that are out, some seconds after it came in. So the wave
  lines up with the wave of the player. It is green while a recorder saves what
  is heard, and grey otherwise.
- **`direct`** in the small print of that row means that people hear the phone itself,
  at once and with every part. The wave and the level are then those of its tracks,
  and the wave is green while a session saves them. The line of the parts is dim and
  has no keys, because no part can go out. It still shows which ones are out when the
  song is split again. No row moves.
- **`clip` and `left silent`** in that row are about the sound that comes in,
  because the session saves that too. The red mark is at the time when it came
  in. A song that is heard at 0 dBFS is no fault.

At the left end of the line, a few grey words say why nobody hears the song as
usual:

| `playAlong.state` | The line says |
| --- | --- |
| `loading` | `not ready for a song yet` |
| `silent` and `playing` | Nothing. This is how it should be |
| `direct` | Nothing. The word is in the row of the song |
| `starting` | `you'll hear it in 7`, then 6 and so on, and a thin bar that fills. After 1 comes `you'll hear it soon`, when the song is more than a second late. Without `left`, `heard after 7 s`, which is the `delay` rounded up, or `heard in a few seconds` |
| `late` | `catching up` |
| `failed` | The message, in amber, in place of the parts. Without one, that the condition `PlayAlongReady` says why |

The message has only this line, and a long one gets smaller and then loses its
end. What the page says about a session is in the header, at the foot or in the
place of the chart, and stays there.

### Reading the tuner

The tuner has its place at the top on Ready and during a session, with or
without a note. The loudest input with one clear note has it. Another input
takes it over when it is 3 dB louder for a second. When the first one stops,
another input takes it over once it has held a note for half a second in that
silence, or at once when the reading of the first one is gone.

- **The letter** has one size, whoever else plays. Its color shows the error,
  as the light of a star that moves shifts with its frequency: red for flat,
  blue for sharp and white in tune. It is white within 4 cents, and has the
  full color from 22 cents on. The color of another note comes between 0.2
  and 0.7 seconds after its start, so a fast run doesn't flash. A note that is
  played again keeps the color, as it keeps the number.
- **The number** is the mean of the last 0.4 seconds, so a vibrato is read at
  its middle. It changes 4 times a second. A note within 2 cents is in tune and
  has no number, and stays so until it is more than 3 cents off. When the pitch
  crosses one of these edges, the number changes at once, so it never
  contradicts the color.
- **The trace** runs along a band, whose middle is the nearest note in tune.
  Above it the pitch is sharp and below it flat. It is the mean of the pitch,
  and each place of it has the color of its error. The band is 5 cents wide on
  each side. Beyond 25 cents the scale gets narrower, so a glide of a half step
  is still on the page. Only the note that sounds has a full trace. An older one
  fades within 1.5 seconds, and lets the band behind it through.
- **The note** is the one nearest to the mean, so a wide vibrato stays one
  note, also when it reaches past the middle to the next one. A new note is
  there after a tenth of a second.
- **A chord** has its name in the place of the letter, such as `Am`. It takes its turn as a
  note does. It has no number and no trace, and a long name is smaller.
- **The bar** under the letter is the level of the input that has the tuner, on
  the scale of the rows. Only the pages of the songs have it, because the live view has
  that level in the row of the input. It is green while that sound is saved and grey
  otherwise. It falls by 30 dB in a second. The light tick stays at the highest
  level for 1.2 seconds and then falls by 12 dB in a second. The bar has no
  other color for a high level.

The low tuner of a page with many rows has the name of the input at the right, above the
number. The clock of the room has the line below the letter, so the tuner stays while the
beat runs.

When a note ends, its reading stays for 3 seconds, dimmer and marked `last`. A
dropout of less than 0.15 seconds doesn't end a note.
The names are C♯, E♭, F♯, A♭ and B♭, as most players write them.

When the tuner can't listen, a grey sentence says why. The page of a
`Recorder` without a tuner has the rows in the same place, and nothing above
them.

## The stream

The program reads `GET http://127.0.0.1:8081/screen`, which answers with one
JSON object on each line. Each line is the full picture. `testdata/` has an
example of every state, and the tests of both programs read those files.

| Field | Meaning |
| --- | --- |
| `state` | `ready`, `starting`, `recording`, `interrupted`, `stopping`, or `unknown` |
| `now` | Milliseconds on control’s monotonic clock, also used for the start and end of notes |
| `live` | Enables levels and notes in the rows between sessions |
| `studio` | The name of the `Studio` |
| `message` | Why the state is what it is, or a warning. It can come with any state |
| `dark` | `true` asks for a black screen. It comes only with `ready`, and never with a `message` |
| `session.name` | The name of the active `Recording` |
| `session.seconds` | The length of the session. The screen counts on between lines while the state is `recording` |
| `session.gaps` | How many times audio was lost |
| `session.free_seconds` | How long the disk will last at this rate, available only during a session |
| `tracks[].number` | Input number on the mixer |
| `tracks[].name` | The name of a track, in the order of the session |
| `tracks[].peak` | The highest level since the line before, in dBFS |
| `tracks[].rms` | Mean power since the previous line in dBFS |
| `instruments[]` | Each instrument's `name`, return `tracks`, `connected` flag, `playedFrom` ports, `selection` and patch `bank` |
| `instruments[].saving` | `true` while the recorder saves this instrument's notes. A missing field means `false` |
| `instruments[].parts[]` | Performance part `number`, MIDI `channel`, `patch`, `bank`, `drums`, `level` and `pan`. Omitted in Patch mode. `idle` is `true` for a part that nothing plays, which has no row. `control` sends it only for an instrument with more than 4 parts, and never for all of them |
| `instruments[].channels[]` | MIDI `channel`, `notes` as [key, velocity, start, end] with a null end while held, `controllers` by number and `bend` from -1 to 1 |
| `sequencers[]` | The `Sequencer`s that somebody listens to, by `name`. `plays` has the form of `instruments[].channels[]`, and has no notes while the `Sequencer` rests or is muted. `drums` is `true` when its part is a drum set. Nobody knows what a `Sequencer` plays that isn't in the list |
| `tracks[].chord.name` | The chord that somebody plays on this channel, such as `Am`. A channel with a `chord` has no `pitch`, and all channels of one input have the same one. `control` decides which of the two it is |
| `tracks[].chord.over` | `true` when that chord is over or not sure any more. The screen draws the same name dim until the field `chord` is absent |
| `tracks[].pitch.note` | The MIDI number of the nearest note, 69 for A4. `tracks[].pitch` is absent while the channel has no clear single pitch |
| `tracks[].pitch.cents` | How far the pitch is above that note, from -50 to 50 |
| `tracks[].pitch.hertz` | The pitch. With `tuner.reference` it gives the exact distance from a note, also beyond 50 cents. Without them the screen uses `note` and `cents` |
| `tuner.state` | `starting`, `listening`, or `failed`. The field `tuner` is absent when the `Recorder` has none, and with the state `unknown` |
| `tuner.reference` | The pitch of A4 in hertz |
| `tuner.message` | Why the tuner can't listen. It comes only with `failed` |
| `playAlong.tracks` | The one or two tracks of a song that is split, the left one first. The field `playAlong` is absent when the `Recorder` splits none |
| `playAlong.state` | `loading`, `silent`, `starting`, `playing`, `late`, `direct`, or `failed`. With `direct`, people hear the tracks themselves |
| `playAlong.message` | With `failed`, a sentence that says what is wrong: why the song can't play, or that the splitter isn't responding. The screen shows it as it is, and ignores it with another state |
| `playAlong.delay` | How many seconds after its tracks the song is heard |
| `playAlong.left` | In how many seconds the song is heard, at the time of the line. Only with `starting`, and only when `control` saw the start of the song. It is 0 when the song is more than a second late. The screen counts on between two lines |
| `playAlong.parts[]` | The `name` of each part, its `key` as it is printed on the keyboard, if it has one, and `out`, which is `true` while the song plays without it. The screen keeps this order. `control` sends vocals, guitar, drums, bass, piano, other, and then any more |
| `playAlong.heard` | The highest level of what the player hears since the line before, as `left` and `right` in dBFS. The row of the song shows it in place of `tracks[].peak`, except with `direct`. A null side is silence. Without the field, the row has no level |
| `playAlong.saved` | `true` while a recorder saves what is heard. It counts only with the state `recording`, and not with `direct` |
| `playAlong.rests` | `true` while the letters of the parts do nothing, because the clock of the room runs. The line of the parts is dim and has no keys then, as with `direct` |
| `last.state` | `saving`, `saved`, `failed`, or `empty` |
| `last.directory` | The directory of that session in the archive |
| `last.message` | Why that session isn't in the archive. It comes with `failed`, and with `saving` when something went wrong |
| `unsaved` | An older session, with the same fields as `last`. Its `state` is `failed`, or `saving` with a `message` |

| `page` | The page that is open, its rows, and its keys. See [The page and its keys](#the-page-and-its-keys) |

The screen pairs adjacent inputs named `X-left` and `X-right` and the
two returns of an instrument. It uses the parts supplied by control and
assumes a pitch bend range of two semitones each way. Patch changes are
visible only when the screen witnessed the change.

On connection with a session, when its name changes, and when the gap
count changes, the screen requests `GET /overview` beside the
stream. It merges only a matching `session`. Track `peaks` and `means` start
at second `from`. Each instrument channel lists `seconds` as a second
number and pairs of key and milliseconds down. Gaps give the start and
duration in seconds. `control` also sends the markers of a session.

From the overview the screen takes the gaps, the inputs that clipped or had
sound, since when an input is silent, and the range of keys of each part. It
draws only what it heard itself, so after a restart the traces begin at the
right edge. It doesn't show `rms`, `means`, the markers, the pan and level of
a part, `playedFrom`, or `tuner.reference`.

The tiles `muted, only silence is saved`, `no keyboard`, and `the pads don't
work` come from the fields `muted`, `no_keyboard`, and `no_pads`, because
`message` has room for one fault only. For `no_pads` there is never a `message`.
A message has the whole foot, and the keys go on working while a MIDI keyboard is
off.

With an older `control` the screen uses arrival times, and the rows on Ready
have no levels.

`control` sends `playAlong` with every line that has the tracks, also while the
splitter doesn't answer. Otherwise the line of the parts would go and the rows
would move. Without `tracks`, the screen keeps the place and the parts of the
line before, as it keeps the inputs. During a session the place stays in any
case.

### The page and its keys

`control` reads the keyboard, so it decides which page is open, what the keys do,
and which row is lit. All of that is in `page`. The files `testdata/page-*` have an
example of each page and state.

`page` is in addition to everything else in the line. A line for a song has the
`state`, the `session`, and the `tracks` that it would have without the song. So
an older screen ignores `page`, and shows the room and whether it is being saved.
Without `page`, or with one that it can't read, the screen shows the live view
without key caps and without the foot's hints, as it did before this field.

| Field | Meaning |
| --- | --- |
| `name` | `main`, `songs`, or `song` |
| `header.state` | The first words of the header, such as `Between takes`. The live view has no `header`, and the words come from `state` |
| `header.fact` | One fact beside the clock: the title or the date, the take, a note such as `nothing was heard, no take`, or in a take after the last layer `your layers end at 0:47` |
| `header.quiet` | `true` draws the fact in grey |
| `header.action` | What the space bar does. Absent when it does nothing |
| `taking` | `true` during a take, after its count-in |
| `rows[]` | The rows, in their order |
| `chart` | The whole song. Only on `song` |
| `count` | The number of a count-in or a lead-in, in the place of the tuner's letter |
| `tempo` | Only on `main`: the tempo and the meter while the clock stands, such as `100 bpm · 4/4` |
| `pad` | The pad of the MIDI keyboard that does what the space bar does, such as `pad 5`, or `note 40` for a pad without a label. It's between the key and `header.action` |
| `foot[]` | The hints at the foot. Each has `keys`, `does` says what they do, and `pad` which pad does the same. When a pad does only one of two keys, it begins with that key, as in `] pad 4`, and the screen draws the pad after it. It's absent when no pad works |
| `pads` | The pads of the MIDI keyboard as they lie. Absent without `spec.pads`, while no pad works, and when none of them has a place in `spec.pads.rows`. `pad` and the pads in `foot` and `help` come all the same, for a screen that has no room for the picture |
| `pads.rows[][]` | One pad: `does` says what a hit does now, `key` is the key that does the same, and `label` is what is printed on it. `ends` is `true` when a hit ends a recording. A pad without `does` does nothing |
| `pads.others[]` | The hints of `foot` for the keys that no pad in `rows` has |
| `help[]` | The list of all keys, with the same fields. While it is there, the list has the place of the rows |

**The frame** follows `state` first. Only `recording` has a red one. It is the full
frame on the live view and with `taking`, and a thin one on the page of a song
without `taking`, because the room is being saved between the takes. With
`interrupted`, `stopping`, and `unknown`, the header and the frame are those of the
live view, whatever `page` says.

**Keys** are written as the page prints them, with a space between two. `←`, `→`, `↑`
and `↓` are arrows, and `–` stands for `to`. Everything else is a key cap. Each key has
one place at the foot, on every page, and nothing moves there when another one comes
or goes:

| From the left edge, of 1920 | Keys |
| --- | --- |
| 60 | `enter` |
| 340 | `backspace`, `delete`, `↑ ↓`, `− =` |
| 530 | `l` |
| 550 | `b` |
| 752 | `m`, `r`, `g` |
| 850 | `← →` |
| 904 | `s` |
| 1050 | `[ ]` |
| 1160 | `f`, `n`, `k` |
| 1268 | `\` |
| 1406 | `j` |
| 1400 | `esc`, `c` |
| 1860, at the right | `/` |

On the live view, `s` changes how people hear a song: its hint is `direct` while the song
is split, and `split` while people hear it directly. In the list of all keys, it is `hear the
phone at once, or without its parts`.

When a hint has no room before the next one, it loses its pad first, which is also in the
list of all keys, and then a part of its words.

**The pads** have the place of this line, when they are at most 2 rows of 4. Each one is a
square that is 322 by 39 on a page 1920 wide, the upper row from 960 on. The words are at the
left in size 30, and the key at the right in size 20. They get smaller only on a narrow page. A
pad without `does` is an outline, and one with `ends` is red. The keys of `pads.others` stand
beside the squares in two columns, at 1412 and 1671, and two lines, with `/` always in the same
place. When there are more than four, the rest is only in the list of all keys.

- **The corner** keeps the space bar and its long words, and doesn't name the pad. On the live
  view, the square of `space` says what the corner says, because only the screen knows that.
- **Something wrong** has the place of the other keys, except `/`. When it's too long for that,
  it also has the lower row of squares, but never a row with a red one.
- **The list of all keys** is above a larger picture of the pads, with their labels. A line of the
  list names a pad only when the picture doesn't have it.
- **With more pads,** the foot is the line of keys with `pad` beside them, and the picture is only
  under the list of all keys.

`l` is the key of the chord loop. While the clock stands, it is `loop`, and while somebody
teaches one, `end here`. While the clock runs, it's only in the list of all keys, because its
place is taken. `\` is `form`, and comes only when a `Sequencer` has several.

`control` never sends two keys for one place. A `message` comes before the hints and
takes the whole foot, except the place of `/`. So does every other sentence about
something wrong, such as a session that isn't saved. On a quiet live view these
go to the place of the chart, and the keys stay.

With `page`, the foot of the live view is 20 px higher, and the rows get that much less
room.

When the inputs need two columns, the badges are the letters `M` and `S`, because a
word would hide the name.

A **row** has these fields:

| Field | Meaning |
| --- | --- |
| `kind` | `input`, `sequencer`, `song`, `session`, `click`, `layer`, or `new`. A row of another kind is drawn with its name only |
| `cap` | The key that mutes the row, such as `1`, `⇧1` for the eleventh, or `C` |
| `name` | The name |
| `form` | Only in a `sequencer` row: the form of its pattern, such as `signpost`. Absent when its program doesn't have several. It has a line below the pattern, or comes after it in a low row |
| `print[]` | The small print. When it doesn't fit, the last piece is left out first |
| `caps[]` | Keys in the small print that change this row: `I` for the other input and `T` for the next take |
| `note` | Words at the right edge of a song in the list, such as `3 layers` |
| `tracks[]` | The names in `tracks[]` of the line whose sound the row shows |
| `playsInto[]` | Only in a `sequencer` row: the names in `tracks[]` with the sound of what it plays. Absent when the `Studio` has no instrument for it |
| `channel` | Only in a `sequencer` row: its MIDI channel, from 1 to 16. The screen finds the name of its sound in `instruments[]` with it. Its notes are in `sequencers[]` |
| `wave` | A name for the wave of a layer. See below |
| `takeFrom` | Only in the row of the take that is being played: its place in the song, in seconds |
| `lit` | At most one row is lit |
| `muted`, `soloed` | The badges |
| `dim` | Nobody hears the row |
| `thrownAway` | The take is thrown away. The words are in the place of the badges |
| `deleted` | Somebody just deleted the layer. The word is in the place of the badges |
| `typing` | Somebody types the name. `name` is the text so far, also when it is empty or ends with a space. The screen draws a cursor after it, and a long text loses its start |

- On `main`, there is one `input` row for each input, pair, or group of tracks that has a
  key. The screen draws the traces, the parts of an instrument, the line of the parts
  of a song, and the faults as it always did. It finds the row for a trace by
  `tracks`. A row whose tracks have more than one trace is a group.
- On `main`, there is one `sequencer` row for each `Sequencer` that follows the clock of
  the `Recorder`. They come after the `input` row with the sound that they play, in the
  order of `spec.clock.sequencers`, and those without a known sound come last. `print[]`
  is what it plays and `note` why nobody hears it. The note is amber, and grey with
  `dim`, which means that it passes by itself. The badge of such a row is its own mute and
  not the mixer's.
- On `main`, a `cap` stays with its row while the page is open, so the digits can have
  another order than the rows, and one can be missing.
- On `song`, the first row is the click, then come the layers, and the last one is
  `new`: the layer that somebody would record next. It has `tracks` when `control` hears
  who plays.
- During a count-in, the row of the click never has `muted`, because everybody hears
  those clicks.
- On `songs`, no row has a `wave`, because the player reads one song at a time.
- When the rows don't fit, the screen scrolls so that the lit one is in sight. The
  click stays.

While a row has `typing`, `header.state` is `Naming`, the header has no action, and no
row has a `cap`, because every key types.

**The clock** of a room, `page.clock`, is on `main` while a beat runs. It has a line below
the tuner's letter, such as `bar 5 · beat 2`, and the tuner goes on. Only in a count-in,
the beat is a large number in the place of the letter:

| Field | Meaning |
| --- | --- |
| `clock.tempo` | The tempo and the meter, as words |
| `clock.place` | `count-in`, `bar 5`, `last bar`, `starting`, or `playing` when nobody knows the bar |
| `clock.beat` | The beat of the bar, from 1. Absent while nobody knows it |
| `clock.countIn` | `true` in the bar before the first one |

`control` counts the beats itself between two lines of the conductor, and sends a line at
each beat. So a number can be late by what the network takes, and the screen moves nothing
between two beats. When the next bar doesn't come, the count stays at the last beat.

**The chord loop** of a room, `page.loop`, is on `main` while there is a loop, while an
input has chords, or while somebody teaches or types one. It is one line between the tuner and the rows, as wide as the
chart. Nothing else moves when it comes or goes:

| Field | Meaning |
| --- | --- |
| `loop.bars[]` | The chords of each bar: one, two, or none. A bar without one that is still unknown shows its number. Any other one shows nothing, because the chord before goes on |
| `loop.now` | The `bar` and the `chord` in it that play, both from 1. Absent while the clock stands |
| `loop.next` | The next chord with another name, in the same form. While somebody waits for the bar in which they begin to teach, it is that bar |
| `loop.from`, `loop.until` | When the lit bar begins and ends, in milliseconds of `now`, or when the chord of a song began and the next one comes. A line grows at the lower edge of the bar between the two, and stays full after `until`. Absent while nobody knows |
| `loop.heard` | `true` for the last chords of a song and the next one, which don't come around again. A bar without a chord is then an empty place: nobody is sure of that chord |
| `loop.name` | Whose chords these are, as the name of an input. It is absent for the loop of the clock. It is in the place of `page.tempo`, which is absent then |
| `loop.off` | `true` while the loop is turned off. Its chords are struck through |
| `loop.taught` | `true` while somebody teaches it. Then every chord that was heard is as bright as the next one, and a bar without one is unknown |
| `loop.typing` | The `bar` that somebody chose, and its `text` so far, with a space between two chords. The bar has an outline and a cursor |

The bar of `now` is on a lit ground, and its chord is white. The chords of `now` and `next` have
a size of 80 pixels, and all others 44, or 48 on a page with few rows. When a name doesn't fit
at 80, the two get smaller, down to 60. Before they get smaller than that, 4 bars are on the
line in place of 8, and then 2. So every loop has as many bars on the line as its longest name
allows, and that number doesn't change while it plays. A longer loop has `8 of 32` at the right
end, for the open bar or else the one that plays, and moves on by half of the bars on the line.
`#` and `b` are drawn as ♯ and ♭.

**The chart** of a song has its times in seconds from the start of the song:

| Field | Meaning |
| --- | --- |
| `from`, `to` | What the chart shows. `to` is 60, 120, and so on |
| `position` | The place that is heard at `now`, or `place` when nothing plays. It is negative in the count-in of a take from the start. The clock in the header shows it, and never less than 0 |
| `runs` | `true` while it plays. The screen then counts on between lines |
| `place` | Where the next take begins |
| `places[]` | `at` and `label` of the places that the arrows go to: the start, the sections, and the end |
| `bars` | A bar line is `at`, and one after each `seconds`. Absent in a song without bars |
| `sampleRate` | The frames of a second, for `GET /waves` |
| `chords[]` | The chords of the song in their order: `at` and `to`, and `name`, such as `Am`. Absent in a song without chords. `name` is absent where something sounds whose chord nobody is sure of, and the screen shows nothing there |

The row of the layer that the chords come from has `chords` as the first of its `print`.

**The chords of a song** are above the rows, and the tuner's chart is lower to make room. No row
moves when they come or go. The large line has the chord at `position` and the next ones, up to
four in all. Its sizes come from the longest name of the song and stay the same in all of it. Below that is
the timeline, at the scale of the chart, with a line for each chord. Its names have one of two forms:

- **Each name is at its place,** when all of them fit at 32 px or more.
- **Otherwise none is at its place.** Each section has a box with the row that goes around in it, once.
  Another row in the same section begins another box. A box without room for all of its
  names ends in `…`, and one without room for its first name joins the box before it. Without
  sections, the whole song counts as one.

**Where nobody is sure of the chord,** the page shows nothing. The large line keeps an empty place for it,
so nobody takes the chord after it for the next one. The timeline has no name there, and
its line has a gap, as for a silence. In a box, `…` stands for such places too, as in
`C G … F C G`. A row goes around only over chords with a name that follow each other.

A row of names is always the true sequence. A name is never left out without a sign.

`count.number` is the beat, or the number of seconds that are left. `count.words` are
`last bar`, `2 bars`, `seconds`, or `second`. `count.dim` is `true` before the last bar.
`control` sends a line at each beat.

The live sound of a take is at `position` minus its age, because the player hears
the song and plays at the same moment. In a row with `takeFrom`, it is green from
there on, and what the layer played before is pale after `position`.

#### `GET /waves`

The screen gets the wave of a layer from
`http://127.0.0.1:8081/waves?wave=l1-4&from=0&step=1500&count=1920`, beside the
stream, as it gets `/overview`. `wave` is the text in the row. `from` and `step` are in
frames, and `step` is at least 480. `control` passes the request to the player and the
answer back, so
[the contract of the player](../recorder/PLAYER.md#get-waves) has the lines.
A line comes when the player has read that far, and a later line replaces an
earlier one for the same place.

- Another text in `wave` means another wave. The screen keeps the old one until the
  new one comes, and drops what no row names.
- It asks again for the same `wave` when `step` changes with the chart, and 2 seconds after an
  answer that ended early or had the status 503. The player sends no event for a file
  that is there again.
- The status is 404 for a `wave` that `control` doesn't know any more. The next line has
  another one. `control` knows each `wave` before it sends the line that names it. While
  the player still loads the song, the status is 503.

An absent field means that there is nothing to say. A track has no `peak`
when nothing is being measured. An explicit null peak means silence.
A `ready` line that has a `message` and no
`tracks` is from a studio that can't start a session, for example because the
mixer is off. The screen then says Not ready and doesn't offer the space bar.

`last` is always the newest session that is over. `unsaved` is there when an
older one isn't in the archive because of a fault. When there are several,
`control` sends one that needs a person before one that is tried again, and
the newest of those.

| `last.state` | The screen says |
| --- | --- |
| `saving` | That the session is being saved. With a `message`, that it isn't saved yet, and the message, which starts with the time when the operator tries again, if there is one |
| `saved` | The directory, beside Ready or at the foot while somebody plays |
| `failed` | That the session couldn't be saved, and the message |
| `empty` | That the session has no audio |

With `unsaved`, both sessions are on the page:

- When nothing is wrong with `last`, the sentence is about `unsaved`. The
  header, or the foot while somebody plays, says what became of `last`: that it is saved, that it is being saved,
  or that it has no audio.
- When `last` has a fault too, the sentence is about `last`. A short one after
  it says that an older session isn't saved either, and names its directory.

An older screen ignores `unsaved` and says only what became of `last`. An
older `control` never sends it.

A screen that doesn't know a `last.state` says nothing about the session, so
an older one shows only Ready for `empty`. It also ignores the `message` of
`saving`.

Long messages get smaller, wrap to a second line and then lose their end.
Under the rows of a full page they have one line.

`control` decides when the screen is dark, and the rest of a dark line is
still the full picture. During an update, the two programs can be of
different versions, and the screen is then lit. An older screen ignores
`dark` and shows Ready, and an older `control` never sends it. The screen
also ignores `dark` in a line with another state or with a `message`. A
dark screen lights up for Unknown like any other, so it is never black
because the stream ended.

The screen ignores a field that it doesn't know. It also ignores a `tuner`,
a `pitch` or a `playAlong` that makes no sense, because no audio depends on
them. A `playAlong` whose tracks aren't in the line is one of these. With a
`playAlong.state` that it doesn't know, it shows the parts and no words. It shows
Unknown in each of these cases, and never the state of an old line:

- The line has a `state` that it doesn't know, or it can't read the line.
- The line contradicts itself: a `ready` line that has a `session`, or a
  `recording` line that has none.
- The stream ended or didn't open. It tries again every half second.
- No line has arrived for 5 seconds. `control` has to repeat its line at
  least every second when nothing changes.

The first reason stays on the screen until the next good line. A line can be
at most 1 MiB long, and a longer one ends the stream. When `session.seconds`
stays the same for 5 seconds during Recording, the time stands still until it
changes.

## Running it

The pod passes no flags. `--help` lists the ones for a workstation. This
shows an example in a window of its own:

```sh
(printf 'HTTP/1.1 200 OK\r\n\r\n'; while cat testdata/recording.json; do sleep 1; done) | nc -l -N 127.0.0.1 8081 &
cargo run
```

| Variable | Meaning |
| --- | --- |
| `IDLE_WINDOW_GRACE_SECONDS` | How long the program waits for a window, or shows an old picture, before it starts again. The operator sets it. Unset, the program waits forever |

When the compositor restarts, the program loses its window and can't get
another one. With the variable set, its first process runs the rest as a
child and starts the child again when the compositor answers. The container
then doesn't restart, and the kubelet's backoff doesn't leave the monitor
dark.

## When it can't draw

A compositor keeps showing the last picture of a program that no longer
draws, and that picture could say Ready while a session runs. So the program
ends when its window has been out of date for longer than
`IDLE_WINDOW_GRACE_SECONDS`, and the kubelet starts the container again. This
happens after a lost GPU device or a driver that hangs. A window that is
covered, or whose monitor is off, still draws and stays.

| Exit code | Meaning |
| --- | --- |
| 1 | The compositor went away, and the grace period isn't set |
| 2 | A flag is wrong |
| 7 | The compositor gave the program no window within the grace period |
| 8 | The window showed an old picture, or a signal such as SIGSTOP stopped the program |

## How often it draws

The page draws only when something on it changes. While the traces move, it
draws at most 20 times a second. On Ready they stop when the last sound above
-60 dBFS, note or pitch has left the page, so the noise of a quiet room draws
nothing. The line below the chord of now also moves, until `loop.until`. A dark
screen is one picture, and the
program goes on to check that its window is up to date.

## Checks

`make test` runs what CI runs. It needs `cage`, `wlr-randr`, and a Vulkan
device, and Mesa's lavapipe is enough. `make pictures` writes a PNG file of
every example to `target/pictures/`. Look at them after a change to the page.

The single lines in `testdata/` are also fixtures for control. The live
examples in `tests/examples/testdata/` have several JSON lines each.
`tests/examples/song.rs` fills in the intervening levels and notes and
builds a matching overview. `tests/examples/melody.rs` adds the pitches of a
player from `melodies.json`. To replay another stream, pass its lines and
an optional overview document to `Studio::replay` in the picture tests.
The last line sets the clock. Use `Studio::wait` to advance it.

To measure the CPU time to build a frame after the caches are warm, run

```sh
cargo test --release --locked --test examples crowded_frame -- --nocapture
```

This averages 20 frames with 18 tracks and 16 parts. It includes layout
and canvas drawing and leaves out GPU readback and PNG encoding.
