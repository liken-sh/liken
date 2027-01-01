---
title: Devices
weight: 30
toc: true
---

# Devices

`midi-operator` is the
[Dynamic Resource Allocation (DRA)](https://kubernetes.io/docs/concepts/scheduling-eviction/dynamic-resource-allocation/)
driver `midi.liken.sh`. The pod on each machine publishes one device for
each [`MidiPort`](/docs/reference/midiports/) of that machine, in one
`ResourceSlice` named `<node>-midi.liken.sh`. The device has the name of
the `MidiPort` without the machine's name. Virtual cables are not
devices.

Each [`MidiClock`](/docs/reference/midiclocks/) of the machine has two
devices, `clock-<name>-source` to follow it and
`clock-<name>-destination` to send it. The second one has no `MidiPort`.
Each [`Sequencer`](/docs/reference/sequencers/) has one, a `Source`. Its
name ends with a hash, so select it by its attributes.

    kubectl get resourceslice <node>-midi.liken.sh -o yaml
    spec:
      driver: midi.liken.sh
      nodeName: stage
      devices:
        - name: usb-09e8-0049-3-9-port-1-source
          allowMultipleAllocations: true
          attributes:
            vendor: {string: "09e8"}
            product: {string: "0049"}
            serial: {string: ""}
            location: {string: 3-9}
            deviceName: {string: MPK mini 3}
            portName: {string: MPK mini 3 MIDI 1}
            direction: {string: Source}
            node: {string: stage}
            port: {int: 1}
            device: {string: stage-usb-09e8-0049-3-9}
            clock: {string: ""}
            sequencer: {string: ""}
            sequencerNamespace: {string: ""}
            freeCables: {int: 3}

## Attributes

Every device has every attribute. A value that the hardware doesn't
report is an empty string, so a selector never fails on a missing one.
A string longer than 64 bytes is cut.

| Attribute | Type | Value |
| --- | --- | --- |
| `vendor` | string | the vendor ID of the USB or PCI device |
| `product` | string | the product ID |
| `serial` | string | the USB serial number |
| `location` | string | the path of the USB port, or the PCI address |
| `deviceName` | string | the name that the device reports |
| `portName` | string | the name of the port in the MIDI router |
| `direction` | string | `Source` or `Destination` |
| `node` | string | the `Node` that has the port |
| `port` | int | the port's number on its device, from 1 |
| `device` | string | the same for every port of one instrument, for `matchAttribute` |
| `clock` | string | the name of the `MidiClock` |
| `sequencer` | string | the name of the `Sequencer` |
| `sequencerNamespace` | string | the namespace of the `Sequencer` |
| `freeCables` | int | how many virtual cables a claim for this device can get now |

In a CEL expression, the attributes are in the domain `midi.liken.sh`,
as in `device.attributes["midi.liken.sh"].vendor`. Your own
[`DeviceClass`](/docs/guides/claim-a-port/#create-the-device-class)
selects the driver. A `MidiConnection` can't select by `freeCables`,
because it needs no cable.

## Shared ports

Every device but one allows multiple allocations, so several claims can
hold one port at once. The exception is the `Destination` of a
`MidiClock`, which one claim can have, because two senders would double
the tempo. No device has a capacity. This needs the Kubernetes feature gate
`DRAConsumableCapacity`, which is on by default.

## Free cables

A claim takes one virtual cable for each port. A claim for exactly one
`Source` and one `Destination` takes one for both. A `Sequencer`'s claim
takes one for its clock and its notes together, and one for each entry of
`spec.hears`. For each entry, the claim asks for the `Source` of the clock once
more, which is always there, and the operator connects the cable to the port in
`status.hears`. A machine has a
[fixed number of cables](/docs/guides/claim-a-port/#the-number-of-cables),
and the scheduler doesn't count them.

The number depends on the device. For an instrument, it counts every
free cable of the machine. For a `MidiClock` or a `Sequencer`, it counts
the ones after the first card, because those claims
[get no other](/docs/guides/claim-a-port/#the-number-of-cables).

A program that creates claims can watch the `ResourceSlice`s with the
field selector `spec.driver=midi.liken.sh`, and read `freeCables` on the
device that it wants. The operator writes the slice again when a claim
is prepared or ends, and when a card of cables comes or goes. A claim
that the kubelet hasn't prepared yet isn't counted, so two pods that
start together can still want the same last cable. A slice from an
operator before this attribute doesn't have it, and then the number is
unknown.

## The taint

| Taint | Effect | When |
| --- | --- | --- |
| `midi.liken.sh/disconnected` | `NoSchedule` | a claim holds the port and the instrument is unplugged |

A port that is unplugged and that no claim holds leaves the slice. The
taint evicts no pod.

## What a claim gives a container

The operator writes a
[CDI](https://github.com/cncf-tags/container-device-interface) file for
each claim, `/var/run/cdi/midi.liken.sh-<claim-uid>.json`. It gives the
container, for each port of the claim:

- the raw MIDI node of a virtual cable, `/dev/snd/midiC<card>D<device>`;
- the control node of that card, `/dev/snd/controlC<card>`;
- `MIDI_DEVICE_<REQUEST>`, the path of the raw MIDI node, and
  `MIDI_DEVICE_<REQUEST>_1`. A request that got several devices has
  `_2` and so on, in the order of the allocation, and the name with no
  number is the first.

When the claim has exactly one `Source` and one `Destination`, both
variables name the same node.

Only the owner of a node can open it. On `liken`, that's the user in the
container's `securityContext.runAsUser`, so a pod needs no privileges. On
another system, containerd does the same when its
`device_ownership_from_security_context` is on, and otherwise `root` owns
the node. In the claim of a `Sequencer`, every user can open it,
because the program runs as the user of its image.

The file is also the operator's record of the claim, so a restart of the
operator interrupts no pod.
