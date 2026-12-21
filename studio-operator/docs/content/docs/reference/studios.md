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

## status

What the operator found. Only `studio-operator` writes it.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="status--sources"></span>`sources` | [\[\]object](#statussources) | no | The interface behind each entry of `spec.sources`, in the same order. |
| <span id="status--groups"></span>`groups` | [\[\]object](#statusgroups) | no | The channels of each group, after the operator resolved the groups inside it. It is absent while `WiringValid` is `False`. |
| <span id="status--conditions"></span>`conditions` | [\[\]object](#statusconditions) | no | `WiringValid` is `True` when every name is unique and every group resolves to channels. When it is `False`, the message names the entry at fault, and the reason is `RepeatedName`, `RepeatedNumber`, `RepeatedSource`, `UnknownMember`, or `GroupCycle`. `Ready` is `True` when the wiring is valid and every interface is a `Source` that exists, is ready, and is on the same node. The guide [Describe the wiring](/docs/guides/describe-the-wiring/#when-the-studio-isnt-ready) explains each reason. A mixer that doesn't answer has no effect on it, because the audio arrives over USB. |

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

### status.conditions[]

`WiringValid` is `True` when every name is unique and every group resolves to channels. When it is `False`, the message names the entry at fault, and the reason is `RepeatedName`, `RepeatedNumber`, `RepeatedSource`, `UnknownMember`, or `GroupCycle`. `Ready` is `True` when the wiring is valid and every interface is a `Source` that exists, is ready, and is on the same node. The guide [Describe the wiring](/docs/guides/describe-the-wiring/#when-the-studio-isnt-ready) explains each reason. A mixer that doesn't answer has no effect on it, because the audio arrives over USB.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="statusconditions--type"></span>`type` | string | yes | The condition's type, in CamelCase, such as Reachable. It is the key of this list. Pattern: `^([a-z0-9]([-a-z0-9]*[a-z0-9])?(\.[a-z0-9]([-a-z0-9]*[a-z0-9])?)*/)?(([A-Za-z0-9][-A-Za-z0-9_.]*)?[A-Za-z0-9])$`. |
| <span id="statusconditions--status"></span>`status` | string | yes | The condition's status. True is the healthy status, and Unknown means the operator cannot tell yet. One of: `True`, `False`, `Unknown`. |
| <span id="statusconditions--observedgeneration"></span>`observedGeneration` | integer | no | The metadata.generation that this condition reflects. |
| <span id="statusconditions--reason"></span>`reason` | string | no | One CamelCase word for why the condition has this status, for a program to match on. Pattern: `^[A-Za-z]([A-Za-z0-9_,:]*[A-Za-z0-9_])?$`. |
| <span id="statusconditions--message"></span>`message` | string | no | The same reason, as a sentence for a person to read. |
| <span id="statusconditions--lasttransitiontime"></span>`lastTransitionTime` | string | yes | When the status last changed. A change of the reason or the message alone does not move it. |
