---
title: Synthesizer
weight: 25
toc: true
---

<!-- Generated from deploy/synthesizers-crd.yaml by crdref. Do not edit. -->

# `Synthesizer`

The instrument at the far end of a MIDI cable. The operator reads its current sound and can select a sound on request. To play notes through it, declare a `MidiConnection` or claim a `MidiPort`.

## spec

Name the jacks as on the instrument's rear panel. Include exactly one driver block for its MIDI System Exclusive protocol. The available driver is `roland`.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="spec--midiin"></span>`midiIn` | [object](#specmidiin) | yes | The port that sends requests and commands to the instrument's MIDI IN jack. |
| <span id="spec--midiout"></span>`midiOut` | [object](#specmidiout) | no | The port that receives replies from the instrument's MIDI OUT jack. Omit this field for a one-way cable. The operator can then send commands but cannot read the instrument or confirm a selection. |
| <span id="spec--roland"></span>`roland` | [object](#specroland) | no | Use the Roland JV-2080 driver. Set `roland: {}` to learn the device ID from the instrument when it can answer. |

### spec.midiIn

The port that sends requests and commands to the instrument's MIDI IN jack.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="specmidiin--selector"></span>`selector` | string | yes | A CEL expression that selects one `Destination`. Use the same port attributes as in a `MidiConnection`, for example `device.attributes["midi.liken.sh"].vendor == "1397"`. If a second port starts matching, the operator keeps the current port while it still matches. |

### spec.midiOut

The port that receives replies from the instrument's MIDI OUT jack. Omit this field for a one-way cable. The operator can then send commands but cannot read the instrument or confirm a selection.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="specmidiout--selector"></span>`selector` | string | yes | A CEL expression that selects one `Source` on the same machine as `midiIn`. For a pair of jacks on one interface, both selectors can be identical. |

### spec.roland

Use the Roland JV-2080 driver. Set `roland: {}` to learn the device ID from the instrument when it can answer.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="specroland--deviceid"></span>`deviceID` | integer | no | The Device ID on the front panel, from 17 to 32. Omit it to learn the ID from the MIDI Identity reply. Without a return cable the default is 17. |

## status

The matched ports, what the instrument reports, and the latest selection request and its result.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="status--node"></span>`node` | string | no | The `Node` whose pod talks to the instrument. Absent unless `PortsFound` is `True`. |
| <span id="status--ports"></span>`ports` | [object](#statusports) | no | The jacks that matched. A jack can still match when its partner is unplugged. |
| <span id="status--manufacturer"></span>`manufacturer` | string | no | The manufacturer from the instrument's Identity reply. |
| <span id="status--model"></span>`model` | string | no | The model from the Identity reply, such as `JV-2080`. |
| <span id="status--mode"></span>`mode` | string | no | `Patch` plays one patch. `Performance` can play several parts together. In `GM` (General MIDI) mode the JV-2080 does not answer requests for sound data. One of: `Performance`, `Patch`, `GM`. |
| <span id="status--selection"></span>`selection` | [object](#statusselection) | no | The current patch or Performance. Absent when the instrument hasn't reported a sound. |
| <span id="status--parts"></span>`parts` | [\[\]object](#statusparts) | no | The parts that receive MIDI in `Performance` mode. Absent in other modes or when no part receives. |
| <span id="status--roland"></span>`roland` | [object](#statusroland) | no | The system settings that the JV-2080 reported, when available. |
| <span id="status--commands"></span>`commands` | [object](#statuscommands) | no | Clients request a change by patching the status subresource with the current `metadata.resourceVersion`. |
| <span id="status--results"></span>`results` | [object](#statusresults) | no | The latest outcome. The instrument's current sound can change after a command. |
| <span id="status--conditions"></span>`conditions` | [\[\]object](#statusconditions) | no | `PortsFound` is `True` when all the declared ports match on one ready machine. Otherwise the reason is `InvalidSelector`, `NoMatch`, `SeveralMatches`, `DifferentMachines` or `NodeNotReady`. `Reachable` says whether the instrument answers. `Answered` means it reported its sound. `NoAnswer` means a request timed out. `DataRefused` means the instrument answered Identity but did not return sound data. `UnsupportedModel` means the driver cannot read this model. `ConnectFailed` means the router could not open a port. With no `midiOut`, `Reachable` is `Unknown` with the reason `NoReturnPort`. |

### status.ports

The jacks that matched. A jack can still match when its partner is unplugged.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="statusports--in"></span>`in` | string | no | The `MidiPort` that `spec.midiIn` selected, if any. |
| <span id="statusports--out"></span>`out` | string | no | The `MidiPort` that `spec.midiOut` selected, if any. |

### status.selection

The current patch or Performance. Absent when the instrument hasn't reported a sound.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="statusselection--group"></span>`group` | string | yes | The bank on the display, such as `USER` or `PR-A`. |
| <span id="statusselection--number"></span>`number` | integer | yes | The sound's number in its bank, counting from 1. |
| <span id="statusselection--name"></span>`name` | string | yes | The current name, including any unsaved edits. |
| <span id="statusselection--channel"></span>`channel` | integer | no | The receive channel in `Patch` mode. Absent in `Performance` mode. |

### status.parts[]

The parts that receive MIDI in `Performance` mode. Absent in other modes or when no part receives.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="statusparts--number"></span>`number` | integer | yes | The part's number on the front panel, from 1 to 16. |
| <span id="statusparts--channel"></span>`channel` | integer | yes | The MIDI channel the part receives, from 1 to 16. Parts can share a channel. |
| <span id="statusparts--patch"></span>`patch` | [object](#statuspartspatch) | no | The part's current patch. Part 10 uses `rhythmSet` instead. |
| <span id="statusparts--rhythmset"></span>`rhythmSet` | [object](#statuspartsrhythmset) | no | The rhythm set on part 10. Absent on the other parts. |
| <span id="statusparts--level"></span>`level` | integer | yes | The part's MIDI level, from 0 to 127. |
| <span id="statusparts--pan"></span>`pan` | integer | yes | The part's pan position, from -64 (left) through 0 (center) to 63 (right). |
| <span id="statusparts--output"></span>`output` | string | yes | The part's output assignment. `Patch` leaves the choice to the patch. In a rhythm set the individual drums can have different outputs. One of: `Mix`, `Effects`, `Direct1`, `Direct2`, `Patch`. |

#### status.parts[].patch

The part's current patch. Part 10 uses `rhythmSet` instead.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="statuspartspatch--group"></span>`group` | string | yes | The patch bank, including the board number for an expansion board. |
| <span id="statuspartspatch--number"></span>`number` | integer | yes | The patch's number in its bank, counting from 1. |
| <span id="statuspartspatch--name"></span>`name` | string | yes | The name read from the part, including unsaved edits. |

#### status.parts[].rhythmSet

The rhythm set on part 10. Absent on the other parts.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="statuspartsrhythmset--group"></span>`group` | string | yes | The rhythm set's bank. |
| <span id="statuspartsrhythmset--number"></span>`number` | integer | yes | The rhythm set's number in its bank, counting from 1. |
| <span id="statuspartsrhythmset--name"></span>`name` | string | yes | The name read from the part, including unsaved edits. |

### status.roland

The system settings that the JV-2080 reported, when available.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="statusroland--deviceid"></span>`deviceID` | integer | no | The Device ID on the front panel, from 17 to 32. |
| <span id="statusroland--effects"></span>`effects` | boolean | no | Whether the effects processor is on. |
| <span id="statusroland--chorus"></span>`chorus` | boolean | no | Whether chorus is on. |
| <span id="statusroland--reverb"></span>`reverb` | boolean | no | Whether reverb is on. |
| <span id="statusroland--controlchannel"></span>`controlChannel` | integer | no | The MIDI channel that accepts program changes for the whole Performance. Absent when that control is off. |
| <span id="statusroland--clocksource"></span>`clockSource` | string | no | Whether the instrument uses its own clock or follows MIDI clock. One of: `Internal`, `MIDI`. |
| <span id="statusroland--tempo"></span>`tempo` | integer | no | The system tempo in beats per minute. |

### status.commands

Clients request a change by patching the status subresource with the current `metadata.resourceVersion`.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="statuscommands--select"></span>`select` | [object](#statuscommandsselect) | no | Select a sound once. Changing sounds discards unsaved edits, just as the front panel does. A new command replaces the previous one. In a merge patch set every omitted target, including `part`, to `null` to clear any previous value. |

#### status.commands.select

Select a sound once. Changing sounds discards unsaved edits, just as the front panel does. A new command replaces the previous one. In a merge patch set every omitted target, including `part`, to `null` to clear any previous value.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="statuscommandsselect--id"></span>`id` | string | yes | A unique identifier for this request. The operator skips a request present at startup. |
| <span id="statuscommandsselect--at"></span>`at` | string | yes | When the client issued the command, in RFC 3339 format. A request from the future or at least five seconds old has expired. |
| <span id="statuscommandsselect--performance"></span>`performance` | [object](#statuscommandsselectperformance) | no | Switch to `Performance` mode and select a Performance. |
| <span id="statuscommandsselect--patch"></span>`patch` | [object](#statuscommandsselectpatch) | no | Select a patch for one part or switch to `Patch` mode. |
| <span id="statuscommandsselect--part"></span>`part` | integer | no | The part to change in the current Performance, from 1 to 16. Part 10 selects a rhythm set. Omit `part` to select a patch for the whole instrument. |

#### status.commands.select.performance

Switch to `Performance` mode and select a Performance.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="statuscommandsselectperformance--group"></span>`group` | string | yes | The bank, one of `USER`, `CARD`, `PR-A` or `PR-B`. |
| <span id="statuscommandsselectperformance--number"></span>`number` | integer | yes | The Performance's number in its bank, from 1 to 32. |

#### status.commands.select.patch

Select a patch for one part or switch to `Patch` mode.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="statuscommandsselectpatch--group"></span>`group` | string | yes | The bank, one of `USER`, `CARD`, `PR-A`, `PR-B`, `PR-C`, `GM`, `PR-E` or the name of an expansion board such as `SR-JV80-11`. |
| <span id="statuscommandsselectpatch--number"></span>`number` | integer | yes | The number in the bank, starting at 1. Internal banks hold up to 128 patches or two rhythm sets. An expansion board can have up to 255 sounds. |

### status.results

The latest outcome. The instrument's current sound can change after a command.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="statusresults--select"></span>`select` | [object](#statusresultsselect) | no | The result of a selection. A command can take effect even if a newer command replaces it before the operator writes its result. |

#### status.results.select

The result of a selection. A command can take effect even if a newer command replaces it before the operator writes its result.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="statusresultsselect--id"></span>`id` | string | yes | The `id` of the request that produced this result. |
| <span id="statusresultsselect--result"></span>`result` | string | yes | `Confirmed` means the instrument reported the requested sound. `Sent` means there was no return cable to confirm it. `Unchanged` means that sound was already selected. The operator declined a `Rejected` request. A `Failed` request may have changed the instrument. One of: `Confirmed`, `Sent`, `Unchanged`, `Rejected`, `Failed`. |
| <span id="statusresultsselect--reason"></span>`reason` | string | no | Why the operator reported this result. |

### status.conditions[]

`PortsFound` is `True` when all the declared ports match on one ready machine. Otherwise the reason is `InvalidSelector`, `NoMatch`, `SeveralMatches`, `DifferentMachines` or `NodeNotReady`. `Reachable` says whether the instrument answers. `Answered` means it reported its sound. `NoAnswer` means a request timed out. `DataRefused` means the instrument answered Identity but did not return sound data. `UnsupportedModel` means the driver cannot read this model. `ConnectFailed` means the router could not open a port. With no `midiOut`, `Reachable` is `Unknown` with the reason `NoReturnPort`.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="statusconditions--type"></span>`type` | string | yes | The condition's type, in CamelCase, such as PortsFound. It is the key of this list. Pattern: `^([a-z0-9]([-a-z0-9]*[a-z0-9])?(\.[a-z0-9]([-a-z0-9]*[a-z0-9])?)*/)?(([A-Za-z0-9][-A-Za-z0-9_.]*)?[A-Za-z0-9])$`. |
| <span id="statusconditions--status"></span>`status` | string | yes | The condition's status. True is the healthy status, and Unknown means the operator cannot tell yet. One of: `True`, `False`, `Unknown`. |
| <span id="statusconditions--observedgeneration"></span>`observedGeneration` | integer | no | The metadata.generation that this condition reflects. |
| <span id="statusconditions--reason"></span>`reason` | string | no | One CamelCase word for why the condition has this status, for a program to match on. Pattern: `^[A-Za-z]([A-Za-z0-9_,:]*[A-Za-z0-9_])?$`. |
| <span id="statusconditions--message"></span>`message` | string | no | The same reason, as a sentence for a person to read. |
| <span id="statusconditions--lasttransitiontime"></span>`lastTransitionTime` | string | yes | When the status last changed. A change of the reason or the message alone does not move it. |
