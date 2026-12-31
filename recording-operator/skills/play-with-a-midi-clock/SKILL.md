---
name: play-with-a-midi-clock
description: "Start a MIDI clock that has the speed of the mixer, so that drum machines and sequencers play in time with what a studio records, with spec.clock of a Recorder and kubectl. Covers the MidiClock, the playback of the Studio, starting, changing the tempo and the meter, stopping at the end of the bar or at once, a chord loop that the sequencers follow, what status.clock says, and the tempo, the bars, and the notes of a recorded jam. Use when somebody wants drums or a sequencer to play along in a studio, when a clock and a recording drift apart, when somebody needs the tempo or the drum notes of a session, when a bass should follow chords that go around, or when ClockReady is False."
---

This skill is the guide at https://liken.sh/recording/docs/guides/play-with-a-midi-clock/, emitted for agents. Before the first command that reaches a cluster, run `kubectl config current-context` and confirm that it names the cluster the person means. A `liken` command that takes a deployment directory reaches that directory's cluster, whatever the context is.

# Play with a MIDI clock

When you finish this guide, you can start a beat in the studio with one command, and
drum machines and sequencers play to it.

Every audio interface has a clock of its own, and no two run at exactly the same speed.
A beat that counts the time of a computer slowly moves away from the tracks that the
mixer records. This one counts the samples of the mixer, so it stays with them for the
whole evening.

If you don't know MIDI: a MIDI clock is a stream of short messages, 24 for each quarter
note. It has no notes and no sound. An instrument that follows it plays its own pattern
at that tempo.

You need:

- a [`Recorder`](https://liken.sh/recording/docs/guides/start-and-stop-with-a-keyboard/). For the clock, it needs
  no screen;
- [`midi-operator`](https://liken.sh/midi/docs/guides/install/), with a version that has
  the kind `MidiClock`, on the machine of the mixer;
- at least two cards of virtual MIDI cables on that machine. The clock and the sequencers
  take theirs from the second `snd_virmidi` card on, because the first one is for
  recordings. A card has 4 cables. The clock takes one, and each `Sequencer` one, and one
  more for each entry of its `hears`. While a session saves the notes of the sequencers, or a
  screen shows them with
  [`live.notes`](https://liken.sh/recording/docs/guides/start-and-stop-with-a-keyboard/#show-what-somebody-plays),
  each `Sequencer` takes one more. So a click, drums, and a bass that hears a keyboard
  need 8, which is three cards with the first one. The number of cards is the module parameter `snd_virmidi.enable`, and
  [Load the MIDI modules](https://liken.sh/midi/docs/guides/install/#load-the-midi-modules)
  sets it. **A change of it restarts the machine,** so look before the evening starts;
- a mixer with USB playback, and `audio-operator` with a `DeviceClass` for playback, which
  [its install guide](https://liken.sh/audio/docs/guides/install/) calls `audio-sink`.

## 1. Name the playback

The clock takes its speed from the USB playback of the mixer. Add an entry to
[`playback`](https://liken.sh/studio/docs/guides/describe-the-wiring/#name-the-channels-that-a-computer-plays-on)
of the `Studio`, unless you have one already for
[a song](https://liken.sh/recording/docs/guides/play-along/) or [its layers](https://liken.sh/recording/docs/guides/record-a-song-in-layers/).
All three can share it. The clock plays no sound there. Then wait until the `Studio` has
found it:

```sh
kubectl -n music wait studio/practice-room --for=condition=PlaybackReady --timeout=1m
```

## 2. Declare the clock

```yaml
apiVersion: midi.liken.sh/v1alpha1
kind: MidiClock
metadata:
  name: band
spec: {}
```

Leave out `spec.internal`. With it, `midi-operator` can send the clock itself, and only one
program at a time can.

The clock has to be on the machine of the mixer. If several machines have MIDI, set
`spec.nodeName`.

## 3. Add it to the `Recorder`

```yaml
apiVersion: recording.liken.sh/v1alpha1
kind: Recorder
metadata:
  name: practice
  namespace: music
spec:
  studio: practice-room
  outbox: { claimName: recording-outbox }
  archive: { claimName: recordings }
  clock:
    name: band
    playback: computer
```

The operator runs one more pod, `practice-conductor`, which waits for a start. Check that
it's ready:

```sh
kubectl -n music wait recorder/practice --for=condition=ClockReady --timeout=2m
```

If it isn't, the condition's message says why, and
[Troubleshoot a session](https://liken.sh/recording/docs/guides/troubleshoot/#the-midi-clock-doesnt-start) has each
reason.

## 4. Start it

Set `startAt` to the present time:

```sh
kubectl -n music patch recorder practice --type merge \
  --field-manager=recording-operator-keys \
  -p '{"spec":{"clock":{"startAt":"'$(date -u +%Y-%m-%dT%H:%M:%SZ)'","beatsPerMinute":96}}}'
```

The clock counts one bar first. A drum machine that follows it begins with the next one.
Without a tempo and a meter, the clock plays 100 beats per minute in 4/4.

Leave `startAt` and the tempo out of the manifest that you apply. The field manager keeps
them apart from it, so that applying the manifest again doesn't stop the clock.

A `startAt` works once, and only within 10 seconds of the present. So a machine that
restarts in the night doesn't start the drums. While the clock runs, another `startAt`
changes nothing.

## 5. Change the tempo or the meter

```sh
kubectl -n music patch recorder practice --type merge \
  --field-manager=recording-operator-keys \
  -p '{"spec":{"clock":{"beatsPerMinute":180,"beats":6,"unit":8}}}'
```

A new tempo counts from the next beat, and a new meter from the next bar.
`beatsPerMinute` counts the beats of the meter. In 6/8 these are eighths, so 180 there is
as fast as 90 quarter notes per minute.

## 6. Stop it

Take `startAt` away. The clock plays its bar to the end:

```sh
kubectl -n music patch recorder practice --type merge \
  --field-manager=recording-operator-keys \
  -p '{"spec":{"clock":{"startAt":null}}}'
```

To stop at once, set `stopImmediately` too. Set it to `false` again before you want the
next stop to wait for the end of the bar:

```sh
kubectl -n music patch recorder practice --type merge \
  --field-manager=recording-operator-keys \
  -p '{"spec":{"clock":{"startAt":null,"stopImmediately":true}}}'
```

## Give the clock a chord loop

The clock can say chords to the sequencers, so that a bass plays the changes of a song while
both of your hands are busy. On [the
screen](https://liken.sh/recording/docs/guides/play-with-drums/#give-the-band-your-chords), somebody plays the chords
once on a MIDI keyboard, or types them. Here is how `kubectl` does it. Write one text for each
bar:

```sh
kubectl -n music patch recorder practice --type merge \
  --field-manager=recording-operator-keys \
  -p '{"spec":{"clock":{"loop":{"bars":["Am","F","C G",""]}}}}'
```

The four bars go around for as long as the clock runs, from its bar 1 on. `C G` is two chords
in one bar, and the second one begins in the middle, on beat 3 of 4. In the empty bar, the
chord before goes on, so here G plays for a bar and a half.

- **Write chords as on a lead sheet:** a letter from A to G, with `#` or `b`, then the kind of
  chord, and after a slash the lowest note. `Am`, `F#m7`, `Bbmaj7`, `Dsus4`, `Bm7b5`, and
  `C/E` all work. A loop has at most 32 bars.
- **`A` is A major.** If the chord has no third, write `A5`, so that no sequencer plays a
  major third to a minor song.
- **A 9, an 11, or a 13 is played as its seventh chord.** The message to the sequencers has the
  root, the lowest note, the third, the fifth, and the seventh.
- **You can change it while the clock runs.** The loop keeps its place, and the new chords count
  from the next beat or earlier.
- **It goes on when the operator or the API server is gone,** because the program that sends the
  clock has the whole loop. The next start has it too.

When you write more or fewer bars while the clock runs, the loop still counts from bar 1, so
its place can jump. `begins` says which bar is its first one. For a loop that begins in bar 9
of this start:

```sh
at=$(kubectl -n music get recorder practice -o jsonpath='{.spec.clock.startAt}')
kubectl -n music patch recorder practice --type merge \
  --field-manager=recording-operator-keys \
  -p '{"spec":{"clock":{"loop":{"bars":["Dm","G","C"],"begins":{"startAt":"'$at'","bar":9}}}}}'
```

Leave `loop` out of a manifest that Flux or another program applies again and again, because the
keys of the screen write it.

Set `off` to `true` to play without the loop for a while, and to `false` to have it back. To
delete it, set `loop` to `null`. A sequencer that doesn't know the message plays as before.
[Follow a chord loop](https://liken.sh/midi/docs/guides/follow-a-chord-loop/) says how to write
one that does.

## Record a jam

Start a session as always, with the space bar of
[the screen](https://liken.sh/recording/docs/guides/start-and-stop-with-a-keyboard/), before or after you start the
clock. The session then has `spec.clock`, and its files know the tempo and the bars. If you
[write the `Recording` yourself](https://liken.sh/recording/docs/guides/record-a-session/), add the name of the
`Recorder`:

```yaml
spec:
  clock: { recorder: practice }
```

`status.tempo` says where the clock was in the files, and `session.yaml` in the archive has
the same list:

```sh
kubectl -n music get recording practice-2026-12-29-151502 -o jsonpath='{.status.tempo}{"\n"}'
```

```json
[{"bar":14,"beat":1,"beats":4,"beatsPerMinute":96,"frame":75120,"startAt":"2026-12-29T20:14:07Z","unit":4}]
```

`frame` counts the samples of the files. Here, the first bar that begins in the files begins
after 75,120 of them, which is 1.565 seconds at 48 kHz. To see the bars in an audio
workstation, set its tempo to 96 and move the tracks so that this place is on a bar line.
The MIDI files say 120 beats per minute, only to give their notes the right time. If your
workstation keeps notes on their beats when the tempo changes, it moves them away from the
sound. So import them at 120, and lock the notes to the time before you set 96.

- **With `spec.layers`, the session opens as a song with bars.** Choose it in
  [the list of songs](https://liken.sh/recording/docs/guides/record-a-song-in-layers/#open-an-old-session-as-a-song).
- **A new tempo, a new meter, and a new start each add an entry.** Such a session opens as
  a song without bars. A start that you stopped before the first sound of the session
  doesn't count, so a false start costs nothing.
- **When the mixer is silent for a moment, the bars can move** by some milliseconds in the
  files, because the sound of that moment is missing. An entry with the same tempo then says
  where they go on. The operator finds the places also when it didn't run at the time, for up to
  4 hours back. When you open the session as a song, each layer is silent there for the
  time that is missing, and the rest of it is on the bars and the click again. It is still
  one take. The [`breaks`](https://liken.sh/recording/docs/reference/songs/#spectakes--breaks) of the take say where.
  An older song that you saved without them stays as it is.
- **When you stop the clock, the bars end there.** `endFrame` says where. The lines and the
  click of a song go on until its end. So if you can still be heard a minute later, the click
  is muted when the session opens as a song, and `M` on the click turns it on.
- **The bars of the song are where you hear the drums.** A drum often sounds 10 to 20
  milliseconds after its note, because the messages, the synthesizer, and the mixer each take
  some time. When you open the session, the player measures that from the notes of the
  sequencers and their sound in the tracks, and moves the bars and the click by it. It needs
  about 15 seconds or more of a sequencer that is clear in a track. Without that, the click comes
  just before each drum, and `C` mutes it. If your archive is very slow, the player can run out
  of time, and it tries again when you open the session the next time. `status.tempo` and
  `session.yaml` always have the beats of the clock itself, from before the delay.
- **The clock can't harm a session.** If it doesn't answer, `status.tempo` is missing or
  shorter, and the tracks are complete. It is also missing when nobody can tell any more
  where the tempo changed, because wrong bars would be worse.

### The notes of the sequencers

A [`Sequencer`](https://liken.sh/midi/docs/guides/run-a-sequencer/) plays a synthesizer, so its sound is in the
tracks of that synthesizer. The session also saves the notes of each `Sequencer` that
follows the clock, so you can change the sound of the drums later, or fix one note. A second
pod does that. It starts after the first sample of the session, so the notes begin a few
seconds after the tracks:

```sh
kubectl -n music get recording practice-2026-12-29-151502 -o jsonpath='{.status.conditions[?(@.type=="PodsCaptured")].message}{"\n"}'
```

```
The recorder in the pod practice-2026-12-29-151502-pods saves the notes of click, drums
```

In the archive they are in the directory `pods` of the session, in one MIDI file for each
`Sequencer`:

```
practice-room/2026-12-29-1515/
  pods/
    click.mid
    drums.mid
    session.yaml
```

Import them at the start of the tracks, as
[the notes of a keyboard](https://liken.sh/recording/docs/guides/record-a-session/). They are at the time at which the
`Sequencer` played them, so their sound in the tracks is often 10 to 20 milliseconds later.

- **The session saves the sequencers that are there when its second pod starts.** One that you
  create later is in the next session.
- **On a full machine, the second pod waits.** Its priority is the conductor's, so it never
  takes the place of the clock or of a session.
- **A session that begins with a take of a song has no clock.** The take follows the click of
  the song. So it has no `status.tempo`, and no notes of the sequencers.
- **A muted `Sequencer` is saved too.** Its notes are in the file, although nobody heard them.
- **A fault there costs only these notes.** `PodsCaptured` says what happened, and
  [Troubleshoot a session](https://liken.sh/recording/docs/guides/troubleshoot/#the-notes-of-a-sequencer-arent-saved)
  has each reason.

## See what it does

```sh
kubectl -n music get recorder practice -o jsonpath='{.status.clock}{"\n"}'
```

```json
{"beats":4,"beatsPerMinute":96,"running":true,"startAt":"2026-12-29T20:14:07Z","unit":4}
```

When a start did nothing, or the clock ended by itself, `reason` and `message` say why.
A new pod of the conductor doesn't repeat a start: when the pod ends while the clock runs,
the clock stops with the reason `ConductorRestarted`.

- **A session doesn't touch the clock.** It runs on when a session starts or ends, and a
  session starts and records as well without it.
- **A short break in the sound of the mixer doesn't stop it.** The beat goes on, and
  no beat is lost or doubled. When the mixer is gone for more than half a second,
  the clock stops, and doesn't start again by itself.
- **A program that joins late finds the bar.** The clock repeats its meter and the number
  of the bar in each bar. A drum machine doesn't read those, so it waits for the next
  start.

To turn all of this off, take `clock` out of the manifest. The pod goes away.
