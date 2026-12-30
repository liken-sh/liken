---
name: play-with-drums
description: "Play an instrument with drums and a click that the cluster plays on a synthesizer, and start, stop, and change them from the keyboard and the screen of a studio: from an empty namespace to the first beat, with a MidiClock, spec.clock of a Recorder, and two Sequencers. Covers the keys, what the screen shows, recording while the drums play, and what to do when the clock doesn't start or a Sequencer doesn't play. Use when somebody wants drums or a metronome to practice or record with."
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
| `−` `=` | Makes the beat slower or faster by 1 beat a minute, or by 10 with `shift`. It goes from 40 to 240, and in 6/8 to 480. |
| `B` | Tap the tempo: press it on each beat, at least twice. |
| `R` | Goes to the next meter: 4/4, 3/4, 6/8, 2/4. The speed of the music stays the same. |
| `↑` `↓` | Selects another row. |
| `M`, or the digit of a row | Mutes that row, or ends its mute. |
| `/` | Shows all keys. |

With [`spec.pads`](https://liken.sh/recording/docs/guides/start-and-stop-with-a-keyboard/#hit-a-pad-in-place-of-a-key),
the pads of a MIDI keyboard do this too, and the screen names them beside the keys. The usual
ones have `J`, `B`, and `]`. After a hit
of the pad for `J`, wait 0.7 seconds before you hit it again.

**With several `Sequencer`s that have patterns,** such as drums and a bass, `[` and `]`
change the one that you changed last. Before you changed one, they change the one on MIDI
channel 10, where drums usually are, or the first one if none is there. Every other one that plays a
pattern of the same name goes along, if it has the new pattern too. To change only one,
select its row first.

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
  are there, its channel is free for you: the part has a row of its own, with your notes.
- **A pattern between two rows** is the one that both play.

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
