---
name: play-with-a-midi-clock
description: "Start a MIDI clock that has the speed of the mixer, so that drum machines and sequencers play in time with what a studio records, with spec.clock of a Recorder and kubectl. Covers the MidiClock, the playback of the Studio, starting, changing the tempo and the meter, stopping at the end of the bar or at once, and what status.clock says. Use when somebody wants drums or a sequencer to play along in a studio, when a clock and a recording drift apart, or when ClockReady is False."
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
  recordings. The number of cards is the module parameter `snd_virmidi.enable`, and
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

## See what it does

```sh
kubectl -n music get recorder practice -o jsonpath='{.status.clock}{"\n"}'
```

```json
{"beats":4,"beatsPerMinute":96,"running":true,"startAt":"2026-12-29T20:14:07Z","unit":4}
```

When a start did nothing, or the clock ended by itself, `reason` and `message` say why.

- **A session doesn't touch the clock.** It runs on when a session starts or ends, and a
  session starts and records as well without it.
- **A short break in the sound of the mixer doesn't stop it.** The beat goes on, and
  no beat is lost or doubled. When the mixer is gone for more than half a second,
  the clock stops, and doesn't start again by itself.
- **A program that joins late finds the bar.** The clock repeats its meter and the number
  of the bar in each bar. A drum machine doesn't read those, so it waits for the next
  start.

To turn all of this off, take `clock` out of the manifest. The pod goes away.
