---
name: describe-the-wiring
description: "Write a Studio that names what is plugged into each channel of one or more audio interfaces, group the channels, join a synthesizer's MIDI ports to the channels of its sound, find which channel a cable uses, name the USB channels of a mixer that a computer plays on, name the channels of a backing track such as a song from a phone, and read the WiringValid, Ready, InstrumentsReady, PlaybackReady, and BackingTracksReady conditions. Use when setting up a studio for recording, when the notes of a keyboard belong with a recording, when people play along to a song or record one in layers, when nobody hears what a program plays into the mixer, when a cable moved, when a Studio shows NoSink, SeveralSinks, NoMatch, SeveralMatches, SelectorError, SourcesOnSeveralNodes, or MidiPortNotFound, or before recording from two interfaces at once."
---

This skill is the guide at https://liken.sh/studio/docs/guides/describe-the-wiring/, emitted for agents. Before the first command that reaches a cluster, run `kubectl config current-context` and confirm that it names the cluster the person means. A `liken` command that takes a deployment directory reaches that directory's cluster, whatever the context is.

# Describe the wiring

A `Studio` says what is plugged into each channel of your audio
interfaces. When you finish this guide, a program that uses the studio
can ask for `kick` or `drums` and get the right channels.

You need the operator [installed](https://liken.sh/studio/docs/guides/install/), and your
interface plugged into a machine of your cluster. If the interface is a
mixer that the operator supports, [connect the
mixer](https://liken.sh/studio/docs/guides/connect-a-mixer/) first.

## 1. Find which channel each cable uses

A channel number counts from 1 in the order of the interface's capture
stream. For most interfaces, that is the number printed beside the
input.

On a mixer, the USB routing decides it, and anyone can change that
routing. Read it from the `Mixer`:

```sh
kubectl get mixer rack -o jsonpath='{range .status.behringer.usb[*]}{.channel}{"\t"}{.signal}{"\t"}{.tap}{"\n"}{end}'
```

A line such as `3	Ch11	PREEQ` means that input 11 of the mixer is on
channel 3. Use the 3 in your `Studio`.

The operator can't check that an interface has as many channels as you
name. `audio-operator` learns the number of channels only while
something captures from the interface. So make a short recording of
every channel before you rely on the numbers: play one instrument at a
time, and check which track has the sound.

## 2. Write the `Studio`

Name only the channels that have something plugged in:

```yaml
apiVersion: studio.liken.sh/v1alpha1
kind: Studio
metadata:
  name: practice-room
  namespace: music
spec:
  sources:
    - mixer: rack
      channels:
        - { number: 1, name: kick }
        - { number: 2, name: snare }
        - { number: 3, name: overhead-left }
        - { number: 4, name: overhead-right }
        - { number: 11, name: vocal }
  groups:
    - { name: overheads, members: [overhead-left, overhead-right] }
    - { name: drums, members: [kick, snare, overheads] }
```

A name has lowercase letters, digits, and hyphens. Channels and groups
share one set of names, so `drums` can't be both. A group can contain
other groups. Put the `Studio` in the namespace of the workloads that
use it.

For an interface that isn't a `Mixer`, give the entry a `name` of its
own, and select the interface with a `DeviceClass` and a CEL selector:

```yaml
apiVersion: studio.liken.sh/v1alpha1
kind: Studio
metadata:
  name: writing-room
  namespace: music
spec:
  sources:
    - name: desk
      source:
        class: audio-source
        selector: |
          device.attributes["audio.liken.sh"].?vendor.orValue("") == "1234" &&
          device.attributes["audio.liken.sh"].?product.orValue("") == "0002"
      channels:
        - { number: 1, name: guitar }
        - { number: 2, name: voice }
```

[Connect a mixer](https://liken.sh/studio/docs/guides/connect-a-mixer/#1-find-the-usb-interface)
shows how to find the vendor and product of your interface.

## 3. Check the result

```sh
kubectl -n music get studios
kubectl -n music get studio practice-room -o yaml
```

`Wiring` and `Ready` are both `True` when a program can use the studio.
`status.groups` lists the channels of each group. `status.sources`
gives the `Source` and the node of each interface, and shows the
mixer's name for each channel beside yours:

```yaml
status:
  groups:
    - name: drums
      channels: [kick, snare, overhead-left, overhead-right]
  sources:
    - name: rack
      class: audio-source
      node: node-1
      channels:
        - number: 1
          name: kick
          signal: Ch01
          mixerName: Kick In
          tap: PREEQ
```

If your name and `mixerName` don't agree, someone moved a cable or
changed the routing. The operator doesn't compare the two, because
people write names in their own way.

## Add an instrument that plays over MIDI

The notes of a synthesizer reach your cluster over MIDI, and its sound
arrives on channels of your interface. `instruments` joins the two, so
that a program can put the notes beside the sound. Leave it out if you
record only audio.

You need [`midi-operator`](https://liken.sh/midi/docs/guides/install/),
which publishes each MIDI port as a `MidiPort`, and the class
[`midi-port`](https://liken.sh/midi/docs/guides/claim-a-port/#create-the-device-class).
Find the vendor and product of your keyboard with
`kubectl get midiports -o wide`, and use them in the selector:

```yaml
apiVersion: studio.liken.sh/v1alpha1
kind: Studio
metadata:
  name: practice-room
  namespace: music
spec:
  sources:
    - mixer: rack
      channels:
        - { number: 1, name: kick }
        - { number: 7, name: synth-left }
        - { number: 8, name: synth-right }
  instruments:
    - name: synth
      port:
        selector: device.attributes["midi.liken.sh"].vendor == "1397"
      playedFrom:
        - name: keys
          selector: device.attributes["midi.liken.sh"].vendor == "09e8"
      returns: [synth-left, synth-right]
```

- **`port`** is the port that plays the instrument. If `midi-operator`
  has a `Synthesizer` for your instrument, write its name in
  `synthesizer` instead, and leave `port` out.
- **`playedFrom`** has the keyboards and other ports whose notes play it.
- **`returns`** has the channels and groups that carry its sound.

A selector must match exactly one port in the direction that the field
needs. So you don't have to write the direction, although most keyboards
have a port in each. If you use another class, put it in `class` beside
the selector.

The operator connects nothing. To hear the keyboard, declare a
[`MidiConnection`](https://liken.sh/midi/docs/guides/connect-instruments/).

Check what the operator found:

```sh
kubectl -n music get studio practice-room -o jsonpath='{.status.instruments}'
```

```yaml
status:
  instruments:
    - name: synth
      ports:
        - name: keys
          role: PlayedFrom
          midiPort: node-1-usb-09e8-0049-3-9-port-1-source
          node: node-1
          connected: true
        - name: in
          role: In
          midiPort: node-1-usb-1397-00d4-0123-port-1-destination
          node: node-1
      returns:
        - { channel: synth-left, source: rack, number: 7 }
        - { channel: synth-right, source: rack, number: 8 }
```

`connected` says whether a `MidiConnection` carries the notes of the
keyboard to the instrument. Each port also has a `class` and a
`selector`. A program that records the notes puts these two into its own
`ResourceClaim`. The selector is yours with the direction added.

## Name the channels that a computer plays on

If your interface is a mixer with USB, a program can also play into it.
For example,
[`recording-operator`](https://liken.sh/recording/docs/guides/record-a-song-in-layers/)
plays the earlier layers of a song there while somebody records the next
one. `playback` names the USB channels for that. The
[tuner](https://liken.sh/recording/docs/guides/start-and-stop-with-a-keyboard/#show-the-pitch) and
the [chord finder](https://liken.sh/recording/docs/guides/show-the-chords/) of a `Recorder` play
nothing, and need an entry too, on the machine with the interface that they listen to:

```yaml
apiVersion: studio.liken.sh/v1alpha1
kind: Studio
metadata:
  name: practice-room
  namespace: music
spec:
  sources:
    - mixer: rack
      channels:
        - { number: 1, name: kick }
        - { number: 17, name: phone-left }
        - { number: 18, name: phone-right }
  playback:
    - name: computer
      mixer: rack
      channels: [15, 16]
```

- **`name`** is yours to choose. Name the entry after the machine that
  plays, because the screen of a `Recorder` uses the name in its messages,
  as in `You can't hear the song because computer is muted at the mixer`.
- **`mixer`** is the name of a `Mixer`.
- **`channels`** has the numbers of one or two USB channels, with the left
  one first. Choose numbers that nothing is plugged into. They are numbers
  and not names, because the computer sends them to the mixer.

Several programs can play on one entry, so most studios need only one.

An entry needs the class `audio-sink`, which
[`audio-operator`'s install guide](https://liken.sh/audio/docs/guides/install/)
creates. If you use another class, put it in `class`. The operator finds
the `Sink` on the same card as the `Mixer`'s `Source`:

```sh
kubectl -n music get studio practice-room -o jsonpath='{.status.playback}'
```

```yaml
status:
  playback:
    - name: computer
      sink: node-1-usb-1397-00d4-0123-usb-audio-playback
      node: node-1
      class: audio-sink
      selector: device.attributes["audio.liken.sh"].?sink.orValue("") == "node-1-usb-1397-00d4-0123-usb-audio-playback"
      channels: [15, 16]
```

A program that plays into the mixer puts `class` and `selector` into its
own `ResourceClaim`. An entry without a `selector` can't be claimed now,
and [`PlaybackReady`](#when-the-playback-isnt-ready) says why. The other
entries still work.

### Set the mixer

The operator can't switch an input to USB, so you do that yourself. Each
input of an X Air mixer takes its sound either from its jack or from a USB
channel. In X AIR Edit, select input 15, and on its **Channel** tab click
**USB**. Do the same for input 16. An input takes the USB channel of its
own number, unless someone changed it. Then turn the faders of both up,
and check that they aren't muted.

The message of `PlaybackReady` names a channel that nobody hears, because
no input of the mixer takes it or because the mixer mutes the input that
does. The condition stays `True`, because you may want either.

## Add a backing track

A backing track is a song that people play along to, from a phone, a
computer, or a tab player. It arrives on one or two channels of your
interface. When you name those channels in `backingTracks`, a program
knows that they carry a song and not somebody who plays. For example, a
tuner leaves them out.

```yaml
  playback:
    - name: computer
      mixer: rack
      channels: [15, 16]
  backingTracks:
    - name: phone
      channels: [phone-left, phone-right]
      playback: computer
```

- **`channels`** has one or two channels of the studio by name, with the
  left one first. A group isn't allowed.
- **`playback`** is optional. It names the entry of `playback` on which a
  program can play the song back after it has changed it, for example
  [without the guitar](https://liken.sh/recording/docs/guides/play-along/).
  The entry has to be on the `Mixer` that has the track's channels, because
  a program takes the song from the interface that it sends it back to.

The status has the number and the source of each channel:

```yaml
status:
  backingTracks:
    - name: phone
      channels:
        - { channel: phone-left, source: rack, number: 17 }
        - { channel: phone-right, source: rack, number: 18 }
```

Whoever plays along hears the song either from the phone itself or from
the program, some seconds later. The mute of the track's own channels
chooses between the two: open for the phone, and muted for the program.
With `recording-operator`, one key changes it.

So the USB tap of these channels has to be before the mute. Otherwise the
program gets silence while they are muted. The message of
`BackingTracksReady` warns you about such a tap, and the condition stays
`True`. [Check the tap
points](https://liken.sh/studio/docs/guides/connect-a-mixer/#5-check-the-tap-points-before-you-record).

## Two interfaces at once

A `Studio` can have several interfaces, and all of them must be on the
same node, because one pod has to reach them.

Each interface has its own clock. Two interfaces that are both set to
48 kHz run at slightly different speeds, so two recordings that start
together drift apart, and the longer you record, the more you notice.
PipeWire can resample one interface to follow the other. If you need
the channels to stay exactly together, connect the interfaces with
word clock or ADAT, and set one of them to follow the other. The
operator reports the interfaces, and it doesn't synchronize them.

## When the studio isn't ready

The message of each condition says which entry is at fault:

```sh
kubectl -n music describe studio practice-room
```

When `WiringValid` is `False`, fix the names in the spec:

| Reason | Meaning |
| --- | --- |
| `RepeatedName` | Two channels, two groups, or a channel and a group have the same name. |
| `RepeatedNumber` | Two channels of one entry have the same number. |
| `RepeatedSource` | Two entries of `spec.sources` have the same name. |
| `UnknownMember` | A group names something that is neither a channel nor a group. |
| `GroupCycle` | A group contains itself, usually through another group. The message shows the path. |

When `Ready` is `False` or `Unknown`, the reason is one of these. A
`Mixer` uses the same reasons for its `spec.source`:

| Reason | Meaning |
| --- | --- |
| `WiringInvalid` | `WiringValid` is `False`. |
| `MixerNotFound` | No `Mixer` has the name in `mixer`. |
| `SourceKindMissing` | The cluster doesn't have `audio-operator`. [Install it](https://liken.sh/audio/docs/guides/install/). |
| `DeviceClassNotFound` | No `DeviceClass` has the name in `class`. |
| `SelectorError` | An expression doesn't compile, fails on a device, or costs more to evaluate than the API server allows in a `ResourceClaim`. Nothing can claim a device with it. Guard each attribute that some devices don't have, as in `.?vendor.orValue("")`. |
| `NoMatch` | No device matches. Check that the interface is plugged in and turned on, and compare the selector with its attributes. |
| `SeveralMatches` | More than one device matches, and the message lists them. The scheduler would take any of them, so make the selector more specific. |
| `NotASource` | The device that matches isn't a capture device. Add `.?source.hasValue()` to the selector. |
| `SourceNotFound` | The device names a `Source` that doesn't exist. Check that `audio-operator` runs. |
| `SourceNotReady` | The `Source` isn't ready, and the message says why. |
| `SourceRepeated` | Two entries of `spec.sources` select the same interface, and the message names both. Put all of its channels in one entry. |
| `SourcesOnSeveralNodes` | The interfaces are plugged into different machines. |
| `PoolIncomplete` | `audio-operator`, or the driver of the device that matches, is still publishing its devices, so the operator can't tell yet whether the selector matches one device. The status is `Unknown`. If it stays that way, check the driver that the message names. |

## When the instruments aren't ready

A `Studio` with instruments has a third condition, `InstrumentsReady`. It
has no effect on `Ready`, so you can still record the audio while a
keyboard is unplugged. Its message says which instrument and which port
is at fault. It uses the reasons above for a selector, and these:

| Reason | Meaning |
| --- | --- |
| `NoMatch` | No port matches. Check that the instrument is plugged in and turned on. |
| `MidiPortKindMissing` | The cluster doesn't have `midi-operator`. [Install it](https://liken.sh/midi/docs/guides/install/). The operator notices within about 5 minutes. |
| `MidiKindsUnread` | The operator hasn't read the kinds of `midi-operator` yet, so it can't tell whether the ports are there. The status is `Unknown`, and `status.instruments` keeps the ports that it found last. This lasts a moment after the operator starts. If it stays that way, check that the `ClusterRole` `studio-operator` lets it list and watch the kinds that the message names, and read the operator's log. |
| `MidiPortNotFound` | The port has no `MidiPort`, or a jack of the `Synthesizer` has none. The message names the jack, `MIDI IN` or `MIDI OUT`, and the other one stays in `status.instruments`. Check its cable, and then the `PortsFound` condition of the `Synthesizer`. A `Synthesizer` without `midiOut` needs no `MIDI OUT`. |
| `SynthesizerKindMissing` | Your version of `midi-operator` has no `Synthesizer` kind. Upgrade it, or use `port`. |
| `SynthesizerNotFound` | No `Synthesizer` has the name in `synthesizer`. |
| `SynthesizerPortsUnknown` | `midi-operator` hasn't looked for the ports of the `Synthesizer` since you created or changed it. Check that `midi-operator` runs. |
| `ReturnNotFound` | `returns` has a name that is neither a channel nor a group. |
| `PortsOnSeveralNodes` | The ports and the audio interface are plugged into different machines, and one pod can't reach them all. |

When the condition is `True` and you hear nothing, read its message. It
names each keyboard that no `MidiConnection` joins to its instrument.

## When the playback isn't ready

A `Studio` with `playback` has another condition, `PlaybackReady`. It has
no effect on `Ready`, so a missing playback device doesn't stop a
recording. Its message says which entry is at fault. It uses the reasons
above for a `Mixer`'s `Source` and for a selector, and these:

| Reason | Meaning |
| --- | --- |
| `MixerNotFound` | No `Mixer` has the name in `mixer`. |
| `NoSink` | The card of the `Mixer`'s `Source` has no playback device. Check that the interface has USB playback, and that `audio-operator` publishes it. |
| `SeveralSinks` | The card has more than one `Sink`, and the message lists them. |
| `SinkNotReady` | The `Sink` is there, but its device has a taint, so a claim for it would wait. The message names the taint. |
| `NoMatch` | The class in `class` doesn't select the `Sink`. |
| `PoolIncomplete` | `audio-operator` is still publishing its devices. The status is `Unknown`. |
| `DeviceClassNotFound` | No `DeviceClass` has the name in `class`, or `audio-sink` when you leave it out. |

When the condition is `True` and nobody hears the computer, read its
message. It names each channel that the mixer mutes or that no input
takes.

## When the backing tracks aren't ready

A `Studio` with backing tracks has the condition `BackingTracksReady`. It
has no effect on `Ready` either:

| Reason | Meaning |
| --- | --- |
| `ChannelNotFound` | `channels` has a name that isn't a channel of the studio. A group isn't one. |
| `ChannelsNotOnPlaybackMixer` | A channel of the track is on another interface than the `Mixer` of its `playback`. |

## When the mix changes a recording

The message of `Ready` can end with a warning such as `a mute or the
fader changes vocal`. The mixer then takes the signal for USB after its
mute or its fader, so what somebody does at the mixer is in your
recording. The studio is still ready, because you may want that. To
record what the microphone hears, [move the tap
point](https://liken.sh/studio/docs/guides/connect-a-mixer/#5-check-the-tap-points-before-you-record).

## When the mixer is off

A mixer that is off or has no network has no effect on the `Studio`.
The audio arrives over USB, so look at the `Mixer` for that.
