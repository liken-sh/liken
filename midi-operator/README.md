# midi-operator

`midi-operator` connects the MIDI instruments that are plugged into
your `liken` machines. Plug a USB keyboard and a synthesizer into one
machine, declare one object, and the keyboard plays the synthesizer.
A pod can also claim a port, to record it or to play it.

The notes stay in the kernel, in the ALSA sequencer. The operator
makes and removes its connections, so no note passes through it, and a
restart leaves the music playing. A pod that claims a port gets a
private virtual cable to it. The operator removes any connection in
the router that no object asks for.

It needs `snd_seq_midi` and `snd_virmidi` in a machine's
`spec.modules`, and it works without the other operators. It
[claims](https://liken.sh/docs/concepts/claiming-hardware/) the MIDI
router and the virtual cable cards on each machine. It resets each
cable to plain MIDI bytes before giving it to a new claim. It is also the DRA driver `midi.liken.sh`, which
publishes a device for each port.

## The kinds

All but the `Sequencer` are cluster-scoped, like the hardware.

- A `MidiPort` is one direction of one port of an instrument or a MIDI
  interface. The operator creates it and you only read it.
- A `MidiConnection` says that one port feeds another. Each end is a
  CEL selector, so it survives a move to another USB port. The
  condition `Connected` says whether the connection is made.
- A [`Synthesizer`](https://liken.sh/midi/docs/guides/connect-a-synthesizer/)
  reports the sound a Roland JV-2080 plays on each channel. You can
  also select a patch or a Performance.
- A [`MidiClock`](https://liken.sh/midi/docs/guides/share-a-beat/) is a
  beat on one machine. One pod sends it, and other pods and drum machines
  follow it.
- A [`Sequencer`](https://liken.sh/midi/docs/guides/run-a-sequencer/)
  runs a container that plays a synthesizer on a `MidiClock`, such as
  drums, a bass that follows your chords or a chord loop, or [any MIDI
  file](https://liken.sh/midi/docs/guides/play-a-midi-file/).

## A connection

```yaml
apiVersion: midi.liken.sh/v1alpha1
kind: MidiConnection
metadata:
  name: keys-to-synth
spec:
  from:
    selector: device.attributes["midi.liken.sh"].vendor == "09e8"
  to:
    selector: device.attributes["midi.liken.sh"].vendor == "1397"
```

The manual is at [liken.sh/midi](https://liken.sh/midi/), and
[`plans/00-design.md`](plans/00-design.md) is the design.

MIT. See [LICENSE](LICENSE).
