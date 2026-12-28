---
title: Mixer
weight: 20
toc: true
---

<!-- Generated from deploy/mixers-crd.yaml by crdref. Do not edit. -->

# `Mixer`

A mixing console that is plugged into a machine over USB and connected to your network. The operator reads the settings of its inputs and its USB routing. The only one that it changes is the mute of an input, when `status.commands` asks for it. The guide [Connect a mixer](/docs/guides/connect-a-mixer/) shows how to declare one.

## spec

Which audio interface belongs to the mixer, and how to reach the mixer over the network.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="spec--source"></span>`source` | [object](#specsource) | yes | How to find the mixer's audio interface. The network connection and the USB connection don't identify each other, so you state here which interface belongs to this mixer. The class and the selector mean what they mean in a `ResourceClaim`, and together they must match exactly one device. |
| <span id="spec--behringer"></span>`behringer` | [object](#specbehringer) | no | The driver for Behringer's X Air series. It reads the X18 and the XR18, which report the models `X18`, `XR18`, and `XR18V2`. For any other model, the condition `Ready` is `False` with the reason `ModelUnsupported`. |

### spec.source

How to find the mixer's audio interface. The network connection and the USB connection don't identify each other, so you state here which interface belongs to this mixer. The class and the selector mean what they mean in a `ResourceClaim`, and together they must match exactly one device.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="specsource--class"></span>`class` | string | yes | The name of a `DeviceClass` for the capture devices of `audio-operator`, such as `audio-source`. The cluster's owner creates it. |
| <span id="specsource--selector"></span>`selector` | string | yes | A CEL expression over the attributes of a device, as in a `ResourceClaim`. Select the interface by its USB `vendor` and `product`, and the selector still matches after you move the mixer to another machine. The scheduler fails an allocation when the expression fails on any device, so guard an attribute that some devices don't have, as in `device.attributes["audio.liken.sh"].?vendor.orValue("") == "1397"`. |

### spec.behringer

The driver for Behringer's X Air series. It reads the X18 and the XR18, which report the models `X18`, `XR18`, and `XR18V2`. For any other model, the condition `Ready` is `False` with the reason `ModelUnsupported`.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="specbehringer--address"></span>`address` | string | yes | The host name or IP address of the mixer, with an optional UDP port, such as `mixer.example.com`. The default port is 10024. The operator opens one connection to a mixer. If two `Mixer`s have the same address, the older one gets it, and the other has the reason `AddressInUse`. The operator compares the addresses as you write them. If one `Mixer` has a host name and another has the IP address of the same mixer, both connect. |

## status

What the operator read from the mixer, and the interface that it found. While the mixer is off, the status keeps what the operator read last. Only `studio-operator` writes it, except `commands`.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="status--commands"></span>`commands` | [object](#statuscommands) | no | What somebody asks the mixer to do once. Write it with a merge patch on the status subresource. It isn't in the spec, because the operator would otherwise undo what somebody does at the mixer itself. The guide [Mute an input](/docs/guides/mute-an-input/) shows how to write one, and how to let a program do it. |
| <span id="status--results"></span>`results` | [object](#statusresults) | no | What became of `commands`. |
| <span id="status--address"></span>`address` | string | no | The address that the values below came from. When you change the address in the spec, the operator clears them. |
| <span id="status--model"></span>`model` | string | no | The model that the mixer reports, such as `XR18`. |
| <span id="status--firmware"></span>`firmware` | string | no | The version of the mixer's firmware. |
| <span id="status--inputs"></span>`inputs` | [\[\]object](#statusinputs) | no | The inputs of the mixer. An input whose name the operator couldn't read is missing, and the message of the `Ready` condition says why. |
| <span id="status--source"></span>`source` | [object](#statussource) | no | The audio interface that `spec.source` found. |
| <span id="status--behringer"></span>`behringer` | [object](#statusbehringer) | no | What only a Behringer mixer reports. |
| <span id="status--conditions"></span>`conditions` | [\[\]object](#statusconditions) | no | `Reachable` is `True` while the mixer answers over the network. It is `False` with the reason `Unreachable` when the mixer doesn't answer, as when it is off, and the message has the cause. `Ready` is `True` when `spec.source` found one `Source` that is ready and the operator could read the mixer's settings. The reason is `ModelUnsupported` for a model that the driver doesn't know, `SettingsUnread` when the mixer left a query unanswered or sent a value that the operator couldn't parse, and `ModelUnknown` until the mixer first answers. Both conditions have the reason `AddressInUse` when an older `Mixer` has the same address. The other reasons come from the search for the `Source`, and the guide [Describe the wiring](/docs/guides/describe-the-wiring/#when-the-studio-isnt-ready) explains them. A mixer that stops answering stays `Ready`. |

### status.commands

What somebody asks the mixer to do once. Write it with a merge patch on the status subresource. It isn't in the spec, because the operator would otherwise undo what somebody does at the mixer itself. The guide [Mute an input](/docs/guides/mute-an-input/) shows how to write one, and how to let a program do it.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="statuscommands--mute"></span>`mute` | [map\[string\]object](#statuscommandsmute) | no | Mutes inputs, or ends their mute. A key is the number of an input in `status.inputs`, and `aux` is the stereo aux input. Each input has a command of its own, and a new one replaces the last one of that input only. `status.inputs` then says whether the input is muted. |

#### status.commands.mute.*

Mutes inputs, or ends their mute. A key is the number of an input in `status.inputs`, and `aux` is the stereo aux input. Each input has a command of its own, and a new one replaces the last one of that input only. `status.inputs` then says whether the input is muted.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="statuscommandsmute--id"></span>`id` | string | yes | A value that no other command has, such as a UUID. The operator sends a command once. It never sends one that is there when it starts. |
| <span id="statuscommandsmute--at"></span>`at` | string | yes | When somebody asked for it, in RFC 3339. The operator sends nothing that is older than 5 seconds, because a late mute would surprise people, or more than 5 seconds in the future. Pattern: `^[0-9]{4}-(0[1-9]\|1[0-2])-(0[1-9]\|[12][0-9]\|3[01])T([01][0-9]\|2[0-3]):[0-5][0-9]:[0-5][0-9](\.[0-9]{1,9})?(Z\|[+-]([01][0-9]\|2[0-3]):[0-5][0-9])$`. |
| <span id="statuscommandsmute--muted"></span>`muted` | boolean | yes | Whether the input is muted afterwards. |

### status.results

What became of `commands`.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="statusresults--mute"></span>`mute` | [map\[string\]object](#statusresultsmute) | no | The result of the last command of each input, by the key that it has in `commands.mute`. A result goes away when its command does. A command that the operator found when it started has none. |

#### status.results.mute.*

The result of the last command of each input, by the key that it has in `commands.mute`. A result goes away when its command does. A command that the operator found when it started has none.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="statusresultsmute--id"></span>`id` | string | yes | The `id` of the command. |
| <span id="statusresultsmute--result"></span>`result` | string | yes | `Confirmed` once the mixer reports what the command asked for. `Failed` when it doesn't within 2 seconds, and the operator then doesn't try again. One of: `Confirmed`, `Failed`. |
| <span id="statusresultsmute--reason"></span>`reason` | string | no | Why a command failed, in one word: `Expired` when its time was too far from now, `Unreachable` when the mixer didn't answer, `NotConfirmed` when it answers but didn't report the new state, or `UnknownInput` when it has no such input. Absent after `Confirmed`. |

### status.inputs[]

The inputs of the mixer. An input whose name the operator couldn't read is missing, and the message of the `Ready` condition says why.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="statusinputs--number"></span>`number` | integer | yes | The number of the input on the mixer. |
| <span id="statusinputs--name"></span>`name` | string | no | The name that someone gave the input on the mixer. It is absent when the input has none. |
| <span id="statusinputs--muted"></span>`muted` | boolean | no | Whether the input is muted on the mixer. A mute changes a recording only where `tap` is `POST` or ends in `+M`. |
| <span id="statusinputs--faderdecibels"></span>`faderDecibels` | string | no | The level of the input's fader in decibels, as a decimal string from `-89.5` to `10`, or `-inf` when the fader is all the way down. It is present only when a USB channel takes this input after the fader, with the `tap` `POST`. A fader that moves is reported when it has rested for a second. |
| <span id="statusinputs--fromusb"></span>`fromUSB` | integer | no | The USB channel that the input takes its sound from. It is absent while the input listens to its jack, and until the operator has read the switch. |
| <span id="statusinputs--preamp"></span>`preamp` | [object](#statusinputspreamp) | no | The microphone preamp that feeds the input. It is absent for an input that takes a line input or nothing. |

#### status.inputs[].preamp

The microphone preamp that feeds the input. It is absent for an input that takes a line input or nothing.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="statusinputspreamp--number"></span>`number` | integer | yes | The number of the preamp, which is also the number of its jack. It differs from the input's number when someone patched the input to another jack. |
| <span id="statusinputspreamp--gaindecibels"></span>`gainDecibels` | string | no | The gain of the preamp in decibels, as a decimal string from `-12` to `60`. A gain that somebody turns is reported when it has rested for a second. |
| <span id="statusinputspreamp--phantompower"></span>`phantomPower` | boolean | no | Whether the preamp puts 48 V on its jack, which a condenser microphone needs. |

### status.source

The audio interface that `spec.source` found.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="statussource--class"></span>`class` | string | no | The `DeviceClass` that the operator evaluated. |
| <span id="statussource--selector"></span>`selector` | string | no | The CEL expression that the operator evaluated. |
| <span id="statussource--source"></span>`source` | string | no | The name of the `Source` of `audio-operator` that matched. It is absent until exactly one device matches and its `Source` exists. |
| <span id="statussource--node"></span>`node` | string | no | The name of the node that the mixer is plugged into. |

### status.behringer

What only a Behringer mixer reports.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="statusbehringer--aux"></span>`aux` | [object](#statusbehringeraux) | no | The stereo aux input, whose two sides have the signals `AuxL` and `AuxR`. |
| <span id="statusbehringer--usb"></span>`usb` | [\[\]object](#statusbehringerusb) | no | The channels that the mixer sends over USB, from its USB routing. A channel number in a `Studio` is a number in this list. |

#### status.behringer.aux

The stereo aux input, whose two sides have the signals `AuxL` and `AuxR`.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="statusbehringeraux--name"></span>`name` | string | no | The name that someone gave the aux input on the mixer. It is absent for one with no name. |
| <span id="statusbehringeraux--muted"></span>`muted` | boolean | no | Whether the aux input is muted on the mixer. |

#### status.behringer.usb[]

The channels that the mixer sends over USB, from its USB routing. A channel number in a `Studio` is a number in this list.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="statusbehringerusb--channel"></span>`channel` | integer | yes | The number of the USB channel. |
| <span id="statusbehringerusb--signal"></span>`signal` | string | no | The signal on the channel: an input from `Ch01` to `Ch16`, `AuxL` or `AuxR`, an effect return from `Fx1L` to `Fx4R`, a bus from `Bus1` to `Bus6`, an effect send from `Send1` to `Send4`, or `L` or `R` of the main mix. |
| <span id="statusbehringerusb--input"></span>`input` | integer | no | The number of the input, when the signal is an input. Its name is in `status.inputs`. |
| <span id="statusbehringerusb--tap"></span>`tap` | string | no | The point in the signal path where the mixer takes the signal, in the mixer's own terms: `AIN`, `IN`, `PREEQ`, `POSTEQ`, or `PRE`, each of which can end in `+M`, or `POST`. `POST` is after the fader, so moving a fader changes the level of a recording. |

### status.conditions[]

`Reachable` is `True` while the mixer answers over the network. It is `False` with the reason `Unreachable` when the mixer doesn't answer, as when it is off, and the message has the cause. `Ready` is `True` when `spec.source` found one `Source` that is ready and the operator could read the mixer's settings. The reason is `ModelUnsupported` for a model that the driver doesn't know, `SettingsUnread` when the mixer left a query unanswered or sent a value that the operator couldn't parse, and `ModelUnknown` until the mixer first answers. Both conditions have the reason `AddressInUse` when an older `Mixer` has the same address. The other reasons come from the search for the `Source`, and the guide [Describe the wiring](/docs/guides/describe-the-wiring/#when-the-studio-isnt-ready) explains them. A mixer that stops answering stays `Ready`.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="statusconditions--type"></span>`type` | string | yes | The condition's type, in CamelCase, such as Reachable. It is the key of this list. Pattern: `^([a-z0-9]([-a-z0-9]*[a-z0-9])?(\.[a-z0-9]([-a-z0-9]*[a-z0-9])?)*/)?(([A-Za-z0-9][-A-Za-z0-9_.]*)?[A-Za-z0-9])$`. |
| <span id="statusconditions--status"></span>`status` | string | yes | The condition's status. True is the healthy status, and Unknown means the operator cannot tell yet. One of: `True`, `False`, `Unknown`. |
| <span id="statusconditions--observedgeneration"></span>`observedGeneration` | integer | no | The metadata.generation that this condition reflects. |
| <span id="statusconditions--reason"></span>`reason` | string | no | One CamelCase word for why the condition has this status, for a program to match on. Pattern: `^[A-Za-z]([A-Za-z0-9_,:]*[A-Za-z0-9_])?$`. |
| <span id="statusconditions--message"></span>`message` | string | no | The same reason, as a sentence for a person to read. |
| <span id="statusconditions--lasttransitiontime"></span>`lastTransitionTime` | string | yes | When the status last changed. A change of the reason or the message alone does not move it. |
