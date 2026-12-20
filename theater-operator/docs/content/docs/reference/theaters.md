---
title: Theater
weight: 10
toc: true
---

<!-- Generated from deploy/theaters-crd.yaml by crdref. Do not edit. -->

# `Theater`

A Theater connects one player to a receiver and, optionally, a television.

## spec

The equipment to use for playback, when to wake it and where to send volume changes.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="spec--mode"></span>`mode` | string | no | In Observe the operator reports what it would do. In Control it can send commands once the player and devices agree to the handoff. Changing modes does not replay past presses. One of: `Observe`, `Control`. Default: `Observe`. |
| <span id="spec--playerref"></span>`playerRef` | [object](#specplayerref) | yes | The Player in this namespace that owns the screen. |
| <span id="spec--controlref"></span>`controlRef` | [object](#speccontrolref) | yes | The PlayerControl in this namespace that names the same Player. |
| <span id="spec--receiverref"></span>`receiverRef` | [object](#specreceiverref) | yes | The cluster-wide Receiver that carries the picture or sound. |
| <span id="spec--televisionref"></span>`televisionRef` | [object](#spectelevisionref) | no | The cluster-wide Television in charge of the CEC bus. |
| <span id="spec--displayref"></span>`displayRef` | [object](#specdisplayref) | no | The cluster-wide Display through which the TV sees this screen. |
| <span id="spec--input"></span>`input` | string | yes | The receiver input wired to the player's machine and monitor. Its sound mode applies too. |
| <span id="spec--wake"></span>`wake` | [object](#specwake) | no | The order in which the operator wakes the receiver and TV in `Control` mode. |
| <span id="spec--volume"></span>`volume` | [object](#specvolume) | no | Where to send volume changes. Omit this to use the receiver and show the level on the player. |

### spec.playerRef

The Player in this namespace that owns the screen.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="specplayerref--name"></span>`name` | string | yes | The resource name. |

### spec.controlRef

The PlayerControl in this namespace that names the same Player.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="speccontrolref--name"></span>`name` | string | yes | The resource name. |

### spec.receiverRef

The cluster-wide Receiver that carries the picture or sound.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="specreceiverref--name"></span>`name` | string | yes | The resource name. |

### spec.televisionRef

The cluster-wide Television in charge of the CEC bus.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="spectelevisionref--name"></span>`name` | string | yes | The resource name. |

### spec.displayRef

The cluster-wide Display through which the TV sees this screen.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="specdisplayref--name"></span>`name` | string | yes | The resource name. |

### spec.wake

The order in which the operator wakes the receiver and TV in `Control` mode.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="specwake--strategy"></span>`strategy` | string | no | With `Parallel`, the operator asks both devices to wake together. With `ReceiverFirst`, the room must have a TV. The operator waits for the receiver's main zone to report power `On` and the input in `spec.input`. The total wait before requesting TV power is at most eight seconds, including the settling time. One of: `Parallel`, `ReceiverFirst`. Default: `Parallel`. |
| <span id="specwake--settleseconds"></span>`settleSeconds` | integer | no | Only for `ReceiverFirst`. Allow 0 through 5 seconds for HDMI to settle after the receiver confirms the input and power. The operator waits 3 seconds by default and skips the delay if the receiver is already on and set to that input. |

### spec.volume

Where to send volume changes. Omit this to use the receiver and show the level on the player.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="specvolume--target"></span>`target` | string | no | Choose Sinks to adjust decoded audio at the player's speakers instead of the receiver. One of: `Receiver`, `Sinks`. Default: `Receiver`. |
| <span id="specvolume--max"></span>`max` | number | no | Ceiling in receiver units. Supply this when the receiver reports no maximum. |
| <span id="specvolume--step"></span>`step` | number | no | Change in receiver units for one press. Default: `1`. |
| <span id="specvolume--indicator"></span>`indicator` | string | no | Choose External when the receiver draws its own volume bar. One of: `Player`, `External`. Default: `Player`. |

## status

What the leader observed, requested and heard back.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="status--observedgeneration"></span>`observedGeneration` | integer | no | The generation of the Theater the leader last processed. |
| <span id="status--binding"></span>`binding` | [object](#statusbinding) | no | The identities the operator holds until it clears provider and source reports. |
| <span id="status--comparison"></span>`comparison` | [object](#statuscomparison) | no | How the last decision compares with legacy control. |
| <span id="status--observed"></span>`observed` | [object](#statusobserved) | no | Latest reports from the equipment. |
| <span id="status--commands"></span>`commands` | [object](#statuscommands) | no | Last request of each kind. Only a result with the same ID belongs to that request. |
| <span id="status--conditions"></span>`conditions` | [\[\]object](#statusconditions) | no | Ready reports whether the room can run in its chosen mode. Observing confirms that the leader has released control. Check observedGeneration before continuing a handoff. |

### status.binding

The identities the operator holds until it clears provider and source reports.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="statusbinding--session"></span>`session` | string | no | The player's session when the leader took control. |
| <span id="statusbinding--player"></span>`player` | [object](#statusbindingplayer) | no | The bound Player. |
| <span id="statusbinding--control"></span>`control` | [object](#statusbindingcontrol) | no | The bound PlayerControl. |
| <span id="statusbinding--receiver"></span>`receiver` | [object](#statusbindingreceiver) | no | The bound Receiver. |
| <span id="statusbinding--television"></span>`television` | [object](#statusbindingtelevision) | no | The bound Television. |
| <span id="statusbinding--display"></span>`display` | [object](#statusbindingdisplay) | no | The bound Display. |

#### status.binding.player

The bound Player.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="statusbindingplayer--name"></span>`name` | string | no | Name at the time of binding. |
| <span id="statusbindingplayer--uid"></span>`uid` | string | no | UID that distinguishes the original object from a replacement. |

#### status.binding.control

The bound PlayerControl.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="statusbindingcontrol--name"></span>`name` | string | no | Name at the time of binding. |
| <span id="statusbindingcontrol--uid"></span>`uid` | string | no | UID that distinguishes the original object from a replacement. |

#### status.binding.receiver

The bound Receiver.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="statusbindingreceiver--name"></span>`name` | string | no | Name at the time of binding. |
| <span id="statusbindingreceiver--uid"></span>`uid` | string | no | UID that distinguishes the original object from a replacement. |

#### status.binding.television

The bound Television.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="statusbindingtelevision--name"></span>`name` | string | no | Name at the time of binding. |
| <span id="statusbindingtelevision--uid"></span>`uid` | string | no | UID that distinguishes the original object from a replacement. |

#### status.binding.display

The bound Display.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="statusbindingdisplay--name"></span>`name` | string | no | Name at the time of binding. |
| <span id="statusbindingdisplay--uid"></span>`uid` | string | no | UID that distinguishes the original object from a replacement. |

### status.comparison

How the last decision compares with legacy control.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="statuscomparison--trigger"></span>`trigger` | string | no | What prompted the decision. |
| <span id="statuscomparison--legacy"></span>`legacy` | string | no | The action inferred from a legacy session. |
| <span id="statuscomparison--proposed"></span>`proposed` | string | no | What this room would ask the equipment to do. |
| <span id="statuscomparison--verdict"></span>`verdict` | string | no | Unknown means evidence is missing. A match cannot confirm a visible picture. One of: `Match`, `Mismatch`, `Unknown`. |
| <span id="statuscomparison--lastmismatch"></span>`lastMismatch` | string | no | The most recent disagreement, kept through later matches. |

### status.observed

Latest reports from the equipment.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="statusobserved--receiverpower"></span>`receiverPower` | string | no | Power of the main zone. |
| <span id="statusobserved--input"></span>`input` | string | no | Input selected in the main zone. |
| <span id="statusobserved--televisionpower"></span>`televisionPower` | string | no | Power state reported by the TV. |
| <span id="statusobserved--activedisplay"></span>`activeDisplay` | string | no | Display that CEC reports as active. |

### status.commands

Last request of each kind. Only a result with the same ID belongs to that request.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="statuscommands--route"></span>`route` | [object](#statuscommandsroute) | no | Receiver power, input and sound mode. |
| <span id="statuscommands--power"></span>`power` | [object](#statuscommandspower) | no | TV power or a request to read it. |
| <span id="statuscommands--show"></span>`show` | [object](#statuscommandsshow) | no | TV source selection. |
| <span id="statuscommands--volume"></span>`volume` | [object](#statuscommandsvolume) | no | Receiver volume and mute. |

#### status.commands.route

Receiver power, input and sound mode.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="statuscommandsroute--id"></span>`id` | string | no | Request identifier. |
| <span id="statuscommandsroute--at"></span>`at` | string | no | Time of issue. |
| <span id="statuscommandsroute--power"></span>`power` | string | no | Requested power action. |
| <span id="statuscommandsroute--input"></span>`input` | string | no | Requested receiver input. |
| <span id="statuscommandsroute--soundmode"></span>`soundMode` | string | no | Requested receiver sound mode. |
| <span id="statuscommandsroute--result"></span>`result` | string | no | Matching equipment result if available. |
| <span id="statuscommandsroute--reason"></span>`reason` | string | no | Reason given by the driver. |

#### status.commands.power

TV power or a request to read it.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="statuscommandspower--id"></span>`id` | string | no | Request identifier. |
| <span id="statuscommandspower--at"></span>`at` | string | no | Time of issue. |
| <span id="statuscommandspower--power"></span>`power` | string | no | Requested power action. |
| <span id="statuscommandspower--display"></span>`display` | string | no | Requested display. |
| <span id="statuscommandspower--result"></span>`result` | string | no | Matching equipment result if available. |
| <span id="statuscommandspower--reason"></span>`reason` | string | no | Reason given by the driver. |

#### status.commands.show

TV source selection.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="statuscommandsshow--id"></span>`id` | string | no | Request identifier. |
| <span id="statuscommandsshow--at"></span>`at` | string | no | Time of issue. |
| <span id="statuscommandsshow--display"></span>`display` | string | no | Requested display. |
| <span id="statuscommandsshow--result"></span>`result` | string | no | Matching equipment result if available. |
| <span id="statuscommandsshow--reason"></span>`reason` | string | no | Reason given by the driver. |

#### status.commands.volume

Receiver volume and mute.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="statuscommandsvolume--id"></span>`id` | string | no | Request identifier. |
| <span id="statuscommandsvolume--at"></span>`at` | string | no | Time of issue. |
| <span id="statuscommandsvolume--result"></span>`result` | string | no | Matching equipment result if available. |
| <span id="statuscommandsvolume--reason"></span>`reason` | string | no | Reason given by the driver. |

### status.conditions[]

Ready reports whether the room can run in its chosen mode. Observing confirms that the leader has released control. Check observedGeneration before continuing a handoff.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="statusconditions--type"></span>`type` | string | yes | The condition's name. |
| <span id="statusconditions--status"></span>`status` | string | yes | Whether the condition is true. One of: `True`, `False`, `Unknown`. |
| <span id="statusconditions--reason"></span>`reason` | string | yes | A one-word reason for the status. |
| <span id="statusconditions--message"></span>`message` | string | no | The reason for the status, in a sentence for a person to read. |
| <span id="statusconditions--observedgeneration"></span>`observedGeneration` | integer | no | The `metadata.generation` of the Theater that the condition was set for. |
| <span id="statusconditions--lasttransitiontime"></span>`lastTransitionTime` | string | yes | When the status last changed. |
