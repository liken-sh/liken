# 01, Instruments, and what the mixer knows

Proposed and built on 2026-12-25. On that day a real XR18 answered the
requests for gain, phantom power, the USB routing, and mute. It sent the
meters about 20 times a second, and the positions of the inputs in the bank
are their channel numbers. We haven't yet run the operator with an
instrument on a cluster.

A synthesizer's sound arrives on two channels of a mixer, and its notes
arrive somewhere else. A `Studio` knows the two channels only by name, so
no program can put the notes beside the sound. The mixer also reports
settings that change a recording, such as a mute, and we discard them.

## Instruments

```yaml
spec:
  instruments:
    - name: synth
      synthesizer: jv-2080
      playedFrom:
        - name: keys
          selector: device.attributes["midi.liken.sh"].vendor == "09e8"
      returns: [synth-left, synth-right]
```

- **`synthesizer`** names a `Synthesizer` of
  [`midi-operator`](../../../midi-operator/README.md). An instrument without
  one has `port`, a selector for the `MidiPort` that plays it.
- **`playedFrom`** has the ports whose notes play it, with the selector
  that a claim uses.
- **`returns`** has channels or groups of the `Studio`, by name.

`status.instruments` gives, for each one, the `MidiPort` behind each
selector, its node, the class and selector for a consumer's claim, whether
a `MidiConnection` joins it to the instrument, and the source and number of
each return. The status doesn't have the synthesizer's parts, because they
change with each patch, and they're in the `Synthesizer`.

The condition `InstrumentsReady` is separate from `Ready`. An unplugged
keyboard must not stop a recording of the audio. A cluster without
`midi-operator` has no `MidiPort`, and the condition says what to install.

`studio-operator` creates no `MidiConnection`. A person who wants only
MIDI needs no `Studio`.

## The mixer's settings

`Mixer.status.inputs` gets the preamp's gain, phantom power, and the
channel's mute. The driver reads each one once, and then follows the
changes that the mixer sends to `/xremote`. A fader changes many times a
second while somebody moves it, so the status has it only when the USB tap
is after the fader, and only when it has rested for a second.

A `Studio` whose tap follows the mute or the fader gets a warning in the
message of `Ready`, because the mix then changes the recording.

## Levels

A mixer can send the levels of its inputs, without any sound. The Go
package `studio-operator/behringer` will export a function that subscribes
to one fixed bank of meters. Its request has an argument, and an argument
is how a person changes a setting on this mixer. So the function takes no
address and no text, and the encoder of the queries stays unable to write
an argument. `studio-operator` itself doesn't subscribe. A program that
shows the levels does, so no leader is between the mixer and a screen.

## What we set aside

- **The channel numbers in the instrument.** They would be stated twice.
- **The parts of a synthesizer in the `Studio`.** Two owners of one fact.
- **Levels in a status.** They change 20 times a second.

## How we'll prove it

The fake mixer sends each setting and a bank of meters, and still fails a
test on every other packet with an argument. `apiservertest` covers an
instrument with and without the MIDI kinds, a port that leaves, and two
matches. On a cluster with an XR18, change a mute and see it in the status.
