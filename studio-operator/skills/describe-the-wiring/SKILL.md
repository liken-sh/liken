---
name: describe-the-wiring
description: "Write a Studio that names what is plugged into each channel of one or more audio interfaces, group the channels, find which channel a cable uses, and read the WiringValid and Ready conditions. Use when setting up a studio for recording, when a cable moved, when a Studio shows NoMatch, SeveralMatches, SelectorError, or SourcesOnSeveralNodes, or before recording from two interfaces at once."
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

A mixer that is off or has no network has no effect on the `Studio`.
The audio arrives over USB, so look at the `Mixer` for that.
