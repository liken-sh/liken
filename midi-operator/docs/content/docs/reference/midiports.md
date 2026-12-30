---
title: MidiPort
weight: 10
toc: true
---

<!-- Generated from deploy/midiports-crd.yaml by crdref. Do not edit. -->

# `MidiPort`

One direction of one port of a MIDI device, such as a keyboard, a synthesizer, or an interface with several jacks. The operator creates a `MidiPort` when you plug the device into a machine, and deletes it when you unplug the device. Each `MidiClock` and each `Sequencer` also has a `MidiPort`, a `Source` with what its program sends. It exists as long as the object has a machine. You only read a `MidiPort`. To connect two ports, declare a `MidiConnection`, whose selectors test the values in this `status`. The guide [Connect instruments](/docs/guides/connect-instruments/) shows how.

## status

What the machine reports about the port. An identity that the device doesn't report is an empty string.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="status--node"></span>`node` | string | no | The `Node` of the machine that the device is plugged into. |
| <span id="status--direction"></span>`direction` | string | no | Which way the notes go. A `Source` sends notes to the machine, as a keyboard does. A `Destination` receives notes from the machine, as a synthesizer does. A device that does both has a `MidiPort` for each. The labels IN and OUT on a device change meaning with the end of the cable that you stand at, so the operator doesn't use them. One of: `Source`, `Destination`. |
| <span id="status--port"></span>`port` | integer | no | The number of the port on its device. It counts from 1, like the labels on an interface with several jacks. |
| <span id="status--portname"></span>`portName` | string | no | The name of the port in the kernel's MIDI router, the ALSA sequencer, such as `MPK mini 3 MIDI 1`. |
| <span id="status--devicename"></span>`deviceName` | string | no | The name that the device reports, such as `MPK mini 3`, or the name of the `MidiClock` or the `Sequencer`. |
| <span id="status--vendor"></span>`vendor` | string | no | The vendor ID of the USB or PCI device, as four hexadecimal digits in lowercase, such as `09e8`. |
| <span id="status--product"></span>`product` | string | no | The product ID that the vendor gave the model, as four hexadecimal digits in lowercase, such as `0049`. |
| <span id="status--serial"></span>`serial` | string | no | The serial number of the USB device. Many keyboards report none, and some makers give every unit the same one. |
| <span id="status--location"></span>`location` | string | no | Where the device is plugged in. For a USB device, this is the path of its USB port, such as `3-9`, and it changes when you move the device to another port. For a PCI card, this is its PCI address. |
| <span id="status--clock"></span>`clock` | string | no | The name of the `MidiClock` that the port is of. It's absent on every other port. |
| <span id="status--sequencer"></span>`sequencer` | string | no | The name of the `Sequencer` whose notes the port has. It's absent on every other port. |
| <span id="status--sequencernamespace"></span>`sequencerNamespace` | string | no | The namespace of the `Sequencer`. |
| <span id="status--channel"></span>`channel` | integer | no | The channel that the `Sequencer` plays on. |
| <span id="status--hasprogram"></span>`hasProgram` | boolean | no | `true` while a pod has the cable that sends on this port. It's only on the port of a `MidiClock` or a `Sequencer`, and absent while no pod does. |
| <span id="status--muted"></span>`muted` | boolean | no | `true` while the `Sequencer` is muted, and absent otherwise. It changes when the bar begins, and `spec.muted` of the `Sequencer` can change before that. |
| <span id="status--connections"></span>`connections` | [\[\]object](#statusconnections) | no | The connections that start at this port. Only a `Source` has any. The matching `MidiConnection` has the same result in its `Connected` condition. |
| <span id="status--hears"></span>`hears` | [\[\]object](#statushears) | no | What the program of a `Sequencer` hears beside its clock, as `spec.hears` of the `Sequencer` says. Only the port of a `Sequencer` has any. |

### status.connections[]

The connections that start at this port. Only a `Source` has any. The matching `MidiConnection` has the same result in its `Connected` condition.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="statusconnections--port"></span>`port` | string | yes | The name of the `MidiPort` that receives the notes. |
| <span id="statusconnections--connected"></span>`connected` | boolean | yes | `true` when the kernel has the connection, and `false` when it refused to make it. |
| <span id="statusconnections--error"></span>`error` | string | no | The kernel's reason when `connected` is `false`. A port that is in use usually means that a pod has the raw MIDI of the device open. The operator tries again until the port is free. |

### status.hears[]

What the program of a `Sequencer` hears beside its clock, as `spec.hears` of the `Sequencer` says. Only the port of a `Sequencer` has any.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="statushears--port"></span>`port` | string | yes | The name of the `MidiPort` that sends the notes. |
| <span id="statushears--connected"></span>`connected` | boolean | yes | `true` when the kernel has the connection, and `false` when it refused to make it. |
| <span id="statushears--error"></span>`error` | string | no | The kernel's reason when `connected` is `false`. |
