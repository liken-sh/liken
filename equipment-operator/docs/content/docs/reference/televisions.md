---
title: Television
weight: 16
toc: true
---

<!-- Generated from deploy/televisions-crd.yaml by crdref. Do not edit. -->

# `Television`

A TV on a CEC bus. You can [read and change TV power](/docs/guides/control-tv-power/) or declare the power state in `spec.power`. A CEC bus has at most one TV, and the TV is always at physical address `0.0.0.0` and logical address `0`, so `spec.cec.bus` identifies it. A CEC node workload is the pod of the `equipment-operator-cec` `DaemonSet` that runs one adapter of the bus. The command adapter is the first adapter in the `CECBus`'s `spec.adapters` with a current report, `Control` mode and a logical address. Its node workload handles `status.commands.power` without a display and applies `spec.power`. A `Display`'s adapter is the first adapter in `spec.adapters` that names that `Display` and is in `Control` with a logical address. Its node workload handles `show` and wake commands that name this display. Active Source carries the sender's physical address, and that adapter announces the `Display`'s physical address. When a `CECBus` in `Control` finds a TV and no `Television` names that bus, the operator creates a `Television` with the bus's name and the label `equipment.liken.sh/discovered`. To set its spec, apply your own `Television` with the bus's name. The object keeps the label, and the operator keeps the object while no other `Television` names the bus. When you create a `Television` with another name for the same bus, the operator deletes the discovered one. The operator manages only a labeled `Television` whose name is the bus's name, so a labeled `Television` with any other name is yours.

## spec

The protocol block and the power state you want. You write every field of the spec, and the operator writes none.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="spec--cec"></span>`cec` | [object](#speccec) | no | Controls the TV over a CEC bus. The command adapter's node workload reads the TV's power and sends it power commands. |
| <span id="spec--power"></span>`power` | string | no | The power state you want for the TV: `On` or `Standby`. Omit this field to control power only through direct commands. Quote `On` in YAML, as `power: "On"`, because kubectl reads a bare `On` as the boolean `true`, and the API server refuses it. The command adapter's node workload applies each `metadata.generation` once, so when a person turns the TV off with its own remote, the operator does not turn it back on. To apply the same value again, change the spec, for example by removing the field and adding it back. A new `Television` applies its `spec.power`, so a GitOps prune or a restore that deletes and creates the object applies it again. When several `Television` objects name one bus, only the one whose `InCharge` condition is `True` applies `spec.power`. When that one is deleted, the next one applies its `spec.power` once, as a new object does. The node workload reads the TV's power first, and sends nothing when the TV already reports the state. A TV reports its old state for a while after a command, so the node workload trusts the read only when it sent the TV no command in the last 15 seconds. For `On` it sends Image View On, which also asks the TV to show the sender's input, so the TV can switch to the adapter's `Display` as it wakes. For `Standby` it sends Standby to the TV alone. Then it reads the power every second. When 10 seconds pass and the TV reports neither the new state nor the change toward it (`ToOn` or `ToStandby`), it sends the command again. It sends at most three commands for one generation, and stops reading after 30 seconds. A new generation cancels the work on an older one. `status.powerGeneration` and the `PowerApplied` condition report the result. One of: `On`, `Standby`. |

### spec.cec

Controls the TV over a CEC bus. The command adapter's node workload reads the TV's power and sends it power commands.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="speccec--bus"></span>`bus` | string | yes | The name of the `CECBus` that the TV is on. The bus must be in `Control` for the operator to read the TV's power or send it commands, because an adapter in `Listen` sends nothing. |

## status

The TV's reports, direct commands from clients and the operator's response.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="status--cec"></span>`cec` | [object](#statuscec) | no | The TV's CEC identity, copied from the TV's entry in the `CECBus`'s `status.devices`. A field is absent until the TV reports it, and some TVs never report every field. For example, a TV can answer power status requests in standby and never answer Give OSD Name. |
| <span id="status--power"></span>`power` | string | no | The power status that the TV last reported: `On`, `Standby`, `ToOn`, or `ToStandby`. An adapter in `Control` sends Give Device Power Status when it joins the bus, to check a power change and for a direct `Read`. It can also ask a TV that announces itself if the adapter has no power reading yet. Some TVs switch inputs in response to unexpected messages, so the adapter avoids polling an idle TV. Between those reads, the operator updates the value from messages on the bus. A Report Power Status from the TV sets the reported value. A Standby to the TV or to all devices sets `Standby`. A Routing Change, a Set Stream Path, or a Request Active Source from the TV, or an Active Source from any device, sets `On`. An adapter receives only broadcasts and the messages sent to its own address. So when a person turns the TV on or off with the TV's own remote and the TV sends none of those messages, the value is out of date until the next read. [Request a fresh reading](/docs/guides/control-tv-power/) through `status.commands.power`. A TV in deep standby or an eco mode can stop answering. After two reads in a row with no answer, the field is absent and `Reachable` is `False`. After one missed answer, the field keeps the last value, because a TV can miss one answer while it wakes. The operator never reports `Standby` for a TV that did not answer. |
| <span id="status--activesource"></span>`activeSource` | string | no | The physical address in the last Active Source message on the bus. The operator reads it from the first adapter in the `CECBus`'s `spec.adapters` that has a current entry and has received an Active Source. CEC has no message that asks the TV which input it shows, and a TV that switches to its own apps or to an input without CEC sends nothing. So this field can differ from what the TV shows. |
| <span id="status--activedisplay"></span>`activeDisplay` | string | no | The `Display` whose physical address is `activeSource`, which is the machine output that the TV last switched to over CEC. The operator looks first at the `Display` objects that the `CECBus`'s `spec.adapters` name, then at the other `Display` objects on the adapters' machines, and takes the first by name when two match. The field is absent when `activeSource` is absent or when no `Display` has that address, for example when a streaming player or a game console is the active source. Like `activeSource`, it can differ from what the TV shows. |
| <span id="status--powergeneration"></span>`powerGeneration` | integer | no | The last `metadata.generation` whose `spec.power` the command adapter's node workload applied. The node workload applies `spec.power` only when the generation differs from this field, so a restart of the node workload does not apply a generation twice. |
| <span id="status--sources"></span>`sources` | [map\[string\]object](#statussources) | no | An application registers its video source under the name of a `Display` in `status.displays`. Keep the entry when the screen sleeps so the TV can request a wake. |
| <span id="status--requests"></span>`requests` | [map\[string\]object](#statusrequests) | no | The last screen request heard on the bus for each registered `Display`. Ignore the first list and handle each new ID once. |
| <span id="status--commands"></span>`commands` | [object](#statuscommands) | no | A client can [read and change TV power](/docs/guides/control-tv-power/). Use a merge patch on the status subresource with the current `metadata.resourceVersion`. |
| <span id="status--results"></span>`results` | [object](#statusresults) | no | The responding adapter's latest result for each direct command. |
| <span id="status--displays"></span>`displays` | [\[\]object](#statusdisplays) | no | The `Display` objects whose picture reaches this TV, sorted by physical address. While the bus is in `Control`, the operator lists each `Display` that an adapter of the `CECBus` names in `spec.adapters[].display` and that has a physical address from its EDID. That adapter announces the `Display`'s physical address on this bus, which places the picture in this HDMI tree. A `Display` that no adapter names is not listed, even on a machine with an adapter of the bus, because the machine's other outputs can go to another TV, and a physical address does not say which tree it belongs to. |
| <span id="status--conditions"></span>`conditions` | [\[\]object](#statusconditions) | no | `ControlReady=True` with reason `DirectControl` means this `Television` is in charge and a current adapter can send commands for each display. Check `observedGeneration` against `metadata.generation`. `NoSender` means a display has no adapter with a logical address. Other reasons are `AnotherInCharge`, `NoBus` and `Listening`. Check `Reachable` separately. A TV in standby can be silent even when the adapter is ready. `Reachable`: whether the TV answers Give Device Power Status on its `CECBus`. It is `True` with the reason `Answers` when it does. It is `Unknown` with `Listening` while the bus is in `Listen`, with `NotScanned` until the bus finishes a scan, and with `Stale` when an adapter's entry is out of date. It is `False` with `NoBus` when the `CECBus` does not exist, with `NotFound` when no adapter finds a TV, with `Stopped` when the node workload stopped and released the adapter, and with `NoPowerStatus` when the TV acknowledges logical address 0 and does not answer. `InCharge`: whether this `Television` represents the TV of its bus. When several `Television` objects name one bus, one that a person declared comes before the discovered one, and within each group the first by name comes first. The one in charge is `True` with the reason `InCharge`. Each other one is `False` with `AnotherInCharge`, and its message names the one in charge. `PowerApplied`: whether the TV reported the state that `spec.power` asked for. It is `True` with the reason `Confirmed` when the TV did, `False` with `Unconfirmed` when it did not, and `False` with `Refused` when the adapter could not send. The message gives the command that the node workload sent, how many times it sent it, and the power that the TV last reported. |

### status.cec

The TV's CEC identity, copied from the TV's entry in the `CECBus`'s `status.devices`. A field is absent until the TV reports it, and some TVs never report every field. For example, a TV can answer power status requests in standby and never answer Give OSD Name.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="statuscec--physicaladdress"></span>`physicalAddress` | string | no | The TV's physical address, always `0.0.0.0`. |
| <span id="statuscec--logicaladdress"></span>`logicalAddress` | integer | yes | The TV's logical address, always `0`. |
| <span id="statuscec--osdname"></span>`osdName` | string | no | The name that the TV reports, at most 14 characters. |
| <span id="statuscec--vendor"></span>`vendor` | string | no | The TV's IEEE OUI from its Device Vendor ID, as six hex digits. A Device Vendor ID of `000000` means no vendor, so the operator ignores it. The field keeps the last real vendor, or stays absent until the TV reports one. |
| <span id="statuscec--cecversion"></span>`cecVersion` | string | no | The CEC version that the TV reports, from `1.1` to `2.0`. |

### status.sources.*

An application registers its video source under the name of a `Display` in `status.displays`. Keep the entry when the screen sleeps so the TV can request a wake.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="statussources--ready"></span>`ready` | boolean | yes | Set to `true` when the screen can draw. The adapter also checks that a surface on this `Display` has a nonempty `region` and belongs to `claim` or `alternateClaim`. A source that loses its picture withdraws once if active. Clearing readiness together with Standby suppresses that withdrawal. |
| <span id="statussources--claim"></span>`claim` | string | no | The display claim as `namespace/name`, required when ready. Pattern: `^[^/]+/[^/]+$`. |
| <span id="statussources--alternateclaim"></span>`alternateClaim` | string | no | A second display claim as `namespace/name` that can supply the picture while the application switches between surfaces. Keep `claim` set while ready. Pattern: `^[^/]+/[^/]+$`. |

### status.requests.*

The last screen request heard on the bus for each registered `Display`. Ignore the first list and handle each new ID once.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="statusrequests--id"></span>`id` | string | yes | The unique identifier of this request. |
| <span id="statusrequests--at"></span>`at` | string | yes | When the adapter heard the request. |
| <span id="statusrequests--action"></span>`action` | string | yes | Whether the screen should wake or sleep. One of: `Wake`, `Sleep`. |
| <span id="statusrequests--cause"></span>`cause` | string | yes | The CEC message that prompted this request. One of: `SetStreamPath`, `Standby`. |

### status.commands

A client can [read and change TV power](/docs/guides/control-tv-power/). Use a merge patch on the status subresource with the current `metadata.resourceVersion`.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="statuscommands--show"></span>`show` | [object](#statuscommandsshow) | no | Bring a ready source to the front with Image View On and Active Source, even when the TV already reports On. A wake in progress already selects its input. |
| <span id="statuscommands--power"></span>`power` | [object](#statuscommandspower) | no | One request to the `Television` with `InCharge=True`. Each request replaces the previous one. An unapplied `spec.power` takes precedence. A direct request leaves `spec.power` and `status.powerGeneration` alone. |

#### status.commands.show

Bring a ready source to the front with Image View On and Active Source, even when the TV already reports On. A wake in progress already selects its input.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="statuscommandsshow--id"></span>`id` | string | yes | A fresh ID for each request. |
| <span id="statuscommandsshow--at"></span>`at` | string | yes | The issue time. The request expires after five seconds. |
| <span id="statuscommandsshow--display"></span>`display` | string | yes | The name of a ready `Display` in `status.displays`. |

#### status.commands.power

One request to the `Television` with `InCharge=True`. Each request replaces the previous one. An unapplied `spec.power` takes precedence. A direct request leaves `spec.power` and `status.powerGeneration` alone.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="statuscommandspower--id"></span>`id` | string | yes | A unique identifier for this request. The adapter skips the request it finds on startup, when it takes charge or when it needs a new list after a watch gap. |
| <span id="statuscommandspower--at"></span>`at` | string | yes | When the client issued the request, in RFC 3339 format. The request must start less than five seconds after this time. A future timestamp is invalid. |
| <span id="statuscommandspower--power"></span>`power` | string | yes | Use `Read` to ask the TV for its power state once. If a query is already in flight, the adapter shares its reply. For `On` and `Standby`, the adapter uses the same power sequence as for `spec.power`. When you omit `display`, Image View On can switch the TV's input even though the adapter sends neither Active Source nor System Audio Mode Request. One of: `Read`, `On`, `Standby`. |
| <span id="statuscommandspower--display"></span>`display` | string | no | For `On`, the name of the `Display` to select. Its adapter can turn on the TV before the screen can draw. It waits up to two minutes from the request for a ready picture before claiming the input. |

### status.results

The responding adapter's latest result for each direct command.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="statusresults--show"></span>`show` | [object](#statusresultsshow) | no | The latest result of selecting a display. |
| <span id="statusresults--power"></span>`power` | [object](#statusresultspower) | no | The latest result for `status.commands.power`. An interrupted request can take effect without a final result. |

#### status.results.show

The latest result of selecting a display.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="statusresultsshow--id"></span>`id` | string | yes | The ID from `status.commands.show`. |
| <span id="statusresultsshow--result"></span>`result` | string | yes | The adapter writes `Started` before sending and `Sent` when the kernel reports success for both messages. The TV can still show another input. A wake already in progress gives `Unchanged`. One of: `Started`, `Sent`, `Unchanged`, `Rejected`, `Failed`. |
| <span id="statusresultsshow--reason"></span>`reason` | string | no | Why the adapter reported this result. |

#### status.results.power

The latest result for `status.commands.power`. An interrupted request can take effect without a final result.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="statusresultspower--id"></span>`id` | string | yes | The `id` of the request this result describes. |
| <span id="statusresultspower--result"></span>`result` | string | yes | The adapter records `Started` before sending. `Sent` means the TV answered a read or confirmed the requested state after a power command. `Unchanged` means it already reported that state. `Rejected` means the adapter declined the request. After `Failed`, the TV may still have changed state. One of: `Started`, `Sent`, `Unchanged`, `Rejected`, `Failed`. |
| <span id="statusresultspower--reason"></span>`reason` | string | no | Why the adapter reported this result. See [Control TV power](/docs/guides/control-tv-power/). |
| <span id="statusresultspower--power"></span>`power` | string | no | The TV's reply to this request, when available. `ToOn` and `ToStandby` mean the TV is still changing state. A failed read never copies an older value from `status.power`. One of: `On`, `Standby`, `ToOn`, `ToStandby`. |

### status.displays[]

The `Display` objects whose picture reaches this TV, sorted by physical address. While the bus is in `Control`, the operator lists each `Display` that an adapter of the `CECBus` names in `spec.adapters[].display` and that has a physical address from its EDID. That adapter announces the `Display`'s physical address on this bus, which places the picture in this HDMI tree. A `Display` that no adapter names is not listed, even on a machine with an adapter of the bus, because the machine's other outputs can go to another TV, and a physical address does not say which tree it belongs to.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="statusdisplays--name"></span>`name` | string | yes | The name of the `Display`. |
| <span id="statusdisplays--physicaladdress"></span>`physicalAddress` | string | yes | The `Display`'s physical address from `display-operator`, in dotted form such as `1.3.0.0`. |
| <span id="statusdisplays--via"></span>`via` | [object](#statusdisplaysvia) | no | The `Receiver` that the picture passes through on its way to the TV. The operator sets it when the `CECBus` has an audio system whose physical address is above the `Display`'s, and a `Receiver` has an input whose machine is the `Display`'s machine and whose monitor is this `Display`. When several `Receiver` objects match, it takes the first by name. For example, an audio system at `1.0.0.0` is above a `Display` at `1.3.0.0` and not above one at `2.0.0.0`. The field is absent when no audio system is on the path, for example when a `Receiver`'s optical input carries the sound of a `Display` that connects straight to the TV. A wake that names this display asks this receiver for System Audio Mode. |

#### status.displays[].via

The `Receiver` that the picture passes through on its way to the TV. The operator sets it when the `CECBus` has an audio system whose physical address is above the `Display`'s, and a `Receiver` has an input whose machine is the `Display`'s machine and whose monitor is this `Display`. When several `Receiver` objects match, it takes the first by name. For example, an audio system at `1.0.0.0` is above a `Display` at `1.3.0.0` and not above one at `2.0.0.0`. The field is absent when no audio system is on the path, for example when a `Receiver`'s optical input carries the sound of a `Display` that connects straight to the TV. A wake that names this display asks this receiver for System Audio Mode.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="statusdisplaysvia--kind"></span>`kind` | string | yes | The kind of the object, always `Receiver`. |
| <span id="statusdisplaysvia--name"></span>`name` | string | yes | The name of the object. |

### status.conditions[]

`ControlReady=True` with reason `DirectControl` means this `Television` is in charge and a current adapter can send commands for each display. Check `observedGeneration` against `metadata.generation`. `NoSender` means a display has no adapter with a logical address. Other reasons are `AnotherInCharge`, `NoBus` and `Listening`. Check `Reachable` separately. A TV in standby can be silent even when the adapter is ready. `Reachable`: whether the TV answers Give Device Power Status on its `CECBus`. It is `True` with the reason `Answers` when it does. It is `Unknown` with `Listening` while the bus is in `Listen`, with `NotScanned` until the bus finishes a scan, and with `Stale` when an adapter's entry is out of date. It is `False` with `NoBus` when the `CECBus` does not exist, with `NotFound` when no adapter finds a TV, with `Stopped` when the node workload stopped and released the adapter, and with `NoPowerStatus` when the TV acknowledges logical address 0 and does not answer. `InCharge`: whether this `Television` represents the TV of its bus. When several `Television` objects name one bus, one that a person declared comes before the discovered one, and within each group the first by name comes first. The one in charge is `True` with the reason `InCharge`. Each other one is `False` with `AnotherInCharge`, and its message names the one in charge. `PowerApplied`: whether the TV reported the state that `spec.power` asked for. It is `True` with the reason `Confirmed` when the TV did, `False` with `Unconfirmed` when it did not, and `False` with `Refused` when the adapter could not send. The message gives the command that the node workload sent, how many times it sent it, and the power that the TV last reported.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="statusconditions--type"></span>`type` | string | yes |  |
| <span id="statusconditions--status"></span>`status` | string | yes | One of: `True`, `False`, `Unknown`. |
| <span id="statusconditions--observedgeneration"></span>`observedGeneration` | integer | no |  |
| <span id="statusconditions--reason"></span>`reason` | string | no |  |
| <span id="statusconditions--message"></span>`message` | string | no |  |
| <span id="statusconditions--lasttransitiontime"></span>`lastTransitionTime` | string | yes |  |
