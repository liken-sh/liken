---
name: play-with-drums
description: "Play an instrument with drums and a click that the cluster plays on a synthesizer, and start, stop, and change them from the keyboard and the screen of a studio: from an empty namespace to the first beat, with a MidiClock, spec.clock of a Recorder, and two Sequencers. Covers the keys, what the screen shows, a chord loop that the bass follows, taught on a guitar or a MIDI keyboard, or typed, recording while the drums play, and what to do when the clock doesn't start or a Sequencer doesn't play. Use when somebody wants drums or a metronome to practice or record with, or a band that knows the chords of a song."
---

This skill is the guide at https://liken.sh/recording/docs/guides/play-with-drums/, emitted for agents. Before the first command that reaches a cluster, run `kubectl config current-context` and confirm that it names the cluster the person means. A `liken` command that takes a deployment directory reaches that directory's cluster, whatever the context is.

# Play with a click and drums

When you finish this guide, somebody with a guitar presses `J` on the keyboard in the
studio. The screen counts one bar, and a synthesizer in the room plays drums to it. The
same keyboard changes the pattern and the tempo.

Four objects do this. A *MIDI clock* is the beat: a stream of short messages without any
sound. A *sequencer* is a program that plays notes to that beat, and each one plays one
MIDI channel of a synthesizer. Drums are usually on channel 10.

| Object | What it does |
| --- | --- |
| `MidiClock` | The beat that every program follows |
| `Recorder` with `spec.clock` | Sends the beat at the speed of the mixer, and has the keys |
| `Sequencer` named `drums` | Plays drum patterns |
| `Sequencer` named `click` | Plays a wood block, to count in |

You need:

- a [`Recorder` with a screen](https://liken.sh/recording/docs/guides/start-and-stop-with-a-keyboard/), and a mixer
  with USB playback;
- [`midi-operator`](https://liken.sh/midi/docs/guides/install/), with a version that has
  the kinds `MidiClock` and `Sequencer`, on the machine of the mixer;
- a synthesizer that can play drums, on that machine too, as a
  [`Synthesizer`](https://liken.sh/midi/docs/guides/connect-a-synthesizer/). Its sound
  comes back on two inputs of the mixer;
- Kubernetes 1.36 or newer.

## 1. Add a clock to the studio

Use the namespace of your `Studio` and your `Recorder`. If you have neither, create a
namespace, [describe the wiring](https://liken.sh/studio/docs/guides/describe-the-wiring/)
of your studio, and [create the `Recorder`](https://liken.sh/recording/docs/guides/start-and-stop-with-a-keyboard/).

Then follow the first three steps of
[Play with a MIDI clock](https://liken.sh/recording/docs/guides/play-with-a-midi-clock/#1-name-the-playback), up to
the `Recorder` whose `ClockReady` is `True`. That gives you a `MidiClock` named `band`. Come
back here before you start it, because the keys do that.

## 2. Declare the click and the drums

```yaml
apiVersion: midi.liken.sh/v1alpha1
kind: Sequencer
metadata:
  name: click
  namespace: music
spec:
  image: ghcr.io/liken-sh/midi-operator-click:<version>
  clock: band
  plays:
    synthesizer: rack
    channel: 9
---
apiVersion: midi.liken.sh/v1alpha1
kind: Sequencer
metadata:
  name: drums
  namespace: music
spec:
  image: ghcr.io/liken-sh/midi-operator-drums:<version>
  clock: band
  plays:
    synthesizer: rack
    channel: 10
  pattern: straight-eighths
```

Replace `<version>` with the release of `midi-operator` that you installed, and `rack`
with the name of your `Synthesizer`. Each `Sequencer` needs a channel of its own, and a
drum kit on it. Select a sound of the synthesizer that has a drum kit on both, or leave
out the click. If your manifest is applied again and again, as Flux does, leave out
`pattern` and `muted`, because the keys write them.

```
$ kubectl -n music get sequencers
NAME    CLOCK   CHANNEL   PATTERN            MUTED   READY   REASON            AGE
click   band    9                            false   True    CablesConnected   1m
drums   band    10        straight-eighths   false   True    CablesConnected   1m
```

The click counts the first bar and is then silent. Its other pattern, `every-beat`, goes
on. [Run a sequencer](https://liken.sh/midi/docs/guides/run-a-sequencer/) has everything
else about the kind.

## 3. Play

The screen has a row for the sound of the synthesizer, with its level. Below it, thin lines
lead to a row for each `Sequencer`, with the sound and the MIDI channel that it plays, its
pattern, such as `rock · straight eighths`, and its notes. The notes need
[`live.notes`](https://liken.sh/recording/docs/guides/start-and-stop-with-a-keyboard/#show-what-somebody-plays) and
one more virtual cable for each `Sequencer`. The click has no `pattern`. When
you play another part of the same synthesizer, it has a row there too. A `Sequencer` whose
synthesizer isn't an
[instrument of the `Studio`](https://liken.sh/studio/docs/guides/describe-the-wiring/#add-an-instrument-that-plays-over-midi)
has its row below all others.

Press `J`. The screen counts one bar in big numbers, and the drums come in on the next
beat 1. Then the bar and the beat stand below the letter of the tuner, so you can tune
while the drums play.

| Key | What it does |
| --- | --- |
| `J` | Starts the beat. While it runs, stops it at the end of the bar. A second press within 0.7 seconds does nothing. |
| `[` `]` | Plays another pattern, of those that fit the meter. |
| `shift` with `[` `]` | Goes to the first pattern of another style. |
| `\` | Plays the next [form](#change-the-form), or the one before with `shift`. |
| `−` `=` | Makes the beat slower or faster by 1 beat a minute, or by 10 with `shift`. It goes from 40 to 240, and in 6/8 to 480. |
| `B` | Tap the tempo: press it on each beat, at least twice. |
| `R` | Goes to the next meter: 4/4, 3/4, 6/8, 2/4. The speed of the music stays the same. |
| `L` | Teaches [a chord loop](#give-the-band-your-chords). |
| `←` `→` | Chooses a bar of the chord loop, to type its chord. |
| `↑` `↓` | Selects another row. |
| `M`, or the digit of a row | Mutes that row, or ends its mute. |
| `/` | Shows all keys. |

With [`spec.pads`](https://liken.sh/recording/docs/guides/start-and-stop-with-a-keyboard/#hit-a-pad-in-place-of-a-key),
the pads of a MIDI keyboard do this too, and the foot of the screen is a picture of them. The
usual ones have `J`, `B`, `]`, and `\`, and the pad for `backspace` does what `L` does. The
square of that pad has the `L`, and the list of all keys has no `backspace`. After
a hit of the pad for `J` or `backspace`, wait 0.7 seconds before you hit it again.

**With several `Sequencer`s that have patterns,** such as drums and a bass, `[` and `]`
change the one that you changed last. Before you changed one, they change the one on MIDI
channel 10, where drums usually are, or the first one if none is there. Every other one that plays a
pattern of the same name goes along, if it has the new pattern too. To change only one,
select its row first.

### Change the form

A *form* says what the drums and the bass do with their pattern over more bars, such as a
fill at the end of every 8. [Choose a
form](https://liken.sh/midi/docs/guides/run-a-sequencer/#choose-a-form) has the ones of
`midi-operator`. The screen has the form below the pattern, or after it in a low row, when a
`Sequencer` has more than one.

- **`\` goes to the next form** in the order of their numbers, and after the last one to the
  first. A form in another meter than the beat is left out.
- **The drums and the bass change together** while they play the same form. One that plays
  another form stays as it is. To change only one, select its row first.
- **Each pattern has its own usual form.** When `\` comes back to it, the key removes
  `spec.form`, and then the next pattern brings its own form again. Any other form stays
  when you change the pattern.
- **A new form begins with the next bar,** as a pattern does.

### The tempo and the meter

**In 6/8 the tempo counts eighths,** and two of them last as long as one beat in 4/4. So
`R` doubles the number on the way to 6/8, and halves it after that: 100 in 4/4 is 200 in
6/8, and 100 again in 2/4.

The keys for the tempo and the meter work only while the beat runs. A new pattern, a new
meter, and a mute begin with the next bar, and a new tempo with the next beat. The
screen shows what you chose at once.

- **`bar 5 · beat 2`** is the second beat of the fifth bar. The numbers are for finding
  your place. They can be some hundredths of a second behind the sound, so play to what
  you hear.
- **`playing` without a number** means that the drums play, and that the screen doesn't
  hear from the beat. The keys work.
- **`last bar`** means that the beat stops when this bar ends.
- **Orange words in a row** say why a `Sequencer` doesn't play, and what to do. While they
  are there, its channel is free for you: when you play it, the part gets a row of its own,
  with your notes.
- **A pattern between two rows** is the one that both play, and so is its form.

**To play a song from a MIDI file beside the drums,** add a
[file player](https://liken.sh/midi/docs/guides/play-a-midi-file/). It gets a row of its own,
and its files are its patterns.

**The rows are in the order of their names.** To choose another one, name the `Sequencer`s in
the `Recorder`. The ones that you leave out come after them:

```yaml
spec:
  clock:
    name: band
    playback: computer
    sequencers: [drums, bass, click]
```

A row keeps its digit while the page is open. So after such a change, the digits can be out
of order until you open [your songs](https://liken.sh/recording/docs/guides/record-a-song-in-layers/) and come back, or
until the screen was dark.

**The space bar records as always,** and has no effect on the beat. The drums are in the
tracks of the synthesizer. If a keyboard plays the same synthesizer, both are in the same
tracks.

Opening [a song](https://liken.sh/recording/docs/guides/record-a-song-in-layers/) stops the beat at once, because a
song has a click of its own. A phone sends no beat, so the drums don't follow a song from
a phone. While the beat runs, the letters of
[a song's parts](https://liken.sh/recording/docs/guides/play-along/) do nothing.

The screen stays on while the beat runs. After 30 minutes in which nobody pressed a key
and nobody played, the beat stops. That never ends a recording.

## Give the band your chords

Play four chords once, and a bass plays them with you, again and again, while both of your
hands are on the guitar. That is the *chord loop*: a row of bars with a chord in each, or two.
On the screen it is a line below the tuner. The bar that plays is on a lit ground, and the
next chord is as large, without the ground. A thin line grows along the lower edge of the lit
bar, and when it reaches the end, the next bar begins. Without a loop, the line of chords
isn't there.

While the beat stands and somebody plays, the same line shows
[the chords of an input](https://liken.sh/recording/docs/guides/show-the-chords/) that `spec.chords.inputs` names, and has the
name of the input in the place of the tempo. Your loop is back when you start the beat, or 4 seconds after
the last sound.

Only a `Sequencer` that knows chords plays them, such as a
[bass](https://liken.sh/midi/docs/guides/run-a-sequencer/). Drums begin their pattern with
the loop.

### Teach it by playing it

Play it on any input that `spec.chords.inputs` names, such as a guitar or a synthesizer with a MIDI
keyboard. [Show the chords](https://liken.sh/recording/docs/guides/show-the-chords/) says how to name one, and when the chords of
an instrument come from its notes.

1. Press `L`, or hit pad 7. The screen says `listening`, and waits for you as long as you need.
   If the beat stands, the same press starts the click and nothing else. Change the tempo with
   `−` and `=` until it suits you. If drums and bass play already, they go on.
2. Play your chords. The first one begins bar 1. From then on, hold a chord in each bar, or one in
   each half of a bar. When a half is over, its chord is on the line. From the sound of a guitar,
   that takes up to a second longer. The bass rests meanwhile.
3. Stop when you are done. After two bars without a strum, the loop begins again at bar 1, with
   drums and bass, and without the two bars. You can take the guitar now.

| Key | While you teach |
| --- | --- |
| `L`, or pad 7 | Ends the loop now, and the bar that plays is the last one. In the first half beat of a bar, that's the bar before. Before your first chord, it gives up |
| `esc` | Gives up. The old loop stays, and a beat that `L` started stops |

To do it again, press `L` again. While the beat stops at the end of its bar, only `shift`
with `L` works, which [turns the loop off or on](#play-without-it-for-a-while). The old loop stays
until the new one is complete. When nobody played a chord, when the beat stopped
too early, or when nobody could hear any of the inputs for more than 2 seconds, the screen says so, and the
old loop stays. A loop that you turned off stays off until then too.

- **The click ticks on every beat** while the screen listens, also with a pattern that usually
  plays only a count-in. Muted, it stays silent, and you can go by the large number on the screen.
  Beside drums that play already, it keeps its pattern.
- **Bar 1 begins with the beat nearest to your first strum.** When the band plays already, it
  begins at the nearest bar line, so strum on beat 1.
- **A chord that rings on doesn't keep the loop open.** Only a new strum does. One empty bar in the
  middle belongs to the loop.
- **The last upstroke of a bar starts no new bar,** unless it has another chord. In a fast 2/4, the
  loop waits for a third empty bar, because two are over so soon.
- **One strum at the end is no bar of its own.** When you go back to the first chord and let
  it ring, the loop has 4, 8, 12, or 16 bars without it. With two strums, or with another number of
  bars, it stays in the loop.
- **A loop has at most 32 bars.** Then it goes around by itself.
- **You can be early.** A chord that you strike up to an eighth before a half counts for that
  half. In 2/4 and 3/4, that is a sixteenth. The chord that you hold longest in a half gets it.
- **When you play nothing, the chord before goes on.**
- **A chord without a third gets a 5,** such as `A5`, and the bass plays no third to it.
- **A single note is no chord,** and neither are the notes of a chord one after the other. Two
  notes have to sound together. So you can play a melody between two chords.
- **If the API server doesn't take the loop,** the screen says so. It goes on with your chords,
  and tries again after 1 second, then 2, and at last every 30. The bass can only play them when
  that worked. Until then, only the screen's pod has these bars. If it starts again, they
  are lost, and the old loop stays.
- **When several inputs have a chord in the same half,** the first one in `spec.chords.inputs` counts.
- **Look at the names when you teach with a guitar.** The chord finder can be wrong, or not sure
  of a chord. Then the chord before goes on, and you can type the right one. A name of the last bar can
  come a moment after the loop began to go around, and the bass plays it from then on.

### Type it, or correct a bar

1. Press `→`. The bar that plays is open, or the first one while the beat stands. `←` opens
   the last one. Only the computer keyboard opens a bar, because you type its chord there. A pad
   for `left` or `right` doesn't, so a hit by mistake can't put your next chord into the loop.
2. Type the chord: `a` `m`, or `f` `#` `m` `7`. For a second chord in the middle of the
   bar, type `,` and then the chord. The screen refuses a letter with which no chord can go
   on, and says which ones can. You don't have to wait until the bar is open.
3. Press `→` for the next bar. After the last one, that adds a bar.
4. Press `enter`.

| Key | In an open bar |
| --- | --- |
| `←` `→` | Saves the chord, and goes to the bar before or the next one |
| `enter` | Saves the chord, and closes the bar |
| `backspace` | Erases a letter. When nobody typed, it empties the bar, so the chord before goes on, and removes the last bar if it is empty |
| `esc` | Closes the bar without saving it |
| `J` | Saves the chord, closes the bar, and starts or stops the beat. After `ma`, it's a letter, as in `maj7` |
| The space bar | Saves the chord, closes the bar, and records as always |

**You can also play the chord into the open bar** on the MIDI keyboard. While the beat stands,
the next bar opens when you let go or strike the next chord, so four chords are a loop of four
bars. Lift your whole hand between two chords that share notes, such as Am and F. With the
shared keys still down, the screen takes both for one chord. While the beat runs, the bar
closes after one chord, because everything else that you play would go into the loop too.

A bar closes by itself after 10 seconds without a key, and saves a complete chord. The pads
do what they always do, and close the bar. Only the ones for `←`, `→`, `backspace`, and `esc`
work in it.

### Play without it for a while

`shift` with `L` turns the loop off, and the bass follows the keyboard again. The chords are
struck through until you press `shift` with `L` again. To delete the loop, press `←`
for its last bar, and then `backspace` until no bar is left.

The keys never start, stop, or change a recording, and a session with a loop has the same
audio. In [a song](https://liken.sh/recording/docs/guides/record-a-song-in-layers/), `backspace` is a new take, and
there is no loop.

**The loop is in `spec.clock.loop`** of the `Recorder`, where
[`kubectl` can write it](https://liken.sh/recording/docs/guides/play-with-a-midi-clock/#give-the-clock-a-chord-loop)
too. Leave it out of a manifest that Flux or another program applies again and again, as you
leave out the tempo. Otherwise your chords go back to those of the manifest.

## What the keys may change

A key writes a field, and `kubectl` can do the same. For example, this starts the beat
and mutes the click:

```sh
kubectl -n music patch recorder practice --type merge \
  --field-manager=recording-operator-keys \
  -p '{"spec":{"clock":{"startAt":"'$(date -u +%Y-%m-%dT%H:%M:%SZ)'"}}}'
kubectl -n music patch sequencer click --type merge \
  --field-manager=recording-operator-keys -p '{"spec":{"muted":true}}'
```

The operator gives the screen's pod a `Role` in its namespace, `practice-clock-keys`. It
allows changing this one `Recorder` and the `Sequencer`s that follow its clock, and no
other. RBAC can't limit it to the field `clock`. So whoever takes over the screen's pod
could change every field of the `Recorder`, and the image of these `Sequencer`s, which
runs without a token and without privileges.

## When it doesn't play

| What the screen says | What to do |
| --- | --- |
| `The clock can't start.` and a reason | Do what the reason says. The condition `ClockReady` has it too. |
| `The screen can't see it` after `J` | The beat starts and stops all the same. The operator can't reach the program that sends it, and [Troubleshoot a session](https://liken.sh/recording/docs/guides/troubleshoot/#the-midi-clock-doesnt-start) says what to do for `ConductorUnreachable`. |
| `The clock stops when its program answers again` | Wait some seconds. The program that passes your keys on is connecting to the one that sends the beat. If the beat goes on, press `J` again. |
| `The clock starts, but nothing plays on it.` | Declare a `Sequencer` whose `clock` is the name of the `MidiClock`, in the namespace of the `Recorder`. |
| `The Recorder has no inputs for chords` after `L` | Set [`spec.chords.inputs`](https://liken.sh/recording/docs/guides/show-the-chords/). Or press `→` and type the chords. |
| `Nobody hears` and your inputs, after `L` | The chord finder doesn't run or can't be reached, and no MIDI keyboard is connected. The condition [`ChordsReady`](https://liken.sh/recording/docs/guides/troubleshoot/#no-chords-are-found) says more. Or press `→` and type the chords. |
| `The screen listens from now on` | The screen's pod started again while you taught a loop, and the chords from before are lost. Play the loop from its first chord, or press `esc`. |
| `nobody can teach a loop` after `L` | The operator can't reach the program that sends the beat. The condition `ClockReady` says why. Typing works. |
| `The screen doesn't know yet whether the clock runs` after `L` | Press `L` again after some seconds. The screen is connecting to the program that sends the beat. |
| `The loop isn't saved yet` | The API server refused the loop or didn't answer, and the reason follows. The screen tries again until it works, also with what you change meanwhile. While you still teach, `esc` gives the loop up. |
| `The clock didn't stop. Press J to try again` | The API server refused `J` too. The screen tries again only for the loop. |
| `Nobody hears` and your inputs, `any more` | Connect the MIDI keyboard again, or wait until `ChordsReady` is `True`, and press `L`. |
| `No chord was heard` | Hold at least two different notes together. If the keyboard's notes aren't on the screen, look at the condition `LiveReady`. For other inputs, see [No chords are found](https://liken.sh/recording/docs/guides/troubleshoot/#no-chords-are-found). |
| The chords are on the line, and the bass doesn't play them | Look for `mute` in its row. If the chords are struck through, press `shift` with `L`. |
| No row for a `Sequencer` | Compare its `spec.clock` and its namespace with the ones of the `Recorder`. If they are the same, look in the screen's log for `the pod may not read them`. |
| `no synthesizer has the name` | Correct `spec.plays.synthesizer`, or declare the `Synthesizer`. |
| `a MIDI port is missing` or `several MIDI ports match` | Connect the instrument, or correct the selectors in `spec.plays` and `spec.hears`. The `Ready` condition says which one. |
| `has no sound on MIDI channel 10` | Select a sound of the synthesizer with a part on this channel. |
| `doesn't play in 3/4` | Press `]` for a pattern that fits, or `R` for another meter. |
| `has no pattern in 2/4` | Press `R` until the meter is one that it can play. |
| The row has no words, and you hear nothing | Look for `mute` in the row and on the mixer, and turn up the synthesizer. |

If a key has no effect, the screen's log says that the API server refused it. Look for
the `Role`, and for what the operator's log says about it:

```sh
kubectl -n music get role practice-clock-keys -o yaml
kubectl -n music logs deployment/practice-screen -c control
```

To turn all of this off, delete the `Sequencer`s, and take `clock` out of the `Recorder`.
The rows and the keys go away.
