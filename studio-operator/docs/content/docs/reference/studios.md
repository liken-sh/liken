---
title: Studio
weight: 10
toc: true
---

<!-- Generated from deploy/studios-crd.yaml by crdref. Do not edit. -->

# `Studio`

The wiring of a recording studio. It names the channels of your audio interfaces after what is plugged into them, so that a recorder can ask for `drums` instead of channel numbers. The guide [Describe the wiring](/docs/guides/describe-the-wiring/) shows how to write one.

## spec

The audio interfaces of the studio, the channels that have something plugged in, and names for sets of channels.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="spec--sources"></span>`sources` | [\[\]object](#specsources) | yes | The audio interfaces of the studio, in the order that you want their channels listed. Each entry has either a `mixer`, or a `name` and a `source` for an interface that isn't a `Mixer`. The studio is ready only when every interface is on the same node, because one pod must reach them all. |
| <span id="spec--groups"></span>`groups` | [\[\]object](#specgroups) | no | Names for sets of channels, so that a recorder can take `drums` instead of a list. |
| <span id="spec--instruments"></span>`instruments` | [\[\]object](#specinstruments) | no | The instruments that play notes over MIDI, so that a recorder can put the notes beside the sound. Leave it out if you record only audio. Without it, the studio has no `InstrumentsReady` condition. |
| <span id="spec--playback"></span>`playback` | [\[\]object](#specplayback) | no | The channels of an interface that carry what a computer plays, such as a song without its vocals, the layers of a recording, or a click. Each program names an entry, and several programs can play on one. The guide [Describe the wiring](/docs/guides/describe-the-wiring/#name-the-channels-that-a-computer-plays-on) shows how to set the mixer for it. Without it, the studio has no `PlaybackReady` condition. |
| <span id="spec--backingtracks"></span>`backingTracks` | [\[\]object](#specbackingtracks) | no | The songs that people play along to, such as the one from a phone, and the channels that each one arrives on. A recorder leaves these channels out of its tuner, and a program can send the song back on the channels of its `playback`. Without it, the studio has no `BackingTracksReady` condition. |

### spec.sources[]

The audio interfaces of the studio, in the order that you want their channels listed. Each entry has either a `mixer`, or a `name` and a `source` for an interface that isn't a `Mixer`. The studio is ready only when every interface is on the same node, because one pod must reach them all.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="specsources--mixer"></span>`mixer` | string | no | The name of a [`Mixer`](/docs/reference/mixers/). Its `spec.source` finds the interface, and its name is the name of this entry. |
| <span id="specsources--name"></span>`name` | string | no | Your name for an interface that isn't a `Mixer`, such as `desk`. `status.sources` uses it. Two entries can't have the same name. Pattern: `^[a-z0-9]([-a-z0-9]*[a-z0-9])?$`. |
| <span id="specsources--source"></span>`source` | [object](#specsourcessource) | no | How to find an interface that isn't a `Mixer`. The class and the selector mean what they mean in a `ResourceClaim`, and together they must match exactly one device. |
| <span id="specsources--channels"></span>`channels` | [\[\]object](#specsourceschannels) | yes | The channels that have something plugged in. Leave out the others. |

#### spec.sources[].source

How to find an interface that isn't a `Mixer`. The class and the selector mean what they mean in a `ResourceClaim`, and together they must match exactly one device.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="specsourcessource--class"></span>`class` | string | yes | The name of a `DeviceClass` for the capture devices of `audio-operator`, such as `audio-source`. The cluster's owner creates it. |
| <span id="specsourcessource--selector"></span>`selector` | string | yes | A CEL expression over the attributes of a device, as in a `ResourceClaim`. It must be true for exactly one device of the class. The scheduler fails an allocation when the expression fails on any device, so guard an attribute that some devices don't have, as in `device.attributes["audio.liken.sh"].?vendor.orValue("") == "1397"`. |

#### spec.sources[].channels[]

The channels that have something plugged in. Leave out the others.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="specsourceschannels--number"></span>`number` | integer | yes | The number of the channel, which counts from 1 in the order of the interface's capture stream. The operator can't check that the interface has this many channels. A program finds out when it opens the interface. |
| <span id="specsourceschannels--name"></span>`name` | string | yes | Your name for what is plugged in, such as `kick`. Every channel and group of the studio needs a name of its own, also across two interfaces. Pattern: `^[a-z0-9]([-a-z0-9]*[a-z0-9])?$`. |

### spec.groups[]

Names for sets of channels, so that a recorder can take `drums` instead of a list.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="specgroups--name"></span>`name` | string | yes | The name of the group, such as `drums`. Groups and channels share one set of names. Pattern: `^[a-z0-9]([-a-z0-9]*[a-z0-9])?$`. |
| <span id="specgroups--members"></span>`members` | []string | yes | The names of channels and of other groups. A group can't contain itself, also not through another group. The order doesn't matter, because a group always lists its channels in the order of `spec.sources`. |

### spec.instruments[]

The instruments that play notes over MIDI, so that a recorder can put the notes beside the sound. Leave it out if you record only audio. Without it, the studio has no `InstrumentsReady` condition.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="specinstruments--name"></span>`name` | string | yes | Your name for the instrument, such as `synth`. Pattern: `^[a-z0-9]([-a-z0-9]*[a-z0-9])?$`. |
| <span id="specinstruments--synthesizer"></span>`synthesizer` | string | no | The name of a `Synthesizer` of `midi-operator`. Its status names the ports that the instrument receives and sends on. The operator uses the class `midi-port` for them. |
| <span id="specinstruments--port"></span>`port` | [object](#specinstrumentsport) | no | The `MidiPort` that plays the instrument, for one that has no `Synthesizer`. The operator considers only a `Destination`. |
| <span id="specinstruments--playedfrom"></span>`playedFrom` | [\[\]object](#specinstrumentsplayedfrom) | no | The ports whose notes play the instrument, such as the one of a keyboard. The operator considers only a `Source`. It connects nothing, so declare a `MidiConnection` to hear the notes. |
| <span id="specinstruments--returns"></span>`returns` | []string | no | The names of the channels and groups that carry the sound of the instrument. Leave it out for one that you don't record. |

#### spec.instruments[].port

The `MidiPort` that plays the instrument, for one that has no `Synthesizer`. The operator considers only a `Destination`.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="specinstrumentsport--class"></span>`class` | string | no | The name of a `DeviceClass` for the ports of `midi-operator`. [Its manual](https://liken.sh/midi/docs/guides/claim-a-port/#create-the-device-class) creates the default, `midi-port`. Default: `midi-port`. |
| <span id="specinstrumentsport--selector"></span>`selector` | string | yes | A CEL expression over the attributes of a port, as in a `ResourceClaim`, such as `device.attributes["midi.liken.sh"].vendor == "1397"`. It must match exactly one `Destination`. |

#### spec.instruments[].playedFrom[]

The ports whose notes play the instrument, such as the one of a keyboard. The operator considers only a `Source`. It connects nothing, so declare a `MidiConnection` to hear the notes.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="specinstrumentsplayedfrom--name"></span>`name` | string | yes | Your name for the port, such as `keys`. It can't be `in` or `out`, which the status uses for the instrument's own ports. Pattern: `^[a-z0-9]([-a-z0-9]*[a-z0-9])?$`. |
| <span id="specinstrumentsplayedfrom--class"></span>`class` | string | no | The name of a `DeviceClass` for the ports of `midi-operator`. [Its manual](https://liken.sh/midi/docs/guides/claim-a-port/#create-the-device-class) creates the default, `midi-port`. Default: `midi-port`. |
| <span id="specinstrumentsplayedfrom--selector"></span>`selector` | string | yes | A CEL expression over the attributes of a port, as in a `ResourceClaim`, such as `device.attributes["midi.liken.sh"].vendor == "09e8"`. It must match exactly one `Source`. |

### spec.playback[]

The channels of an interface that carry what a computer plays, such as a song without its vocals, the layers of a recording, or a click. Each program names an entry, and several programs can play on one. The guide [Describe the wiring](/docs/guides/describe-the-wiring/#name-the-channels-that-a-computer-plays-on) shows how to set the mixer for it. Without it, the studio has no `PlaybackReady` condition.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="specplayback--name"></span>`name` | string | yes | Your name for the channels, such as `computer`. A screen uses it in its messages. Pattern: `^[a-z0-9]([-a-z0-9]*[a-z0-9])?$`. |
| <span id="specplayback--mixer"></span>`mixer` | string | yes | The name of the [`Mixer`](/docs/reference/mixers/) that plays them. |
| <span id="specplayback--channels"></span>`channels` | []integer | yes | The numbers of the playback channels, such as `[15, 16]`, with the left one first. They are numbers, not names, because nothing is plugged in there. |
| <span id="specplayback--class"></span>`class` | string | no | The name of a `DeviceClass` for the playback devices of `audio-operator`. [Its manual](https://liken.sh/audio/docs/guides/install/) creates the default, `audio-sink`. Default: `audio-sink`. |

### spec.backingTracks[]

The songs that people play along to, such as the one from a phone, and the channels that each one arrives on. A recorder leaves these channels out of its tuner, and a program can send the song back on the channels of its `playback`. Without it, the studio has no `BackingTracksReady` condition.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="specbackingtracks--name"></span>`name` | string | yes | Your name for the track, such as `phone`. Pattern: `^[a-z0-9]([-a-z0-9]*[a-z0-9])?$`. |
| <span id="specbackingtracks--channels"></span>`channels` | []string | yes | The names of the channels of the studio that the song arrives on, with the left one first. A group isn't allowed. |
| <span id="specbackingtracks--playback"></span>`playback` | string | no | The name of the entry of `spec.playback` on which a program can send the song back. That entry is on the `Mixer` that has the track's channels, and has as many channels as the track. Leave it out if no program plays the song back. |

## status

What the operator found. Only `studio-operator` writes it.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="status--sources"></span>`sources` | [\[\]object](#statussources) | no | The interface behind each entry of `spec.sources`, in the same order. |
| <span id="status--groups"></span>`groups` | [\[\]object](#statusgroups) | no | The channels of each group, after the operator resolved the groups inside it. It is absent while `WiringValid` is `False`. |
| <span id="status--instruments"></span>`instruments` | [\[\]object](#statusinstruments) | no | The ports and the channels behind each entry of `spec.instruments`, in the same order. |
| <span id="status--playback"></span>`playback` | [\[\]object](#statusplayback) | no | The `Sink` behind each entry of `spec.playback`, in the same order. |
| <span id="status--backingtracks"></span>`backingTracks` | [\[\]object](#statusbackingtracks) | no | The channels of each entry of `spec.backingTracks`, in the same order. |
| <span id="status--conditions"></span>`conditions` | [\[\]object](#statusconditions) | no | `WiringValid` is `True` when every name is unique and every group resolves to channels. When it is `False`, the message names the entry at fault, and the reason is `RepeatedName`, `RepeatedNumber`, `RepeatedSource`, `UnknownMember`, or `GroupCycle`. `Ready` is `True` when the wiring is valid and every interface is a `Source` that exists, is ready, and is on the same node. The guide [Describe the wiring](/docs/guides/describe-the-wiring/#when-the-studio-isnt-ready) explains each reason. A mixer that doesn't answer has no effect on it, because the audio arrives over USB. The message names each channel that the mixer takes after a mute or a fader, because the mix then changes a recording. `InstrumentsReady` is `True` when every port of every instrument is found, on the same node as the audio, and every return is a channel or a group. It is `Unknown` while the operator hasn't read the kinds of `midi-operator`. Only a studio with instruments has it, and it has no effect on `Ready`. `PlaybackReady` is `True` when each entry of `playback` has one `Sink` that a claim can use. The message also warns when nobody can hear a channel, because no input of the mixer takes it, or because the mixer mutes the input that does. Only a studio with `playback` has it, and it has no effect on `Ready`. `BackingTracksReady` is `True` when each backing track names channels of the studio, and they are on the `Mixer` of its `playback`. The message also warns when the mixer sends a muted channel over USB after its mute, because a program then captures silence. Only a studio with backing tracks has it, and it has no effect on `Ready`. |

### status.sources[]

The interface behind each entry of `spec.sources`, in the same order.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="statussources--name"></span>`name` | string | yes | The name of the entry: the name of its `Mixer`, or its `name`. |
| <span id="statussources--class"></span>`class` | string | no | The `DeviceClass` that the operator evaluated. A `ResourceClaim` with this class and `selector` requests the same device. It is absent when the `Mixer` doesn't exist. |
| <span id="statussources--selector"></span>`selector` | string | no | The CEL expression that the operator evaluated, from the entry or from its `Mixer`. |
| <span id="statussources--source"></span>`source` | string | no | The name of the `Source` of `audio-operator` that matched. It is absent until exactly one device matches and its `Source` exists. |
| <span id="statussources--node"></span>`node` | string | no | The name of the node that the interface is plugged into. |
| <span id="statussources--channels"></span>`channels` | [\[\]object](#statussourceschannels) | no | Your channels beside what the mixer reports for each one. |

#### status.sources[].channels[]

Your channels beside what the mixer reports for each one.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="statussourceschannels--number"></span>`number` | integer | yes | The number of the channel. |
| <span id="statussourceschannels--name"></span>`name` | string | yes | Your name for the channel. |
| <span id="statussourceschannels--signal"></span>`signal` | string | no | The signal that the mixer sends on this channel, such as `Ch01` for its first input or `Bus1` for a bus. It is absent for an interface that isn't a `Mixer`, and until the operator has read the mixer. |
| <span id="statussourceschannels--mixername"></span>`mixerName` | string | no | The name that the input has on the mixer. Compare it with your name to notice a cable or a routing that moved. It is absent when the signal isn't an input, and when nobody named the input on the mixer. |
| <span id="statussourceschannels--tap"></span>`tap` | string | no | The point in the signal path where the mixer takes the signal, such as `PREEQ` or `POST`. `POST` is after the fader, so moving a fader changes the level of a recording. The [`Mixer`](/docs/reference/mixers/) lists every value. |

### status.groups[]

The channels of each group, after the operator resolved the groups inside it. It is absent while `WiringValid` is `False`.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="statusgroups--name"></span>`name` | string | yes | The name of the group. |
| <span id="statusgroups--channels"></span>`channels` | []string | yes | The names of its channels, each once, in the order of `spec.sources`. |

### status.instruments[]

The ports and the channels behind each entry of `spec.instruments`, in the same order.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="statusinstruments--name"></span>`name` | string | yes | The name of the instrument. |
| <span id="statusinstruments--synthesizer"></span>`synthesizer` | string | no | The name of its `Synthesizer`, whose status has the parts and patches. |
| <span id="statusinstruments--ports"></span>`ports` | [\[\]object](#statusinstrumentsports) | no | The ports of `playedFrom`, and then the instrument's own: `in`, and `out` when its `Synthesizer` has `midiOut`. One that is unplugged stays in the list without a `midiPort`. |
| <span id="statusinstruments--returns"></span>`returns` | [\[\]object](#statusinstrumentsreturns) | no | The channels that carry the sound of the instrument, each once, in the order of `spec.sources`. |

#### status.instruments[].ports[]

The ports of `playedFrom`, and then the instrument's own: `in`, and `out` when its `Synthesizer` has `midiOut`. One that is unplugged stays in the list without a `midiPort`.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="statusinstrumentsports--name"></span>`name` | string | yes | The name of the port: yours from `playedFrom`, or `in` or `out`. |
| <span id="statusinstrumentsports--role"></span>`role` | string | yes | `PlayedFrom` for a port whose notes play the instrument, `In` for the one that the instrument receives on, and `Out` for the one that it sends on. One of: `PlayedFrom`, `In`, `Out`. |
| <span id="statusinstrumentsports--class"></span>`class` | string | no | The `DeviceClass` that the operator evaluated. A `ResourceClaim` with this class and `selector` requests the same port. |
| <span id="statusinstrumentsports--selector"></span>`selector` | string | no | The CEL expression that the operator evaluated. It is yours with the direction of the port added, because a claim could otherwise get the other direction of the same keyboard. |
| <span id="statusinstrumentsports--midiport"></span>`midiPort` | string | no | The name of the `MidiPort`. It is absent while the port isn't found, as when the keyboard is unplugged. A pod that claims it then stays `Pending`. |
| <span id="statusinstrumentsports--node"></span>`node` | string | no | The name of the node that the port is plugged into. |
| <span id="statusinstrumentsports--connected"></span>`connected` | boolean | no | Whether a `MidiConnection` carries the notes of this port to the instrument. Only a `PlayedFrom` port has it, and it is absent while the operator can't read the `MidiConnection` objects. |

#### status.instruments[].returns[]

The channels that carry the sound of the instrument, each once, in the order of `spec.sources`.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="statusinstrumentsreturns--channel"></span>`channel` | string | yes | Your name for the channel. |
| <span id="statusinstrumentsreturns--source"></span>`source` | string | yes | The name of the entry of `spec.sources` that has the channel. |
| <span id="statusinstrumentsreturns--number"></span>`number` | integer | yes | The number of the channel. |

### status.playback[]

The `Sink` behind each entry of `spec.playback`, in the same order.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="statusplayback--name"></span>`name` | string | yes | The name of the entry. |
| <span id="statusplayback--sink"></span>`sink` | string | no | The name of the `Sink` of `audio-operator` on the card of the `Mixer`'s `Source`. It is absent until there is exactly one. |
| <span id="statusplayback--node"></span>`node` | string | no | The name of the node that has the `Sink`. |
| <span id="statusplayback--class"></span>`class` | string | yes | The `DeviceClass` of a claim for the `Sink`. |
| <span id="statusplayback--selector"></span>`selector` | string | no | The CEL expression of a claim for the `Sink`. It is absent while no claim can have the `Sink`, for the reason in the condition `PlaybackReady`. |
| <span id="statusplayback--channels"></span>`channels` | []integer | yes | The numbers of the playback channels, the left one first. |

### status.backingTracks[]

The channels of each entry of `spec.backingTracks`, in the same order.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="statusbackingtracks--name"></span>`name` | string | yes | The name of the track. |
| <span id="statusbackingtracks--channels"></span>`channels` | [\[\]object](#statusbackingtrackschannels) | no | The channels of the track, in the order of the spec. It is absent while a name isn't a channel of the studio. |

#### status.backingTracks[].channels[]

The channels of the track, in the order of the spec. It is absent while a name isn't a channel of the studio.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="statusbackingtrackschannels--channel"></span>`channel` | string | yes | Your name for the channel. |
| <span id="statusbackingtrackschannels--number"></span>`number` | integer | yes | The number of the channel. |
| <span id="statusbackingtrackschannels--source"></span>`source` | string | yes | The name of the channel's entry of `spec.sources`. |

### status.conditions[]

`WiringValid` is `True` when every name is unique and every group resolves to channels. When it is `False`, the message names the entry at fault, and the reason is `RepeatedName`, `RepeatedNumber`, `RepeatedSource`, `UnknownMember`, or `GroupCycle`. `Ready` is `True` when the wiring is valid and every interface is a `Source` that exists, is ready, and is on the same node. The guide [Describe the wiring](/docs/guides/describe-the-wiring/#when-the-studio-isnt-ready) explains each reason. A mixer that doesn't answer has no effect on it, because the audio arrives over USB. The message names each channel that the mixer takes after a mute or a fader, because the mix then changes a recording. `InstrumentsReady` is `True` when every port of every instrument is found, on the same node as the audio, and every return is a channel or a group. It is `Unknown` while the operator hasn't read the kinds of `midi-operator`. Only a studio with instruments has it, and it has no effect on `Ready`. `PlaybackReady` is `True` when each entry of `playback` has one `Sink` that a claim can use. The message also warns when nobody can hear a channel, because no input of the mixer takes it, or because the mixer mutes the input that does. Only a studio with `playback` has it, and it has no effect on `Ready`. `BackingTracksReady` is `True` when each backing track names channels of the studio, and they are on the `Mixer` of its `playback`. The message also warns when the mixer sends a muted channel over USB after its mute, because a program then captures silence. Only a studio with backing tracks has it, and it has no effect on `Ready`.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="statusconditions--type"></span>`type` | string | yes | The condition's type, in CamelCase, such as Reachable. It is the key of this list. Pattern: `^([a-z0-9]([-a-z0-9]*[a-z0-9])?(\.[a-z0-9]([-a-z0-9]*[a-z0-9])?)*/)?(([A-Za-z0-9][-A-Za-z0-9_.]*)?[A-Za-z0-9])$`. |
| <span id="statusconditions--status"></span>`status` | string | yes | The condition's status. True is the healthy status, and Unknown means the operator cannot tell yet. One of: `True`, `False`, `Unknown`. |
| <span id="statusconditions--observedgeneration"></span>`observedGeneration` | integer | no | The metadata.generation that this condition reflects. |
| <span id="statusconditions--reason"></span>`reason` | string | no | One CamelCase word for why the condition has this status, for a program to match on. Pattern: `^[A-Za-z]([A-Za-z0-9_,:]*[A-Za-z0-9_])?$`. |
| <span id="statusconditions--message"></span>`message` | string | no | The same reason, as a sentence for a person to read. |
| <span id="statusconditions--lasttransitiontime"></span>`lastTransitionTime` | string | yes | When the status last changed. A change of the reason or the message alone does not move it. |
