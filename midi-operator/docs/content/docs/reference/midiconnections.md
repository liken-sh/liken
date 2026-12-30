---
title: MidiConnection
weight: 20
toc: true
---

<!-- Generated from deploy/midiconnections-crd.yaml by crdref. Do not edit. -->

# `MidiConnection`

One MIDI port that feeds another: what you play on `from` sounds on `to`. Both ports must be on one machine. One object joins one pair, so a keyboard that plays two synthesizers needs two objects, and so do two keyboards that play one. When you delete the object, the operator disconnects the ports and ends the notes that still sound. The guide [Connect instruments](/docs/guides/connect-instruments/) shows how to declare one.

## spec

The two ports to connect.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="spec--from"></span>`from` | [object](#specfrom) | yes | The port that sends the notes, such as a keyboard. Only a `MidiPort` whose `direction` is `Source` can match. |
| <span id="spec--to"></span>`to` | [object](#specto) | yes | The port that receives the notes, such as a synthesizer. Only a `MidiPort` whose `direction` is `Destination` can match. |

### spec.from

The port that sends the notes, such as a keyboard. Only a `MidiPort` whose `direction` is `Source` can match.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="specfrom--selector"></span>`selector` | string | yes | A CEL expression over the attributes of a port, written as in a `ResourceClaim`. It must match exactly one source that is plugged in. The attributes are in the domain `midi.liken.sh`: the strings `vendor`, `product`, `serial`, `location`, `deviceName`, `portName`, `direction`, `node`, `device`, `clock`, `sequencer`, and `sequencerNamespace`, and the integer `port`. Each but `device` has the value of the same field in the `status` of the `MidiPort`, cut to 64 bytes, and `device` is the same for every port of one instrument. Every port has all of them, so you don't need to test for a missing one. For example, `device.attributes["midi.liken.sh"].vendor == "09e8"`. |

### spec.to

The port that receives the notes, such as a synthesizer. Only a `MidiPort` whose `direction` is `Destination` can match.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="specto--selector"></span>`selector` | string | yes | A CEL expression that must match exactly one destination that is plugged in. It reads the same attributes as `spec.from.selector`. On an interface with several jacks, add the number of the jack: `device.attributes["midi.liken.sh"].vendor == "1397" && device.attributes["midi.liken.sh"].port == 3`. |

## status

The ports that the selectors found, and whether they're connected.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="status--from"></span>`from` | string | no | The name of the `MidiPort` that `spec.from` matched. The connection keeps this port while it's plugged in and still matches, even when you plug in another device that matches too. It's absent when no port or several ports match. |
| <span id="status--to"></span>`to` | string | no | The name of the `MidiPort` that `spec.to` matched. The connection keeps it in the same way as `from`. |
| <span id="status--node"></span>`node` | string | no | The `Node` of the machine that has both ports. It's absent while a port is missing or the two are on different machines. |
| <span id="status--conditions"></span>`conditions` | [\[\]object](#statusconditions) | no | `Connected` is `True` with the reason `PortsConnected` when the kernel carries the notes from one port to the other. When it's `False`, the reason says why, and the message has the details. `InvalidSelector`: a selector isn't a valid CEL expression. `NoMatch`: a selector matches no port that is plugged in. `SeveralMatches`: a selector matches more than one port, and the message lists them. `DifferentMachines`: the two ports aren't on one machine. `NodeNotReady`: the only match is on a machine that isn't `Ready`. `ConnectFailed`: the kernel refused the connection, and the message has its error. `Connecting`: the operator's pod on the machine hasn't reported the connection yet. Three reasons are about a source that is a program. `ClockNotSent`: no pod sends the `MidiClock`. `SequencerNotRunning`: the pod of the `Sequencer` has no cable yet. `Muted`: the `Sequencer` is muted. The operator makes the connection when that ends. |

### status.conditions[]

`Connected` is `True` with the reason `PortsConnected` when the kernel carries the notes from one port to the other. When it's `False`, the reason says why, and the message has the details. `InvalidSelector`: a selector isn't a valid CEL expression. `NoMatch`: a selector matches no port that is plugged in. `SeveralMatches`: a selector matches more than one port, and the message lists them. `DifferentMachines`: the two ports aren't on one machine. `NodeNotReady`: the only match is on a machine that isn't `Ready`. `ConnectFailed`: the kernel refused the connection, and the message has its error. `Connecting`: the operator's pod on the machine hasn't reported the connection yet. Three reasons are about a source that is a program. `ClockNotSent`: no pod sends the `MidiClock`. `SequencerNotRunning`: the pod of the `Sequencer` has no cable yet. `Muted`: the `Sequencer` is muted. The operator makes the connection when that ends.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="statusconditions--type"></span>`type` | string | yes | The condition's type, in CamelCase, such as Connected. It is the key of this list. Pattern: `^([a-z0-9]([-a-z0-9]*[a-z0-9])?(\.[a-z0-9]([-a-z0-9]*[a-z0-9])?)*/)?(([A-Za-z0-9][-A-Za-z0-9_.]*)?[A-Za-z0-9])$`. |
| <span id="statusconditions--status"></span>`status` | string | yes | The condition's status. True is the healthy status, and Unknown means the operator cannot tell yet. One of: `True`, `False`, `Unknown`. |
| <span id="statusconditions--observedgeneration"></span>`observedGeneration` | integer | no | The metadata.generation that this condition reflects. |
| <span id="statusconditions--reason"></span>`reason` | string | no | One CamelCase word for why the condition has this status, for a program to match on. Pattern: `^[A-Za-z]([A-Za-z0-9_,:]*[A-Za-z0-9_])?$`. |
| <span id="statusconditions--message"></span>`message` | string | no | The same reason, as a sentence for a person to read. |
| <span id="statusconditions--lasttransitiontime"></span>`lastTransitionTime` | string | yes | When the status last changed. A change of the reason or the message alone does not move it. |
