# 16, A chord loop, learned by ear

Proposed on 2026-12-30. On the same day, the field `spec.clock.loop` was built, and the conductor
that says it on the clock. The live view with the line, the typing, and `L` with a MIDI keyboard
came on the same day too. [What was built differently](#what-was-built-differently) has the
differences. The chord finder came a day later, for the song from a phone, and with it the line of
[the chords of such a song](#the-chords-of-a-song-from-the-phone) on the live view. [Plan
20](completed/20-inputs-that-a-field-names.md) then gave the finder every input that
`spec.chords.inputs` names, and the chord its place in the tuner. It also gave `L`
the same inputs. `status.chords` is still open.

[Root plan 110](../../plans/110-a-chord-loop-that-every-sequencer-follows.md) has the whole
idea, and [`midi-operator` plan
04](../../midi-operator/plans/completed/04-a-clock-that-says-the-chords.md) the message to the
`Sequencer`s and what they play. This plan has the loop itself: where it is, how a person fills
it, and the program that hears chords. That program also names the chord beside the tuner.

## The loop

```yaml
kind: Recorder
spec:
  clock:
    name: desk
    playback: computer
    loop:
      bars: ["Am", "F", "C G", "G"]
      begins: { startAt: "2026-12-30T20:14:07Z", bar: 7 }
      learn: { startAt: "2026-12-30T20:14:07Z", bar: 15, length: 4, heard: ["Am"] }
```

- **`bars`** has one text for each bar, from 1 to 32 bars. A text has one chord, or two with a
  space between them, or none when the chord before goes on.
- **The second chord begins in the middle of the bar.** In a meter without a middle, it's the
  next beat after it: beat 3 in 4/4 and 3/4, and beat 4 in 6/8 and 5/4.
- **`begins`** says which bar of which start is the first one of the loop. For any other start
  of the clock, that's bar 1.
- **`learn`** is there while somebody teaches the loop, with what was heard so far. `bars` stays
  as it was until all of the new loop is there. So a key that somebody hit by mistake loses
  nothing.
- **`off: true`** keeps the loop, and the `Sequencer`s play as if there were none.

A manifest leaves all of this out, as it leaves out the tempo. The keys write it, and `kubectl`
can.

**The conductor keeps the place.** `follow-clock` reads the `Recorder` already. It turns the
names into numbers, and hands the whole loop to `recorder conduct` in one more command, `loop`,
before the start and after each change. The conductor finds the middle of a bar itself, because
the meter can change. From then on the bars follow from the number of the bar alone. So the loop
goes on without the API server, `control`, and the operator.

### A chord without a third

People write A for A major. So a chord whose third nobody heard can't be `A` in this list,
because the bass would then play a major third. We'll write **`A5`**, which guitarists know as
the chord that has only its root and its fifth. The page shows the same name.

### When something changes

| What happens | What the loop does |
|---|---|
| Another tempo | Nothing. The loop counts bars |
| Another meter | It has the same bars, and the second chord of a bar moves to the new middle |
| More or fewer bars while it plays | The key writes `begins` too, so that the bar that plays keeps its place |
| Stop, and start again | It begins at its first bar with bar 1 |
| Stop while somebody teaches it | `control` takes `learn` away, and the loop of before is there |
| `follow-clock` starts again | It reads the loop and sends it again. Nobody hears it |
| The conductor starts again | The clock stops, as today. The next start has the loop |
| A `Sequencer` starts again | It joins at the next bar or the one after it |
| `control` or the chord finder starts again while somebody teaches | What was heard is in `learn`. The bars in between have no chord, and somebody can correct them |
| Somebody opens a song | The clock stops, as today. The loop stays, and plays with the next `J` |

## Teaching it

`L` begins, and a pad can be `L` as any other key. On the main page, `backspace` does the same,
because it means "take again" in a song and nothing on this page today. So pad 7 of the usual 8
pads teaches the loop, and nobody has to change their pads. `l` becomes a key that `spec.pads`
can name. In a roll of either, only the first hit counts.

- **It begins at the next bar.** When the clock stands, the same press starts it, and the loop
  begins at bar 1 after the count-in.
- **It ends by itself** after as many bars as the last loop had, and 4 the first time. The page
  says `bar 2 of 4`. The `Sequencer`s play the new loop from the very next bar. `control` then
  moves `heard` to `bars` and the first bar to `begins`, in one write, and nobody hears when.
- **`L` again ends it with this bar,** as the pedal of a looper does. `←` and `→` make it a bar
  shorter or longer. `esc` gives it up.
- **The bass is silent and the drums play.** A person teaches a loop to drums, and a bass that
  guesses would mislead them.

`control` does this, and it has no clock of its own for it. The chord finder says which chord
was in which half of which bar. `control` copies that into `learn.heard`, at most twice in a
bar. The conductor decides from the numbers of the bars when the new loop counts, so a slow
write isn't late: the first chords are there several bars before anybody needs them. In a loop
of one bar, the second half can be late once.

When nothing was heard, the loop of before stays, and the page says so.

## Entering and correcting it

`←` and `→` choose a chord of the loop, and pads 1 and 2 are these keys already. While one is
chosen:

- **Play a chord on the MIDI keyboard,** and it goes there. With the last step, a guitar does
  the same while the clock stands.
- **Or type its name:** `A` to `G`, then `m`, `7`, `#`, `b`, and the others. A comma goes to the
  middle of the bar.
- `→` after the last bar adds one. `backspace` empties a bar, and removes an empty last one.
- While the clock runs, the choice ends after one chord. Otherwise everything that somebody
  plays on top of the loop would go into it. While it stands, the next bar is chosen, so four
  chords on the keys are a loop of four bars.

This is an open field by the rules of [plan 11](completed/11-names-and-sections-of-a-song.md),
with some differences. The space bar still records, because no name of a chord needs it. A pad
does what it does on the page and closes the field, except for the arrows and `backspace`, so a
pad stops the clock at any time. And the field closes after 10 s. Pads 1 and 2 open it with one
hit, and `J` on the computer keyboard is a letter until then.

`shift L` turns the loop off and on.

## The chord finder

The program was in Go first, with the sound from `audio-api`.
[Plan 25](completed/25-the-chord-finder-in-rust.md) moved it to Rust and to PipeWire, and this section
is from before.

A pod of its own, `<recorder>-chords`: the operator's binary with the argument `chords`. It has
no way to the API server. It reads the notes from the listener, the bars from the conductor, and
with step 3 the sound from `audio-api`, and serves `GET /state` as the tuner does. A line has
two things:

- **What sounds now:** the input, whether it's a single note or a chord, and the name.
- **What was in the last 64 bars:** the chord of each half, and whether keys or sound said so.

It never knows whether somebody teaches a loop. So it has nothing to lose when it restarts, and
a fault of it costs neither the tuner nor a session. It's there with `spec.clock` and
`spec.live.notes`, or with `spec.chords`, and only for a `Recorder` with a screen. `ChordsReady`
has the reasons of `TunerReady`, and its priority is below a recorder's.

**From keys,** the code of the bass names the chord. It's in a package of `midi-operator`, which
this operator will import. The chord that was held for most of a half counts. One that comes up
to an eighth early belongs to the next half, because people push chords. Pads don't count. The
listener and the conductor both tell the time on their machine's clock, so on one machine a note
has an exact place in its bar. On two machines, and for sound, the finder counts from the
arrival. We measured 61 to 106 ms from a note to its sound in `audio-api` ([plan
05](completed/05-a-tuner.md)), which is little in half a bar of 0.6 s or more.

**From sound,** with `spec.chords.inputs: [guitar]`. Somebody has to name the inputs, because a
voice or the microphone of a drum would only add wrong notes. It's a tap of its own on
`audio-api`, and a `ServiceAccount` that can hear the `Source`. When both a keyboard and a
guitar played in a half, the first of the two in `spec.chords.inputs` counts.

### How it hears a chord

The crate `chord-ear` has only arithmetic: no model of its own, no network, and no clock. It
learned from no recording. Ten times a second it does this:

1. **A spectrum in thirds of a semitone,** from the last 0.17 s, and from 0.34 s for the bass.
   It follows the tuning of the record, because old ones are often a third of a semitone off.
2. **The notes that explain it** with their overtones, by least squares. That gives 24 numbers:
   how much of each of the 12 notes there is, in the bass and above it.
3. **How well each of 24 chords fits,** major and minor. One table of 50 numbers says it for all
   roots. A test in the package makes up 300 pieces of music, with strings, organ, piano,
   bass, drums, and a voice, and learns the table from them in half a minute.
4. **What usually follows what in a key,** from a short list by hand. The filter follows the
   chord and the key together, and looks back 1.5 s to correct itself. With a clock, a change is
   likely on the first beat of a bar and unlikely between beats.
5. **Whether it's sure:** the root was at least 90% likely over the whole chord, and over the
   last 16 s it was clear too. So it becomes quiet by itself where it's lost, as in most jazz. A
   root with an unclear third is `A5`, unless the song had the same root with one clear third
   before.

**The next chord** is a fact while the splitter runs, because the finder is some seconds ahead of
the player. Without the splitter, the finder looks for places in the last 100 s that went the
same way, and asks what came there. It's sure when the past agrees at least twice, and when its
last guesses came true.

We marked it with 36 songs that aren't in this repository, with chords that other people wrote
down. The marks are the share of the time, 6.5 s of the splitter's delay, and no clock:

| | Songs | Root | Major or minor too | Changes found | Changes too many, a minute |
|---|---|---|---|---|---|
| Rock | 7 | 86% | 80% | 78% | 5 |
| Indie | 7 | 83% | 80% | 73% | 5 |
| Folk | 7 | 83% | 82% | 61% | 4 |
| Blues | 8 | 84% | 73% | 73% | 8 |
| Jazz | 7 | 50% | 41% | 37% | 21 |
| All | 36 | 77% | 71% | 64% | 9 |

- **For comparison,** the first chord of the key all the time gets 56% of the roots, and the
  song's own chords in a random order get 63%.
- **By our own bars,** which are stricter, a sure chord is right in 89%, and it's sure 55% of the
  time. In rock that is 92% and 68%, in jazz 64% and 8%. An `A5` counts as right with the right
  root.
- **The next chord is sure 41% of the time, and right in 85%.** Without the splitter, it's sure
  6% of the time and right in 86%. Both are below the 90% that we wanted.
- **Live,** the root is there 0.8 s after a change in the middle of all cases, and after 1.2 s
  in nine of ten.
- **A table learned from the same songs** gets 2 points more of the roots and 3 more of the names.
  We don't use it, because most of the chords that people published have no licence for that.
- **Jazz fails** because pianists leave out the root, so a chord gets the name of its upper notes,
  and a bass that walks says something else on each beat.
- **It costs little:** about 8 ms of a laptop's core for each second of sound, and 4 MB.
- **These marks are from before** the finder [listened for strikes](#one-instrument-alone). With the
  splitter's delay and the net, nothing changed. Live, a few more names come and go.

### One instrument alone

The filter needs some frames until it believes in a change, because it doesn't know when one came.
For somebody who strums, that is too late. So `chord-ear` also does this, for what is heard live:

- **It finds strikes,** where much of the spectrum grows at once, whatever the level is.
- **It names the chord from the sound since the strike alone,** first after 0.18 s. When two looks
  agree, that name counts until the filter has made up its mind.
- **It believes strikes only while they come true.** In a band, a drum or a voice is often what was
  struck. When less than 70% of the last names from strikes were right by the filter, 1.2 s later,
  nobody reads them. Without this rule, the 36 songs had 39 changes too many a minute, in place
  of 26.
- **It leaves out one note at a time.** When the second strongest of the 12 notes stays weak, there
  is no chord, and the tuner has the place.

We measured it with made-up guitars and with a few guitar tracks. The page shows only names that
are sure, so this is the time until a sure and right one:

| | Changes | Before, half of them after | Now, half of them after | Now within 0.35 s |
|---|---|---|---|---|
| Made up, strummed | 320 | 0.94 s | 0.23 s | 90% |
| Made up, picked | 320 | 0.95 s | 0.22 s | 71% |
| A recorded track, strummed | 53 | 0.88 s | 0.23 s | 75% |
| Three recorded tracks, picked | 159 | 1.0 to 1.6 s | from 0.5 s to never | 8 to 25% |

- **A sure name was wrong less often:** in 5% of the time on the recorded tracks, and 10% before.
- **A picked part where strings hardly ring together** sounds like single notes, and mostly has no
  name. That's the price for a melody without chords. One of the recorded tracks is like that.
- **A melody has the name of a chord for 7% of its time,** and nearly never a sure one. Before, it
  was 99%, and 3% were sure.
- **Songs that people hear live** stay within a point in roots and names, and have 26 changes too
  many a minute, in place of 24.
- **We chose the limits with these guitars and with the 36 songs,** so other guitars can be worse.

### Why there are no sevenths

A table for 7, m7, and maj7, learned from made-up sound only, says after the root and the third
whether there's a seventh. These are the chords whose root and third were right:

| | Sevenths that it was 80% sure of | Right | Found |
|---|---|---|---|
| Made-up guitar, strummed | 163 | 100% | 96% of 170 |
| Made-up guitar, picked | 115 | 100% | 65% of 168 |
| The 36 songs | 61 | 38% | 5% of 427 |

- **In a song, the note of the seventh is mostly a melody.** Among the 40 chords where that note was
  strongest, at most 42% had a written seventh, by any of six measures. No limit came near the 90%
  that we want for a name that is sure.
- **Some of the wrong ones can be right,** because people often write a chord without its seventh.
  We don't know how many.
- **The guitar proves little,** because the same made-up guitar taught the table and tested it.

So the finder names only roots and thirds, until there are recordings of an instrument with
sevenths to test it. If it works there, a field could turn sevenths on for the inputs where one
instrument plays alone.

### A net that helps it

A small neural net helps to name the chords of the split song. The same crate has
[the net](../chord-ear/net/README.md) and runs it: ten small convolutions, and one LSTM that
reads the sound in both directions.

- **It works only with the splitter's delay,** because it needs seconds of what comes after a
  chord. While people hear the phone itself, it rests, and the arithmetic answers as before.
- **No delay is built in.** Once a second, the net answers again for the last 9 s, and the filter
  goes over the last 10 s with those answers. A player hears each place with the newest answer
  that there is, whether the splitter is 6 s late or 8.
- **It's our own, and in the recorder's binary.** It learned only from music that a script makes,
  because most recordings with published chords have no license for that. The file has 146,000
  numbers in 0.3 MB. An image of its own would be one more pull and one more field to fill in.
- **`spec.chords.model.image` puts another one in its place,** as with the splitter's model. A net
  that learned from real songs is better, and the owner of a studio can decide about its license.
  Better ones need no new operator.
- **The net says when there is no chord,** as in drums alone, whose kick has a pitch. It learned
  that no root is likelier than another there: the likeliest one gets about 9%, and the limit
  `sounds` in `model.json` is 10.5%. A higher limit finds more of the drums, but takes the names of
  quiet passages from real songs: with 15%, one song had none for 29% of its time. When people
  hear the phone itself, there's no net, so drums alone can get a name.
- **The level changes nothing.** The same song has the same chords from +3 to -30 dB. An earlier
  rule for drums compared the notes above the bass with a fixed number. That number depended on the
  level, so a quiet phone with low piano chords had no chords for half a minute. The only fixed
  level now is the one for silence, about -74 dB.
- **A file from outside never stops the chord finder.** When it's broken, missing, or too large,
  the chord finder takes its own net, and `ChordsReady` and the log say why. Only an image that
  can't be pulled keeps the pod from starting, because the kubelet mounts it.

These are the marks of the same 36 songs, with the splitter's delay of 6.5 s:

| | Root | Major or minor too | Changes found | Changes too many, a minute |
|---|---|---|---|---|
| The arithmetic alone | 77% | 71% | 65% | 9 |
| With the net | 81% | 76% | 71% | 7 |

We chose the net's numbers in `model.json` with these songs too. So we checked the first two marks
with numbers that were chosen each time on the other songs, and they stayed at 81% and 76%.

Then we took 24 songs that nobody had used for anything, and ran them once:

| | Songs | Root | Major or minor too |
|---|---|---|---|
| Rock | 5 | 82% | 78% |
| Indie | 5 | 92% | 92% |
| Folk | 5 | 89% | 86% |
| Blues | 4 | 78% | 70% |
| Jazz | 5 | 59% | 53% |
| All | 24 | 80% | 76% |

It found 69% of their changes, with 6 too many a minute. With so few songs of a kind, only the
last line says much. When people hear the phone itself, without the net, it's 78% and 72%, and 23
changes too many a minute.

We measured the 24 songs and the next two points with the earlier rule for drums, above. The table
of the 36 songs has the new marks, and the change took 0.1 to 0.3 points of the names there. With
the numbers that we ship, the shares of what is sure and right stayed the same, within a point.

- **More is sure, outside jazz.** The chord now is sure 73% of the time and right in 91%, with
  numbers chosen on other songs. The arithmetic alone has 62% and 89%.
- **The next chord is right more often, but not sure more often.** Two seconds before it comes,
  it's sure in 48% of the cases and right in 91%. The arithmetic alone has 50% and 84%.
- **Jazz stays weak.** A chord is sure 15% of the time, and right in only 70% of that. **Folk
  gained nothing** in its names on the 36 songs.
- **A larger net that learned from recordings** was about 5 points better on the 36 songs.
- **It costs more than the arithmetic.** On a laptop, the whole chord finder takes about 3% of a
  core with our net, about 13% with the larger one, and 1% without one. It works in one goroutine,
  in pieces of less than 40 ms. After each song, the log says what it took. We measured this with
  other programs running.
- **Go's `simd` package is still an experiment.** It saved a fifth in a trial, so we don't use it.

**`form` isn't there.** The state never has it, and a reader has to work without it.

### What we know about the guitar

A prototype read recorded guitars. Everything here is from two songs at one studio:

- **Four layers of one song at 100 beats per minute.** The root was the same in all four in 83
  of 108 half bars, and in at least three in 107. The person who played says that these are the
  chords.
- **A loop of 8 bars in another song** was heard the same way three times, except for one half
  bar.
- **How soon.** At 53 changes of the chord, this many roots were right after a time. The program
  was given the moment of the change, and "right" is what most layers said:

  | After the change | All four layers | The clearest layer |
  |---|---|---|
  | 0.15 s | 71% | 52 of 53 |
  | 0.35 s | 86% | 52 of 53 |
  | 0.5 s | 89% | 52 of 53 |

- **Major or minor is weak,** and nobody has tested a song with minor chords. So many bars will
  say `A5` where a person plays Am.
- **Tested later:** finding the moment of the change, and telling a chord from a single note, as
  [above](#one-instrument-alone).
- **Not tested at all:** another guitar, a microphone in a room, distortion, and a capo.

## The chord beside the tuner

Built on 2026-12-31. [Plan 20](completed/20-inputs-that-a-field-names.md#the-chord-in-the-tuners-place)
has the rules as they are now. In them, `control` knows no attacks, and the MIDI keyboard has no rule
of its own. The chord finder [finds them itself](#one-instrument-alone).

While somebody plays, the page names what it hears: a single note with its cents, as today, or a
chord with its name, in the same place. It needs no loop and no clock.

- **From one attack to the next.** Without bars, a stretch of sound begins when somebody strikes
  the strings and ends with the next attack or with silence. What it is, a note or a chord, is
  decided once for each stretch. So the two never take turns while a chord rings.
- **A name comes when it has been the same for 0.1 s,** and not before 0.25 s. So it's there
  about 0.35 s after the strum. Within a stretch it can only gain its third, as from `A5` to
  `Am`, or change once when a longer look says another root.
- **The next stretch keeps the old name until it has its own.** Somebody who plays four chords
  sees four names, and no letters or gaps between them.
- **A note has the benefit of the doubt.** Somebody who turns a peg needs the tuner. A letter
  waits for the chord finder for at most 0.2 s after an attack, and only when the name of a
  chord is there. When the tuner holds a steady pitch for half a second, it's a note. Without
  the chord finder, the tuner is as it is today.
- **When it isn't sure of the root, it shows no new name.** The last one turns dim, and after 1
  s it's gone. The level below it still shows that the input is heard. A name with a question
  mark would be one more thing to read.
- **A chord can take the tuner's place from another input.** Today only an input with a pitch
  gets it, by the rule for the loudest one. An input with a chord will count in the same way.
- A chord has no cents, so the number at the right and the line of the chart are empty.
- A chord on the MIDI keyboard has its name there too, when nobody plays an input of the tuner.

`control` chooses between the two, because it already decides what the page shows. The chord
finder and the tuner don't know each other.

It comes before the loop from the guitar on purpose. A wrong name here costs nothing, and after
some evenings everybody knows how far to trust it.

## The loop on the page

The line of the loop is between the tuner and the rows. Its bars share the width of the chart:
the one that plays is on a lit ground, the next one is brighter than the others, and the place
says enough about the rest. While somebody teaches it, the bars to come have only their numbers.
While the clock stands, all are dim. With more than 8 bars, the line shows the 8 around the one
that plays, and `9 of 32`. When names are too long for that, it shows 4 or 2. [Plan
15](completed/15-a-page-with-a-tree.md) has the heights.

## The chords of a song from the phone

Built on 2026-12-31. Somebody who plays along wants to know the next chord, and about when it
comes.

- **It's the line of the loop.** The lit block is the chord of now, the bright one is the next,
  and the rest is dim. Whoever can read a loop can read a song.
- **The chord of now is always in the third of four places,** with the two before it at the left
  and the next one at the right. So the eye doesn't have to look for it.
- **A guess is never shown.** The program says for each name whether it's sure. Without that, the
  place is empty. Before the first sure name there is no line.
- **Now and next are 80 pixels high, and the others 44 or 48.** People read these two from
  across the room, with a guitar in their hands. A page with 14 rows has the same sizes, because
  its rows are 5% lower. They begin at the same place without chords, so that nothing moves.
- **A name that goes away stays in its place** until there is another one, and is lit for 1.3 s
  more. When people hear the phone itself, the finder is unsure for up to a second near each
  change, and a line that showed that would blink with every chord. So the name of before can
  be lit for a moment too long. `A5` and `Am` after each other are one chord too, because the
  third of a chord is often known later than its root.
- **A chord that is late is due.** While a splitter starts slowly, the next chord can have a time
  that is over. The line below the lit block is full then.
- **A thin line at the lower edge of the lit block says when.** It grows until the change. A loop
  and a form have it too, and there it grows with each bar. A number would have to be read, and
  the time of a change is only about right. When the change is late, the line stays full.
- **A form that comes around again,** such as 12 bars, would be a loop with the place in it.
  `control` can show one, and the finder doesn't say any yet.
- **The loop of the room is the truth while the clock runs.** While the clock stands and a song
  sounds, people play to the song. The line then has the name of the input in the place of the tempo.
  Beside the chords of a song, everybody would read the tempo of our clock as the one of the
  song.
- **The line stays for 4 s without sound,** so that a rest in a song doesn't make it blink.

When the finder is gone, silent, or says something that `control` can't read, the line goes away
some seconds later. So nobody notices a connection that comes back.

## In a session and a song

- **`Recording.status.chords`** has an entry for each loop that counted, and for each
  correction: `startAt` and `bar` say from where on, `place` which bar of the loop that was, and
  `bars` has the chords. With `status.tempo`, that gives each chord its place in the files.
  `follow-clock` serves the last 20 with its state, so the operator reads them on the stream
  that it has. `session.yaml` gets the same list, as `chords`. A recorder that doesn't know the
  field gets the file without it, as for `tempo`.
- **It comes after everything else in a pass,** as the tempo does. When the bars are unknown,
  there are no chords, and the audio doesn't notice.
- **A `Song`** that somebody opens from a session with one tempo and one loop gets `spec.loop`,
  with `bars` and `at`, the frame of its first bar. The last correction counts for the whole
  song. The names are above the bars of its chart. Nothing in the song plays them yet, because
  `Sequencer`s don't play in a song. A song never changes the loop of the `Recorder`.

## What was built differently

The page and the keyboard, on 2026-12-30:

- **`control` finds the chords of the keyboard itself.** It has the notes of the listener and
  the bars of the conductor already, and a chord from keys costs no arithmetic. So a pod of its
  own had nothing to add, and there is one less thing that can be missing in a studio. The chord
  finder comes with the sound, and then `control` takes its halves of the bars in the same way.
- **`learn.heard` has a half as soon as it's over,** and the page shows the chord that somebody
  holds now a moment earlier.
- **`L` in the first half beat of a bar ends the loop with the bar before.** People press a pedal
  on the one, and mostly a little late. Before the first bar, `L` gives up.
- **After a loop is complete, `L` does nothing for 2 seconds.** Somebody who wanted to end it with
  its last bar would otherwise begin another one.
- **When the clock stops in the last bar, the loop is complete.** Only an earlier stop takes
  `learn` away.
- **After 10 s, an open bar saves a chord that is complete,** as `→` would. Letters then do
  nothing for 2 seconds, and the space bar and the pads work.
- **A pad for `esc` cancels in an open bar too.** The other pads save the bar and close it.
- **Two notes have to sound together to be a chord.** The bass also follows single low notes, but
  here they would write a bass line or a melody into the loop as `A5` or `C5`.
- **A chord can come an eighth early, but at most a quarter of the shorter half of its bar.** In
  2/4, an eighth is half of a half, and a chord on the beat would lose against the one before.
- **`off` stays while somebody teaches,** and goes when the new loop is complete. The clock says
  `learn` all the same.
- **What somebody taught or gave up is so on the page at once.** When the API server refuses the
  write, the page tries again after 1 s, 2 s, and so on up to 30 s. `J` gives the loop up too
  then, because the clock may not stop. The page never tries `J` again by itself, because the
  beat would stop at a time that nobody chose. When somebody else writes the bars meanwhile,
  theirs stay.
- **Two chords with common notes are one bar when those keys stay down.** The page can't tell
  that from a suspension that resolves, or from a melody above a chord, so the manual says to
  lift the hand.
- **When the keyboard is gone for 2 s, the old loop stays.** An empty rest of the loop would look
  as if somebody had played nothing.
- **Pads 1 and 2 open a bar only while the clock stands.** While it runs, somebody who hits one
  by mistake would have their next chord in the loop.
- **`J` in an open bar starts and stops the clock,** except after `ma`, as in `maj7`.
- **A line without room for long names has two bars,** the one that plays and the next one.
- **A letter with which no chord can go on is refused at once.** So a wrong name never waits
  until `enter`.
- **`L` has its hint only while the clock stands.** While it runs, the foot has no room, and the
  list of all keys has it.

The chord finder, on 2026-12-31:

- **It hears the phone first, and not yet the guitar.** Somebody who plays along to a song wants
  the next chord more than a loop. So it came with `spec.playAlong`, and `spec.chords.off`
  turned it off. Plan 20 put `spec.chords.inputs` in the place of both.
- **Its times are the ones at which a player hears the sound.** With the splitter, that is some
  seconds after the finder heard it, so the next chord is a fact. The finder follows the
  splitter's state for the delay, and keeps each stretch of the song with the delay that it had.
  A step that is too slow, a skip, and `S` in the middle of a song each begin another stretch.
- **When nobody knows the delay, it says no chord.** A chord at the wrong time misleads somebody
  who plays. A splitter that is gone for 5 s counts as unknown, unless people heard the phone
  itself.
- **It doesn't read the conductor.** A song from a phone isn't in time with our clock, and the
  beats of another tempo would make the chords worse.
- **The reader says where the splitter is.** The finder has no way to the API server, and the
  address in its arguments would start it again with each pod of the splitter. It takes only an IP
  address with the splitter's port, so that a reader can't send it anywhere else.
- **4 seconds of silence end a song.** The arithmetic then begins again, so that one song doesn't
  foretell the next. Two songs without a gap are one for it.
- **It listens for 30 s without a reader,** so a screen that restarts finds the song as it was.
- **It shares the `ClusterRole` and the `PriorityClass` of the tuner.** So an update of the
  operator needs no new rights.

## Steps

With the numbers of root plan 110:

- **2a.** `loop` without `learn`, the command to the conductor, the line on the page, the choice
  of a chord and the typing, and the session. With the bass, that's a band that knows the song.
- **2b.** The chords from the notes of the listener, `L`, and chords that somebody plays
  into a chosen bar.
- **3.** Its ear for sound, and the name beside the tuner. Built, in plan 20.
- **4.** The loop from the guitar: only the halves of the bars from the sound, because the rest
  is there. Built, in plan 20.

## What we set aside

- **The conductor or the listener finds the chords.** The first has to keep the time and the
  second can't miss a pad.
- **The tuner finds the chords too.** It would save a tap. But a detector that we'll change
  often would share a process with one that has to stay as good as it is.
- **The operator writes what was learned.** It would work without a screen. But a new leader can
  take many seconds, and the operator writes no `spec` today. So a room without a screen enters
  its loop with `kubectl`.
- **The learned loop at once in `bars`.** A mistaken press would then lose the loop, and nobody
  could tell a loop with gaps from one that isn't finished.
- **The last bars that somebody played, taken when they press `L`.** The chord finder has them,
  so this can come later. It's hard to say with one key which bar was the first.
- **A length that the program finds by itself.** Am, F, Am, G has a repetition after 2 bars that
  isn't one.

## How we'll prove it

- Tests with a fake chord finder press each key in each state of the page, and restart each
  program in the middle of teaching. `kubectl`'s patch and the key have to give the same object.
- The real chord finder reads the notes of the listener's examples, with a hand that is early,
  late, and silent. A test writes the bars at the last moment, and the conductor still plays the
  new loop from the right bar.
- The conductor's ticks are measured with and without a loop, with `smoke/conduct.sh`.
- A session with the loop, with the chord finder killed, and with no clock has the same audio.
- For the sound: the arithmetic gives the numbers of the prototype for the same files, which
  stay out of the repository. Synthetic strings are in the tests. Before step 3 goes to a
  studio, somebody records scales, the tuning of six strings, single notes with open strings
  that ring, and minor chords. We count how often a note is called a chord. During a tuning that
  has to be never.
- Then step 3 runs for some evenings, and step 4 waits for what people say about it.
