---
title: MidiClock
weight: 26
toc: true
---

<!-- Generated from deploy/midiclocks-crd.yaml by crdref. Do not edit. -->

# `MidiClock`

A beat that several programs and instruments on one machine play to. One pod sends it, and any number of pods follow it. Each of them claims the clock as it would claim a MIDI port. A `Sequencer` does so for you, and a `MidiConnection` from the clock makes a drum machine follow. The guide [Share a beat](/docs/guides/share-a-beat/) shows how.

## spec

Where the clock is, and whether the operator sends it. `spec: {}` is a clock for a program of your own to send, on the only machine with a MIDI router.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="spec--nodename"></span>`nodeName` | string | no | The `Node` of the machine that the clock is on. Its followers and their instruments must be on the same machine. When you omit it, the operator takes the only machine that has the MIDI router, and the clock stays there. With several such machines, the clock waits until you choose one. |
| <span id="spec--internal"></span>`internal` | [object](#specinternal) | no | A steady beat that the operator sends itself. Omit it when a program of yours sends the clock, such as one that records or that follows a song. The operator runs a pod for it in its own namespace, and only while `running` is `true`. |

### spec.internal

A steady beat that the operator sends itself. Omit it when a program of yours sends the clock, such as one that records or that follows a song. The operator runs a pod for it in its own namespace, and only while `running` is `true`.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="specinternal--quarternotesperminute"></span>`quarterNotesPerMinute` | number | no | The tempo in quarter notes a minute, from 20 to 400. The default is 120. MIDI counts in quarter notes, also in a meter such as 6/8, where people count dotted ones. Default: `120`. |
| <span id="specinternal--beats"></span>`beats` | integer | no | The number of beats in a bar, which is the upper number of the meter. The default is 4. Default: `4`. |
| <span id="specinternal--unit"></span>`unit` | integer | no | The note that is one beat, which is the lower number of the meter: 4 for a quarter note and 8 for an eighth. The default is 4. One of: `1`, `2`, `4`, `8`, `16`, `32`. Default: `4`. |
| <span id="specinternal--running"></span>`running` | boolean | no | `true` starts the clock at bar 1, and `false` stops it. The default is `false`. A change of the tempo or the meter stops a running clock and starts it again at bar 1. Default: `false`. |

## status

Where the clock is, and what the operator hears on it. The operator writes it when the clock starts, stops, or changes its tempo or its meter, and not on every beat.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="status--node"></span>`node` | string | no | The `Node` of the machine that the clock is on. It's absent until the operator has chosen one. |
| <span id="status--running"></span>`running` | boolean | no | `true` from the first bar, or the count-in before it, until the clock stops. It's also `false` when the clock has sent nothing for about half a second. |
| <span id="status--quarternotesperminute"></span>`quarterNotesPerMinute` | number | no | The tempo in quarter notes a minute, in steps of 0.5. The operator measures it over a quarter note at first, and then over four at a time. It keeps the last tempo after the clock stops, and it's absent before the first one. |
| <span id="status--beats"></span>`beats` | integer | no | The beats in a bar, from the clock's last Time Signature. It's absent when the clock never sent one. |
| <span id="status--unit"></span>`unit` | integer | no | The note that is one beat, such as 4 for a quarter note. |
| <span id="status--followers"></span>`followers` | integer | no | How many ports and pods the clock is connected to. It's 0 while no pod sends the clock. |
| <span id="status--conditions"></span>`conditions` | [\[\]object](#statusconditions) | no | `Ready` is `True` with the reason `ClockPublished` when programs can claim the clock. It says nothing about whether a program sends it. When it's `False`, the reason says why, and the message has the details. `SeveralMachines`: several machines have the MIDI router, and `spec.nodeName` is empty. `NoRouter`: the chosen machine has no router, or none has. `NodeNotFound`: no `Node` has the name in `spec.nodeName`. `NodeNotReady`: the machine isn't `Ready`. `Starting`: the operator's pod on the machine hasn't published the clock, or the pod that sends an `internal` clock is starting. With `spec.internal.running`, a reason can also be about that pod: `NoFreeCable`, `PodRefused`, `ImagePullFailed`, `ContainerRestarting`, or `NameTaken`, as for a `Sequencer`. |

### status.conditions[]

`Ready` is `True` with the reason `ClockPublished` when programs can claim the clock. It says nothing about whether a program sends it. When it's `False`, the reason says why, and the message has the details. `SeveralMachines`: several machines have the MIDI router, and `spec.nodeName` is empty. `NoRouter`: the chosen machine has no router, or none has. `NodeNotFound`: no `Node` has the name in `spec.nodeName`. `NodeNotReady`: the machine isn't `Ready`. `Starting`: the operator's pod on the machine hasn't published the clock, or the pod that sends an `internal` clock is starting. With `spec.internal.running`, a reason can also be about that pod: `NoFreeCable`, `PodRefused`, `ImagePullFailed`, `ContainerRestarting`, or `NameTaken`, as for a `Sequencer`.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="statusconditions--type"></span>`type` | string | yes | The condition's type, in CamelCase, such as Connected. It is the key of this list. Pattern: `^([a-z0-9]([-a-z0-9]*[a-z0-9])?(\.[a-z0-9]([-a-z0-9]*[a-z0-9])?)*/)?(([A-Za-z0-9][-A-Za-z0-9_.]*)?[A-Za-z0-9])$`. |
| <span id="statusconditions--status"></span>`status` | string | yes | The condition's status. True is the healthy status, and Unknown means the operator cannot tell yet. One of: `True`, `False`, `Unknown`. |
| <span id="statusconditions--observedgeneration"></span>`observedGeneration` | integer | no | The metadata.generation that this condition reflects. |
| <span id="statusconditions--reason"></span>`reason` | string | no | One CamelCase word for why the condition has this status, for a program to match on. Pattern: `^[A-Za-z]([A-Za-z0-9_,:]*[A-Za-z0-9_])?$`. |
| <span id="statusconditions--message"></span>`message` | string | no | The same reason, as a sentence for a person to read. |
| <span id="statusconditions--lasttransitiontime"></span>`lastTransitionTime` | string | yes | When the status last changed. A change of the reason or the message alone does not move it. |
