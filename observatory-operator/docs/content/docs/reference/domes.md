---
title: Dome
weight: 165
toc: true
---

<!-- Generated from deploy/domes-crd.yaml by crdref. Do not edit. -->

# `Dome`

A `Dome` is the observatory's dome or roll-off roof: an INDI device that serves `DOME_INTERFACE`. It runs on the observatory's own INDI server.

## spec

One dome or roll-off roof, with INDI's `DOME_INTERFACE`. While an `Observatory` has a dome, the dome does not park while a mount of the observatory is unparked, a mount does not unpark while the dome is parked, and the shutter closes when the dome parks and opens when it unparks. A `state` action sets the shutter too.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="spec--observatory"></span>`observatory` | string | no | The name of the `Observatory` that the device belongs to. The device runs on the observatory's own INDI server. Optional. With no `observatory`, the device is not installed, and the operator creates nothing for it. Pattern: `^[a-z0-9]([-a-z0-9.]*[a-z0-9])?$`. |
| <span id="spec--driver"></span>`driver` | [object](#specdriver) | no | The INDI driver that runs the device. With no `image`, the operator runs the image that the `indi` build lists for the driver, so `name` must then be an INDI driver that the image holds, such as `indi_simulator_ccd`. Set `driver` or `device`, not both. |
| <span id="spec--device"></span>`device` | [object](#specdevice) | no | The resource whose driver serves this device, in place of a driver of its own. INDI puts every interface of one driver on one device, so a camera with a built-in filter wheel serves a `FilterWheel`, and a flat panel with a motorized cover serves a `DustCap`. The resource it names runs the driver, holds the pod, the claim, and the power, and must be on the same INDI server. The operator connects that device before this one's activation, and runs this one's deactivation before that device stops. Set `driver` or `device`, not both. The field cannot change, and a resource that runs a driver cannot gain it: delete the resource and create it again to move it to another device. |
| <span id="spec--power"></span>`power` | [object](#specpower) | no | The `Switch` output that powers the device. Activation switches the output on before the device's pod starts, and deactivation switches it off after the pod stops. Optional. With no power, a person powers the device on and off by hand. |
| <span id="spec--claim"></span>`claim` | object | no | A `ResourceClaimSpec` of the `resource.k8s.io` API, for real hardware. The operator creates a `ResourceClaimTemplate` from it, and each of the device's pods makes its own `ResourceClaim` from the template. The API server validates it when the operator creates the template. Optional. A simulator needs no claim. |
| <span id="spec--speed"></span>`speed` | number | no | The speed of the dome's rotation, in revolutions per minute. The operator writes it to `DOME_SPEED` once, in the `Configure` step of each reservation. Optional. |
| <span id="spec--presets"></span>`presets` | [object](#specpresets) | no | Three azimuths, in degrees, that `gotoPreset` turns the dome to. The operator writes it to `Presets` once, in the `Configure` step of each reservation. Optional. |
| <span id="spec--autosync"></span>`autoSync` | string | no | Whether the dome follows the mount, so the shutter stays in front of the telescope. The operator writes it to `DOME_AUTOSYNC` once, in the `Configure` step of each reservation. Optional. One of: `DOME_AUTOSYNC_ENABLE`, `DOME_AUTOSYNC_DISABLE`. |
| <span id="spec--otaside"></span>`otaSide` | string | no | Which side of the pier the driver takes the telescope to be on: east, west, from the mount, from the hour angle, or none. The operator writes it to `DM_OTA_SIDE` once, in the `Configure` step of each reservation. Optional. One of: `DM_OTA_SIDE_EAST`, `DM_OTA_SIDE_WEST`, `DM_OTA_SIDE_MOUNT`, `DM_OTA_SIDE_HA`, `DM_OTA_SIDE_IGNORE`. |
| <span id="spec--autosyncthreshold"></span>`autoSyncThreshold` | number | no | How far, in degrees, the shutter can be from where the telescope points before the dome turns to follow it. The operator writes it to `DOME_PARAMS` once, in the `Configure` step of each reservation. Optional. |
| <span id="spec--measurements"></span>`measurements` | [object](#specmeasurements) | no | The dome's geometry, in meters, which the driver needs to turn the shutter to where the telescope points. The operator writes it to `DOME_MEASUREMENTS` once, in the `Configure` step of each reservation. Optional. |
| <span id="spec--parkposition"></span>`parkPosition` | number | no | The azimuth that the dome parks at, in degrees. The operator writes it to `DOME_PARK_POSITION` once, in the `Configure` step of each reservation. Optional. |
| <span id="spec--backlash"></span>`backlash` | string | no | Whether the driver corrects the backlash of the dome's motor. The operator writes it to `DOME_BACKLASH_TOGGLE` once, in the `Configure` step of each reservation. Optional. One of: `INDI_ENABLED`, `INDI_DISABLED`. |
| <span id="spec--backlashsteps"></span>`backlashSteps` | number | no | The backlash of the dome's motor, in steps. The operator writes it to `DOME_BACKLASH_STEPS` once, in the `Configure` step of each reservation. Optional. |
| <span id="spec--joystick"></span>`joystick` | string | no | Whether the driver moves the dome from a joystick. The operator writes it to `USEJOYSTICK` once, in the `Configure` step of each reservation. Optional. One of: `ENABLE`, `DISABLE`. |
| <span id="spec--requires"></span>`requires` | [\[\]object](#specrequires) | no | The conditions that must hold before a `Reservation`'s session starts this resource, as a pod's `readinessGates` hold a pod. A person's `SetUp`, or a `WeatherStation`'s `Safe`, keeps the equipment off until it holds. The requirements of the `Observatory` and of the devices on its server hold the `Wait` step, so they cannot name a condition that only a device on that server reports. The requirements of the `Telescope` and of its devices hold the `Requires` step, after `StartSite` and before `PowerOn`. The step's message names each condition it waits for. A reservation that still waits when the night ends is released with the telescope's equipment off. A night ends at astronomical dawn. A night with none ends at the first of nautical dawn, civil dawn, and sunrise that it has, and otherwise at solar noon. A requirement gates only the start: a condition that turns `False` later changes nothing, and a trigger acts on it. Optional. |
| <span id="spec--activation"></span>`activation` | [\[\]object](#specactivation) | no | The actions that run, in order, as this resource's `Telescope` or `Observatory` turns `Active`, while every device is still connected. For a `Telescope` or an `Observatory`, that is the resource itself. The `Reservation`'s `Activation` step waits for them. Each action is a target state, so a run that an operator restart interrupted runs again each action that is not `Done`. Optional. |
| <span id="spec--deactivation"></span>`deactivation` | [\[\]object](#specdeactivation) | no | The actions that run, in order, as this resource's `Telescope` or `Observatory` stops being `Active`, while every device is still connected. For a `Telescope` or an `Observatory`, that is the resource itself. The `Reservation`'s `Deactivation` step waits for them. Each action is a target state, so a run that an operator restart interrupted runs again each action that is not `Done`. Optional. |
| <span id="spec--triggers"></span>`triggers` | [\[\]object](#spectriggers) | no | Triggers on conditions. Each one runs its actions once for each transition of its condition to the status it names, while the resource is active: from when its activation is done until its deactivation begins. A condition that holds when the activation ends runs then. A run that began runs to its end, unless the resource's deactivation begins, and a resource runs one procedure at a time. Optional. |

### spec.driver

The INDI driver that runs the device. With no `image`, the operator runs the image that the `indi` build lists for the driver, so `name` must then be an INDI driver that the image holds, such as `indi_simulator_ccd`. Set `driver` or `device`, not both.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="specdriver--name"></span>`name` | string | yes | The driver's executable, such as `indi_simulator_ccd`. The device's pod runs it under `socat`, so the name holds no path, no space, no comma, and no colon. Pattern: `^[A-Za-z0-9_][A-Za-z0-9_.+-]*$`. |
| <span id="specdriver--image"></span>`image` | string | no | The container image that holds the driver, used as written. The image must hold `/usr/bin/socat` and the driver on `PATH`, and must run as user 1000 with a read-only root filesystem and a writable `/tmp`. An image built `FROM ghcr.io/liken-sh/indi` meets all three. Optional. |

### spec.device

The resource whose driver serves this device, in place of a driver of its own. INDI puts every interface of one driver on one device, so a camera with a built-in filter wheel serves a `FilterWheel`, and a flat panel with a motorized cover serves a `DustCap`. The resource it names runs the driver, holds the pod, the claim, and the power, and must be on the same INDI server. The operator connects that device before this one's activation, and runs this one's deactivation before that device stops. Set `driver` or `device`, not both. The field cannot change, and a resource that runs a driver cannot gain it: delete the resource and create it again to move it to another device.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="specdevice--kind"></span>`kind` | string | yes | The kind of the resource that runs the driver, such as `Camera`. One of: `Mount`, `Camera`, `FilterWheel`, `Focuser`, `Rotator`, `DustCap`, `FlatPanel`, `PolarAligner`, `GPS`, `Dome`, `WeatherStation`, `Switch`, `Receiver`. |
| <span id="specdevice--name"></span>`name` | string | yes | The name of that resource in this namespace. Pattern: `^[a-z0-9]([-a-z0-9.]*[a-z0-9])?$`. |

### spec.power

The `Switch` output that powers the device. Activation switches the output on before the device's pod starts, and deactivation switches it off after the pod stops. Optional. With no power, a person powers the device on and off by hand.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="specpower--switch"></span>`switch` | string | yes | The name of a `Switch` in this namespace. Pattern: `^[a-z0-9]([-a-z0-9.]*[a-z0-9])?$`. |
| <span id="specpower--output"></span>`output` | integer | yes | The number of the output, from 1, as the driver numbers `DIGITAL_OUTPUT_1`. |

### spec.presets

Three azimuths, in degrees, that `gotoPreset` turns the dome to. The operator writes it to `Presets` once, in the `Configure` step of each reservation. Optional.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="specpresets--preset1"></span>`preset1` | number | no | The first azimuth, in degrees. The member is `Preset 1`. |
| <span id="specpresets--preset2"></span>`preset2` | number | no | The second azimuth, in degrees. The member is `Preset 2`. |
| <span id="specpresets--preset3"></span>`preset3` | number | no | The third azimuth, in degrees. The member is `Preset 3`. |

### spec.measurements

The dome's geometry, in meters, which the driver needs to turn the shutter to where the telescope points. The operator writes it to `DOME_MEASUREMENTS` once, in the `Configure` step of each reservation. Optional.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="specmeasurements--radius"></span>`radius` | number | no | The radius of the dome, in meters. The member is `DM_DOME_RADIUS`. |
| <span id="specmeasurements--shutterwidth"></span>`shutterWidth` | number | no | The width of the shutter's opening, in meters. The member is `DM_SHUTTER_WIDTH`. |
| <span id="specmeasurements--northdisplacement"></span>`northDisplacement` | number | no | How far the mount's axes are north of the dome's center, in meters. The member is `DM_NORTH_DISPLACEMENT`. |
| <span id="specmeasurements--eastdisplacement"></span>`eastDisplacement` | number | no | How far the mount's axes are east of the dome's center, in meters. The member is `DM_EAST_DISPLACEMENT`. |
| <span id="specmeasurements--updisplacement"></span>`upDisplacement` | number | no | How far the mount's axes are above the dome's center, in meters. The member is `DM_UP_DISPLACEMENT`. |
| <span id="specmeasurements--otaoffset"></span>`otaOffset` | number | no | How far the optical tube's axis is from the mount's axes, in meters. The member is `DM_OTA_OFFSET`. |

### spec.requires[]

One condition, and the status it must have.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="specrequires--kind"></span>`kind` | string | no | The kind of the resource whose condition it reads. With no `kind`, the condition is the resource's own. A `kind` of `Observatory` or `Telescope` with no `name` means the resource's own observatory or telescope. One of: `Observatory`, `Telescope`, `OpticalTube`, `OpticalTrain`, `Mount`, `Camera`, `FilterWheel`, `Focuser`, `Rotator`, `DustCap`, `FlatPanel`, `PolarAligner`, `GPS`, `Dome`, `WeatherStation`, `Switch`, `Receiver`, `Guider`. |
| <span id="specrequires--name"></span>`name` | string | no | The name of the resource, in this namespace. A device kind needs a name. Pattern: `^[a-z0-9]([-a-z0-9.]*[a-z0-9])?$`. |
| <span id="specrequires--type"></span>`type` | string | yes | The condition's type, such as `Safe`, `Parked`, or `SetUp`. |
| <span id="specrequires--status"></span>`status` | string | no | The status that the condition must have: `True`, `False`, or `Unknown`. The default is `True`. One of: `True`, `False`, `Unknown`. |

### spec.activation[]

One action, which names exactly one of `state`, `job`, and `notify`.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="specactivation--state"></span>`state` | string | no | The park to reach: `Parked` or `Unparked`, written to `DOME_PARK`. A park that the driver reports already is not sent again. The shutter follows: after the park, the operator writes `SHUTTER_CLOSE` or `SHUTTER_OPEN` to `DOME_SHUTTER` when the shutter is not there already, because the driver moves the shutter only when the park state changes. The default timeout is 10 minutes. One of: `Parked`, `Unparked`. |
| <span id="specactivation--job"></span>`job` | [object](#specactivationjob) | no | A container that the operator runs once as a Kubernetes `Job` in the resource's namespace, for what no other action does, such as switching a dew heater's relay or posting to a webhook. The resource owns the `Job`. The action is `Done` when the `Job` succeeds, and `Failed` with the `Job`'s reason and message when it fails. The `Job` does not run a pod again that failed itself. It runs its pod again when the kubelet ends the pod for a disruption of the node, such as an eviction. Its `activeDeadlineSeconds` is the action's timeout. Kubernetes deletes it an hour after it ends. The environment adds `LIKEN_OBSERVATORY`, `LIKEN_TELESCOPE` for a resource of a telescope, `LIKEN_RESOURCE` such as `Dome/lab`, `LIKEN_TRIGGER` such as `activation` or `triggers[0]`, and `INDI_HOST` and `INDI_PORT` of the resource's INDI server. The container runs as user 1000 with no capabilities, on a read-only root filesystem with a writable `/tmp`. The default timeout is 10 minutes. |
| <span id="specactivation--timeout"></span>`timeout` | string | no | How long the action may take, its waits for `requires` and `after` included, as a duration such as `20m`. An action that passes it fails. A move whose driver sends no answer at all fails 5 minutes after it was sent, also when the timeout is longer. Optional. Each action has a default. |
| <span id="specactivation--requires"></span>`requires` | [\[\]object](#specactivationrequires) | no | The conditions that must hold before the action runs. The operator waits for each one until the action's timeout. An action that opens, unparks, or starts something stops waiting, and fails, as soon as a run that can park or close the equipment waits for this one. While the operator doesn't know when the night ends, a `SetUp` with no `setUpUntil` doesn't count for an action that opens or unparks, for any action of an activation except `Parked` and `Closed`, and for a trigger's `job` whose `when` names the status `True`. A `job` runs without that wait when `when` names `MoveStopped`, `AttentionNeeded`, or `Parked`, because these can be a reason to close a roof. A `Reservation` waits in `Wait` or `Requires`, before it moves anything, while an activation's action requires such a `SetUp`. The conditions bind only the actions that the operator runs: a move that a person makes in KStars is stopped only by the drivers' park locks. |
| <span id="specactivation--notify"></span>`notify` | string | no | A request to a person, such as `Cover the telescope and carry it in`, for what no driver can do. The resource's `AttentionNeeded` condition turns `True` with the text as its message, and its transition posts a Warning `Event`. The action is `Done` at once and never waits for the person. `AttentionNeeded` turns `False` at the start of the resource's next activation, or when a person writes the resource's `SetUp` condition after the request. |
| <span id="specactivation--after"></span>`after` | [\[\]object](#specactivationafter) | no | The resources whose runs for the same event must end before the action runs: the same lifecycle step, or the same transition of the same condition. A resource with no such run is not waited for. A resource in a later tier of the tree is waited for until the action's timeout, and the action then fails. An action that opens, unparks, or starts something gives up this wait too when a run that can park or close the equipment waits for its run. |

#### spec.activation[].job

A container that the operator runs once as a Kubernetes `Job` in the resource's namespace, for what no other action does, such as switching a dew heater's relay or posting to a webhook. The resource owns the `Job`. The action is `Done` when the `Job` succeeds, and `Failed` with the `Job`'s reason and message when it fails. The `Job` does not run a pod again that failed itself. It runs its pod again when the kubelet ends the pod for a disruption of the node, such as an eviction. Its `activeDeadlineSeconds` is the action's timeout. Kubernetes deletes it an hour after it ends. The environment adds `LIKEN_OBSERVATORY`, `LIKEN_TELESCOPE` for a resource of a telescope, `LIKEN_RESOURCE` such as `Dome/lab`, `LIKEN_TRIGGER` such as `activation` or `triggers[0]`, and `INDI_HOST` and `INDI_PORT` of the resource's INDI server. The container runs as user 1000 with no capabilities, on a read-only root filesystem with a writable `/tmp`. The default timeout is 10 minutes.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="specactivationjob--image"></span>`image` | string | yes | The container image, used as written, such as `busybox:1.38.0`. |
| <span id="specactivationjob--command"></span>`command` | []string | no | The command that replaces the image's entrypoint, as a container's `command` does. Optional. |
| <span id="specactivationjob--args"></span>`args` | []string | no | The arguments of the command, as a container's `args` are. Optional. |
| <span id="specactivationjob--env"></span>`env` | [\[\]object](#specactivationjobenv) | no | Variables that the operator adds to the container's environment before its own, as `{name, value}`. A variable that has the name of one of the operator's own is replaced by the operator's. Optional. |

#### spec.activation[].job.env[]

One variable.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="specactivationjobenv--name"></span>`name` | string | yes | The variable's name, such as `RELAY_URL`. Pattern: `^[-._a-zA-Z][-._a-zA-Z0-9]*$`. |
| <span id="specactivationjobenv--value"></span>`value` | string | yes | The variable's value. It can be empty. |

#### spec.activation[].requires[]

One condition, and the status it must have.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="specactivationrequires--kind"></span>`kind` | string | no | The kind of the resource whose condition it reads. With no `kind`, the condition is the resource's own. A `kind` of `Observatory` or `Telescope` with no `name` means the resource's own observatory or telescope. One of: `Observatory`, `Telescope`, `OpticalTube`, `OpticalTrain`, `Mount`, `Camera`, `FilterWheel`, `Focuser`, `Rotator`, `DustCap`, `FlatPanel`, `PolarAligner`, `GPS`, `Dome`, `WeatherStation`, `Switch`, `Receiver`, `Guider`. |
| <span id="specactivationrequires--name"></span>`name` | string | no | The name of the resource, in this namespace. A device kind needs a name. Pattern: `^[a-z0-9]([-a-z0-9.]*[a-z0-9])?$`. |
| <span id="specactivationrequires--type"></span>`type` | string | yes | The condition's type, such as `Safe`, `Parked`, or `SetUp`. |
| <span id="specactivationrequires--status"></span>`status` | string | no | The status that the condition must have: `True`, `False`, or `Unknown`. The default is `True`. One of: `True`, `False`, `Unknown`. |

#### spec.activation[].after[]

One resource, by its kind and name.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="specactivationafter--kind"></span>`kind` | string | yes | The kind of the resource. One of: `Observatory`, `Telescope`, `OpticalTube`, `OpticalTrain`, `Mount`, `Camera`, `FilterWheel`, `Focuser`, `Rotator`, `DustCap`, `FlatPanel`, `PolarAligner`, `GPS`, `Dome`, `WeatherStation`, `Switch`, `Receiver`, `Guider`. |
| <span id="specactivationafter--name"></span>`name` | string | no | The name of the resource. With no `name`, the reference names every resource of the kind in the observatory, or the resource's own `Observatory` or `Telescope`. Pattern: `^[a-z0-9]([-a-z0-9.]*[a-z0-9])?$`. |

### spec.deactivation[]

One action, which names exactly one of `state`, `job`, and `notify`.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="specdeactivation--state"></span>`state` | string | no | The park to reach: `Parked` or `Unparked`, written to `DOME_PARK`. A park that the driver reports already is not sent again. The shutter follows: after the park, the operator writes `SHUTTER_CLOSE` or `SHUTTER_OPEN` to `DOME_SHUTTER` when the shutter is not there already, because the driver moves the shutter only when the park state changes. The default timeout is 10 minutes. One of: `Parked`, `Unparked`. |
| <span id="specdeactivation--job"></span>`job` | [object](#specdeactivationjob) | no | A container that the operator runs once as a Kubernetes `Job` in the resource's namespace, for what no other action does, such as switching a dew heater's relay or posting to a webhook. The resource owns the `Job`. The action is `Done` when the `Job` succeeds, and `Failed` with the `Job`'s reason and message when it fails. The `Job` does not run a pod again that failed itself. It runs its pod again when the kubelet ends the pod for a disruption of the node, such as an eviction. Its `activeDeadlineSeconds` is the action's timeout. Kubernetes deletes it an hour after it ends. The environment adds `LIKEN_OBSERVATORY`, `LIKEN_TELESCOPE` for a resource of a telescope, `LIKEN_RESOURCE` such as `Dome/lab`, `LIKEN_TRIGGER` such as `activation` or `triggers[0]`, and `INDI_HOST` and `INDI_PORT` of the resource's INDI server. The container runs as user 1000 with no capabilities, on a read-only root filesystem with a writable `/tmp`. The default timeout is 10 minutes. |
| <span id="specdeactivation--timeout"></span>`timeout` | string | no | How long the action may take, its waits for `requires` and `after` included, as a duration such as `20m`. An action that passes it fails. A move whose driver sends no answer at all fails 5 minutes after it was sent, also when the timeout is longer. Optional. Each action has a default. |
| <span id="specdeactivation--requires"></span>`requires` | [\[\]object](#specdeactivationrequires) | no | The conditions that must hold before the action runs. The operator waits for each one until the action's timeout. An action that opens, unparks, or starts something stops waiting, and fails, as soon as a run that can park or close the equipment waits for this one. While the operator doesn't know when the night ends, a `SetUp` with no `setUpUntil` doesn't count for an action that opens or unparks, for any action of an activation except `Parked` and `Closed`, and for a trigger's `job` whose `when` names the status `True`. A `job` runs without that wait when `when` names `MoveStopped`, `AttentionNeeded`, or `Parked`, because these can be a reason to close a roof. A `Reservation` waits in `Wait` or `Requires`, before it moves anything, while an activation's action requires such a `SetUp`. The conditions bind only the actions that the operator runs: a move that a person makes in KStars is stopped only by the drivers' park locks. |
| <span id="specdeactivation--notify"></span>`notify` | string | no | A request to a person, such as `Cover the telescope and carry it in`, for what no driver can do. The resource's `AttentionNeeded` condition turns `True` with the text as its message, and its transition posts a Warning `Event`. The action is `Done` at once and never waits for the person. `AttentionNeeded` turns `False` at the start of the resource's next activation, or when a person writes the resource's `SetUp` condition after the request. |
| <span id="specdeactivation--after"></span>`after` | [\[\]object](#specdeactivationafter) | no | The resources whose runs for the same event must end before the action runs: the same lifecycle step, or the same transition of the same condition. A resource with no such run is not waited for. A resource in a later tier of the tree is waited for until the action's timeout, and the action then fails. An action that opens, unparks, or starts something gives up this wait too when a run that can park or close the equipment waits for its run. |

#### spec.deactivation[].job

A container that the operator runs once as a Kubernetes `Job` in the resource's namespace, for what no other action does, such as switching a dew heater's relay or posting to a webhook. The resource owns the `Job`. The action is `Done` when the `Job` succeeds, and `Failed` with the `Job`'s reason and message when it fails. The `Job` does not run a pod again that failed itself. It runs its pod again when the kubelet ends the pod for a disruption of the node, such as an eviction. Its `activeDeadlineSeconds` is the action's timeout. Kubernetes deletes it an hour after it ends. The environment adds `LIKEN_OBSERVATORY`, `LIKEN_TELESCOPE` for a resource of a telescope, `LIKEN_RESOURCE` such as `Dome/lab`, `LIKEN_TRIGGER` such as `activation` or `triggers[0]`, and `INDI_HOST` and `INDI_PORT` of the resource's INDI server. The container runs as user 1000 with no capabilities, on a read-only root filesystem with a writable `/tmp`. The default timeout is 10 minutes.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="specdeactivationjob--image"></span>`image` | string | yes | The container image, used as written, such as `busybox:1.38.0`. |
| <span id="specdeactivationjob--command"></span>`command` | []string | no | The command that replaces the image's entrypoint, as a container's `command` does. Optional. |
| <span id="specdeactivationjob--args"></span>`args` | []string | no | The arguments of the command, as a container's `args` are. Optional. |
| <span id="specdeactivationjob--env"></span>`env` | [\[\]object](#specdeactivationjobenv) | no | Variables that the operator adds to the container's environment before its own, as `{name, value}`. A variable that has the name of one of the operator's own is replaced by the operator's. Optional. |

#### spec.deactivation[].job.env[]

One variable.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="specdeactivationjobenv--name"></span>`name` | string | yes | The variable's name, such as `RELAY_URL`. Pattern: `^[-._a-zA-Z][-._a-zA-Z0-9]*$`. |
| <span id="specdeactivationjobenv--value"></span>`value` | string | yes | The variable's value. It can be empty. |

#### spec.deactivation[].requires[]

One condition, and the status it must have.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="specdeactivationrequires--kind"></span>`kind` | string | no | The kind of the resource whose condition it reads. With no `kind`, the condition is the resource's own. A `kind` of `Observatory` or `Telescope` with no `name` means the resource's own observatory or telescope. One of: `Observatory`, `Telescope`, `OpticalTube`, `OpticalTrain`, `Mount`, `Camera`, `FilterWheel`, `Focuser`, `Rotator`, `DustCap`, `FlatPanel`, `PolarAligner`, `GPS`, `Dome`, `WeatherStation`, `Switch`, `Receiver`, `Guider`. |
| <span id="specdeactivationrequires--name"></span>`name` | string | no | The name of the resource, in this namespace. A device kind needs a name. Pattern: `^[a-z0-9]([-a-z0-9.]*[a-z0-9])?$`. |
| <span id="specdeactivationrequires--type"></span>`type` | string | yes | The condition's type, such as `Safe`, `Parked`, or `SetUp`. |
| <span id="specdeactivationrequires--status"></span>`status` | string | no | The status that the condition must have: `True`, `False`, or `Unknown`. The default is `True`. One of: `True`, `False`, `Unknown`. |

#### spec.deactivation[].after[]

One resource, by its kind and name.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="specdeactivationafter--kind"></span>`kind` | string | yes | The kind of the resource. One of: `Observatory`, `Telescope`, `OpticalTube`, `OpticalTrain`, `Mount`, `Camera`, `FilterWheel`, `Focuser`, `Rotator`, `DustCap`, `FlatPanel`, `PolarAligner`, `GPS`, `Dome`, `WeatherStation`, `Switch`, `Receiver`, `Guider`. |
| <span id="specdeactivationafter--name"></span>`name` | string | no | The name of the resource. With no `name`, the reference names every resource of the kind in the observatory, or the resource's own `Observatory` or `Telescope`. Pattern: `^[a-z0-9]([-a-z0-9.]*[a-z0-9])?$`. |

### spec.triggers[]

One trigger: a condition, and the actions it runs.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="spectriggers--when"></span>`when` | [object](#spectriggerswhen) | yes | The condition, and the status that fires the trigger. |
| <span id="spectriggers--run"></span>`run` | [\[\]object](#spectriggersrun) | yes | The actions that run, in order. |

#### spec.triggers[].when

The condition, and the status that fires the trigger.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="spectriggerswhen--kind"></span>`kind` | string | no | The kind of the resource whose condition it reads. With no `kind`, the condition is the resource's own. A `kind` of `Observatory` or `Telescope` with no `name` means the resource's own observatory or telescope. One of: `Observatory`, `Telescope`, `OpticalTube`, `OpticalTrain`, `Mount`, `Camera`, `FilterWheel`, `Focuser`, `Rotator`, `DustCap`, `FlatPanel`, `PolarAligner`, `GPS`, `Dome`, `WeatherStation`, `Switch`, `Receiver`, `Guider`. |
| <span id="spectriggerswhen--name"></span>`name` | string | no | The name of the resource, in this namespace. A device kind needs a name. Pattern: `^[a-z0-9]([-a-z0-9.]*[a-z0-9])?$`. |
| <span id="spectriggerswhen--type"></span>`type` | string | yes | The condition's type, such as `Safe` or `Parked`. |
| <span id="spectriggerswhen--status"></span>`status` | string | no | The status that the condition must have: `True`, `False`, or `Unknown`. The default is `True`. One of: `True`, `False`, `Unknown`. |
| <span id="spectriggerswhen--for"></span>`for` | string | no | How long the status must hold before the actions run, as a duration such as `20m`. A change of the status before then cancels the run. Optional. |

#### spec.triggers[].run[]

One action, which names exactly one of `state`, `job`, and `notify`.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="spectriggersrun--state"></span>`state` | string | no | The park to reach: `Parked` or `Unparked`, written to `DOME_PARK`. A park that the driver reports already is not sent again. The shutter follows: after the park, the operator writes `SHUTTER_CLOSE` or `SHUTTER_OPEN` to `DOME_SHUTTER` when the shutter is not there already, because the driver moves the shutter only when the park state changes. The default timeout is 10 minutes. One of: `Parked`, `Unparked`. |
| <span id="spectriggersrun--job"></span>`job` | [object](#spectriggersrunjob) | no | A container that the operator runs once as a Kubernetes `Job` in the resource's namespace, for what no other action does, such as switching a dew heater's relay or posting to a webhook. The resource owns the `Job`. The action is `Done` when the `Job` succeeds, and `Failed` with the `Job`'s reason and message when it fails. The `Job` does not run a pod again that failed itself. It runs its pod again when the kubelet ends the pod for a disruption of the node, such as an eviction. Its `activeDeadlineSeconds` is the action's timeout. Kubernetes deletes it an hour after it ends. The environment adds `LIKEN_OBSERVATORY`, `LIKEN_TELESCOPE` for a resource of a telescope, `LIKEN_RESOURCE` such as `Dome/lab`, `LIKEN_TRIGGER` such as `activation` or `triggers[0]`, and `INDI_HOST` and `INDI_PORT` of the resource's INDI server. The container runs as user 1000 with no capabilities, on a read-only root filesystem with a writable `/tmp`. The default timeout is 10 minutes. |
| <span id="spectriggersrun--timeout"></span>`timeout` | string | no | How long the action may take, its waits for `requires` and `after` included, as a duration such as `20m`. An action that passes it fails. A move whose driver sends no answer at all fails 5 minutes after it was sent, also when the timeout is longer. Optional. Each action has a default. |
| <span id="spectriggersrun--requires"></span>`requires` | [\[\]object](#spectriggersrunrequires) | no | The conditions that must hold before the action runs. The operator waits for each one until the action's timeout. An action that opens, unparks, or starts something stops waiting, and fails, as soon as a run that can park or close the equipment waits for this one. While the operator doesn't know when the night ends, a `SetUp` with no `setUpUntil` doesn't count for an action that opens or unparks, for any action of an activation except `Parked` and `Closed`, and for a trigger's `job` whose `when` names the status `True`. A `job` runs without that wait when `when` names `MoveStopped`, `AttentionNeeded`, or `Parked`, because these can be a reason to close a roof. A `Reservation` waits in `Wait` or `Requires`, before it moves anything, while an activation's action requires such a `SetUp`. The conditions bind only the actions that the operator runs: a move that a person makes in KStars is stopped only by the drivers' park locks. |
| <span id="spectriggersrun--notify"></span>`notify` | string | no | A request to a person, such as `Cover the telescope and carry it in`, for what no driver can do. The resource's `AttentionNeeded` condition turns `True` with the text as its message, and its transition posts a Warning `Event`. The action is `Done` at once and never waits for the person. `AttentionNeeded` turns `False` at the start of the resource's next activation, or when a person writes the resource's `SetUp` condition after the request. |
| <span id="spectriggersrun--after"></span>`after` | [\[\]object](#spectriggersrunafter) | no | The resources whose runs for the same event must end before the action runs: the same lifecycle step, or the same transition of the same condition. A resource with no such run is not waited for. A resource in a later tier of the tree is waited for until the action's timeout, and the action then fails. An action that opens, unparks, or starts something gives up this wait too when a run that can park or close the equipment waits for its run. |

#### spec.triggers[].run[].job

A container that the operator runs once as a Kubernetes `Job` in the resource's namespace, for what no other action does, such as switching a dew heater's relay or posting to a webhook. The resource owns the `Job`. The action is `Done` when the `Job` succeeds, and `Failed` with the `Job`'s reason and message when it fails. The `Job` does not run a pod again that failed itself. It runs its pod again when the kubelet ends the pod for a disruption of the node, such as an eviction. Its `activeDeadlineSeconds` is the action's timeout. Kubernetes deletes it an hour after it ends. The environment adds `LIKEN_OBSERVATORY`, `LIKEN_TELESCOPE` for a resource of a telescope, `LIKEN_RESOURCE` such as `Dome/lab`, `LIKEN_TRIGGER` such as `activation` or `triggers[0]`, and `INDI_HOST` and `INDI_PORT` of the resource's INDI server. The container runs as user 1000 with no capabilities, on a read-only root filesystem with a writable `/tmp`. The default timeout is 10 minutes.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="spectriggersrunjob--image"></span>`image` | string | yes | The container image, used as written, such as `busybox:1.38.0`. |
| <span id="spectriggersrunjob--command"></span>`command` | []string | no | The command that replaces the image's entrypoint, as a container's `command` does. Optional. |
| <span id="spectriggersrunjob--args"></span>`args` | []string | no | The arguments of the command, as a container's `args` are. Optional. |
| <span id="spectriggersrunjob--env"></span>`env` | [\[\]object](#spectriggersrunjobenv) | no | Variables that the operator adds to the container's environment before its own, as `{name, value}`. A variable that has the name of one of the operator's own is replaced by the operator's. Optional. |

#### spec.triggers[].run[].job.env[]

One variable.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="spectriggersrunjobenv--name"></span>`name` | string | yes | The variable's name, such as `RELAY_URL`. Pattern: `^[-._a-zA-Z][-._a-zA-Z0-9]*$`. |
| <span id="spectriggersrunjobenv--value"></span>`value` | string | yes | The variable's value. It can be empty. |

#### spec.triggers[].run[].requires[]

One condition, and the status it must have.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="spectriggersrunrequires--kind"></span>`kind` | string | no | The kind of the resource whose condition it reads. With no `kind`, the condition is the resource's own. A `kind` of `Observatory` or `Telescope` with no `name` means the resource's own observatory or telescope. One of: `Observatory`, `Telescope`, `OpticalTube`, `OpticalTrain`, `Mount`, `Camera`, `FilterWheel`, `Focuser`, `Rotator`, `DustCap`, `FlatPanel`, `PolarAligner`, `GPS`, `Dome`, `WeatherStation`, `Switch`, `Receiver`, `Guider`. |
| <span id="spectriggersrunrequires--name"></span>`name` | string | no | The name of the resource, in this namespace. A device kind needs a name. Pattern: `^[a-z0-9]([-a-z0-9.]*[a-z0-9])?$`. |
| <span id="spectriggersrunrequires--type"></span>`type` | string | yes | The condition's type, such as `Safe`, `Parked`, or `SetUp`. |
| <span id="spectriggersrunrequires--status"></span>`status` | string | no | The status that the condition must have: `True`, `False`, or `Unknown`. The default is `True`. One of: `True`, `False`, `Unknown`. |

#### spec.triggers[].run[].after[]

One resource, by its kind and name.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="spectriggersrunafter--kind"></span>`kind` | string | yes | The kind of the resource. One of: `Observatory`, `Telescope`, `OpticalTube`, `OpticalTrain`, `Mount`, `Camera`, `FilterWheel`, `Focuser`, `Rotator`, `DustCap`, `FlatPanel`, `PolarAligner`, `GPS`, `Dome`, `WeatherStation`, `Switch`, `Receiver`, `Guider`. |
| <span id="spectriggersrunafter--name"></span>`name` | string | no | The name of the resource. With no `name`, the reference names every resource of the kind in the observatory, or the resource's own `Observatory` or `Telescope`. Pattern: `^[a-z0-9]([-a-z0-9.]*[a-z0-9])?$`. |

## status

What the operator observes. The operator writes it, and a person reads it.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="status--observedgeneration"></span>`observedGeneration` | integer | no | The `metadata.generation` of the spec that the operator last acted on. |
| <span id="status--phase"></span>`phase` | string | no | The device's state in one word. `Inventory`: the device is not installed: its spec sets no parent, and the operator creates nothing for it. `Idle`: the device is installed, but no reservation of its telescope or its observatory is active, so it has no pod, or the device waits for the next session of a server that a session holds and did not start it on. `Starting`: a reservation's activation began, or the device's pod starts. `Connecting`: the operator asked the driver to connect. `Connected`: the driver reports the device connected. `Disconnecting`: the operator asked the driver to disconnect, or stops the pod. `Error`: a step failed, and the `Ready` condition gives the reason. One of: `Inventory`, `Idle`, `Starting`, `Connecting`, `Connected`, `Disconnecting`, `Error`. |
| <span id="status--conditions"></span>`conditions` | [\[\]object](#statusconditions) | no | `Ready` is `True` while the device is connected. `ParentFound` is `False` when a resource that the spec names, up to the `Observatory`, does not exist, and its message names the missing resource. A device that is not installed sets no parent, and its `ParentFound` is `True` with the reason `NoParent`. A device that a session holds where its spec no longer places it has `ParentFound` `True` with the reason `MovePending`, and the message says where the device goes when the session ends. While a device is connected, it also reports the state that the triggers of procedures read, by kind: a `Dome` `Parked` and `Open` (the shutter), a `Mount` `Parked`, a `DustCap` `Open`, a `FlatPanel` `Lit` (the light), a `Camera` `Cooling` (the cooler), and a `WeatherStation` `Safe`. A park, a shutter, or a cover that moves is `Unknown` with the reason `Moving`. `Safe` is `False` with the reason `Warning` or `Danger`. A device that is not connected has none of them, except a `WeatherStation` that a reservation uses. Its `Safe` is `Unknown` with the reason `NotConnected`. `SetUp` is the condition that a person writes, such as with `kubectl liken observatory set-up`, and the operator keeps it until it expires and turns `False` with the reason `Expired`. `AttentionNeeded` is `True` while a `notify` action asks a person to do something. `MoveStopped` is `True` when the operator moved a dome, a mount, or a dust cap and the move did not reach its target. A person may have stopped it, so the operator does not move the device again until someone sets the annotation `observatory.liken.sh/retry` on it, or completes the move that stopped, from another INDI client or by hand. A device that never stopped short has no such condition. |
| <span id="status--lastreported"></span>`lastReported` | [\[\]object](#statuslastreported) | no | The state conditions, such as a `Dome`'s `Open`, that left `conditions` because the operator can't read the device's driver now. When a condition comes back with the same status, it keeps the `lastTransitionTime` from here, so a trigger that already ran for it does not run again. Nothing acts on an entry while the condition is absent, because nobody knows whether it still holds. An entry goes away when its condition is back with a status that the driver reports, or when the session no longer uses the device. |
| <span id="status--setupuntil"></span>`setUpUntil` | string | no | When the person's `SetUp` condition expires, in place of when the night ends at the resource's `Observatory`, which `setUpExpiryTime` describes. A person writes it with `SetUp`, as `kubectl liken observatory set-up --until` does, and the operator keeps it. Optional. |
| <span id="status--setupexpirytime"></span>`setUpExpiryTime` | string | no | When the `SetUp` condition expires: `setUpUntil` when the person wrote one, else the first end of a night after the condition's `lastTransitionTime` at the resource's `Observatory`. A night ends at astronomical dawn. A night with none ends at the first of nautical dawn, civil dawn, and sunrise that it has, and otherwise at solar noon. The operator writes it while `SetUp` is `True`, and removes it when `SetUp` turns `False`, as it does at the expiry. It is absent while a resource with no `Observatory` is set up, because such a `SetUp` has no night to end with. It is also absent while the operator doesn't know when the night ends, and the `SetUp` then stays `True`. The `NightKnown` condition of the `Observatory` says why. |
| <span id="status--procedures"></span>`procedures` | [\[\]object](#statusprocedures) | no | The last run of each trigger of the resource's procedures: `activation`, `deactivation`, and `triggers[0]` and so on for each item of `spec.triggers`. An operator that restarts resumes a run from this record. |
| <span id="status--indidevice"></span>`indiDevice` | string | no | The name that the driver gives its device on the INDI server, such as `CCD Simulator`. KStars shows this name. A device that another resource serves names that resource's device. The field is present only while the driver runs and defines the device on its server, so an `Idle` device and a device that is not installed have none. |
| <span id="status--endpoint"></span>`endpoint` | [object](#statusendpoint) | no | The INDI server that runs the device. A client such as KStars reaches the device at this address by the name in `indiDevice`. The field is present only while the pod of the device's driver runs and is not stopping, which for a device that another resource serves is that resource's pod, and it names the server in that pod's `observatory.liken.sh/server` label. The driver stops on that server before the pod is deleted. When a reservation ends, or a person deletes the device, the operator removes the field. |
| <span id="status--driver"></span>`driver` | string | no | The driver that the device's pod runs. A device that another resource serves has no pod of its own. |
| <span id="status--image"></span>`image` | string | no | The image that the device's pod runs, after the operator resolved it. |
| <span id="status--pod"></span>`pod` | string | no | The name of the device's pod, while it exists. |
| <span id="status--node"></span>`node` | string | no | The node that runs the device's pod, while the pod exists. |
| <span id="status--limits"></span>`limits` | map[string]map[string]object | no | The range that the driver gives each number of this resource's typed fields that a client can write, by INDI property and then by member, such as `limits.CCD_TEMPERATURE.CCD_TEMPERATURE_VALUE`. Each range has `min` and `max`, the least and the greatest value that the driver accepts, and `step` when the driver states one. The schema describes each typed field, and the driver chooses only these ranges, such as a camera's least and greatest temperature or its range of gain. |
| <span id="status--properties"></span>`properties` | [\[\]object](#statusproperties) | no | Each property of the INDI device that no typed field holds, as the driver defines it, with the values of its last update: a vendor's own properties, the properties that every INDI device has, such as `DEBUG`, and the standard properties of an interface that no resource on the device is, such as the `FILTER_SLOT` of a camera with no `FilterWheel`. Only the resource that runs the driver has the list, so each property is in one object, and no typed reading depends on one. The list holds no BLOB data. |
| <span id="status--activedevices"></span>`activeDevices` | [object](#statusactivedevices) | no | The INDI devices whose state the dome reads. The status holds what the driver reports in `ACTIVE_DEVICES`. The operator decides it from the resources around the device, so it is not in spec. |
| <span id="status--mountpolicy"></span>`mountPolicy` | [object](#statusmountpolicy) | no | Whether the mount's park locks the dome's park: `MOUNT_LOCKS` or `MOUNT_IGNORED`. The status holds what the driver reports in `MOUNT_POLICY`. The operator decides it from the resources around the device, so it is not in spec. |
| <span id="status--shutter"></span>`shutter` | [object](#statusshutter) | no | Opens or closes the shutter. The status holds what the driver reports in `DOME_SHUTTER`. Clients such as KStars and Ekos change it. |
| <span id="status--shutterparkpolicy"></span>`shutterParkPolicy` | [object](#statusshutterparkpolicy) | no | Whether the driver closes the shutter when the dome parks, opens it when the dome unparks, or both. The operator turns both on, so the shutter follows the park. The status holds what the driver reports in `DOME_SHUTTER_PARK_POLICY`. The operator decides it from the resources around the device, so it is not in spec. |
| <span id="status--motion"></span>`motion` | [object](#statusmotion) | no | Turns the dome clockwise or counterclockwise, as seen from above, or moves the roof. The status holds what the driver reports in `DOME_MOTION`. Clients such as KStars and Ekos change it. |
| <span id="status--speed"></span>`speed` | [object](#statusspeed) | no | The speed of the dome's rotation, in revolutions per minute. The status holds what the driver reports in `DOME_SPEED`. `spec.speed` sets it. |
| <span id="status--relativeposition"></span>`relativePosition` | [object](#statusrelativeposition) | no | Turns the dome by this many degrees in the direction of `motion`. The status holds what the driver reports in `REL_DOME_POSITION`. Clients such as KStars and Ekos change it. |
| <span id="status--azimuth"></span>`azimuth` | [object](#statusazimuth) | no | The azimuth of the shutter, in degrees east of north. The status holds what the driver reports in `ABS_DOME_POSITION`. Clients such as KStars and Ekos change it. |
| <span id="status--abortmotion"></span>`abortMotion` | [object](#statusabortmotion) | no | Stops every motion of the dome and of its shutter. The status holds what the driver reports in `DOME_ABORT_MOTION`. Clients such as KStars and Ekos change it. |
| <span id="status--presets"></span>`presets` | [object](#statuspresets) | no | Three azimuths, in degrees, that `gotoPreset` turns the dome to. The status holds what the driver reports in `Presets`. `spec.presets` sets it. |
| <span id="status--gotopreset"></span>`gotoPreset` | [object](#statusgotopreset) | no | Turns the dome to one of its `presets`. The status holds what the driver reports in `Goto`. Clients such as KStars and Ekos change it. |
| <span id="status--autosync"></span>`autoSync` | [object](#statusautosync) | no | Whether the dome follows the mount, so the shutter stays in front of the telescope. The status holds what the driver reports in `DOME_AUTOSYNC`. `spec.autoSync` sets it. |
| <span id="status--otaside"></span>`otaSide` | [object](#statusotaside) | no | Which side of the pier the driver takes the telescope to be on: east, west, from the mount, from the hour angle, or none. The status holds what the driver reports in `DM_OTA_SIDE`. `spec.otaSide` sets it. |
| <span id="status--autosyncthreshold"></span>`autoSyncThreshold` | [object](#statusautosyncthreshold) | no | How far, in degrees, the shutter can be from where the telescope points before the dome turns to follow it. The status holds what the driver reports in `DOME_PARAMS`. `spec.autoSyncThreshold` sets it. |
| <span id="status--measurements"></span>`measurements` | [object](#statusmeasurements) | no | The dome's geometry, in meters, which the driver needs to turn the shutter to where the telescope points. The status holds what the driver reports in `DOME_MEASUREMENTS`. `spec.measurements` sets it. |
| <span id="status--sync"></span>`sync` | [object](#statussync) | no | An azimuth, in degrees, that the driver takes as the dome's current azimuth, with no motion. The status holds what the driver reports in `DOME_SYNC`. Clients such as KStars and Ekos change it. |
| <span id="status--park"></span>`park` | [object](#statuspark) | no | Parks or unparks the dome. The `state` action changes it. The status holds what the driver reports in `DOME_PARK`. Clients such as KStars and Ekos change it. |
| <span id="status--parkposition"></span>`parkPosition` | [object](#statusparkposition) | no | The azimuth that the dome parks at, in degrees. The status holds what the driver reports in `DOME_PARK_POSITION`. `spec.parkPosition` sets it. |
| <span id="status--parkoption"></span>`parkOption` | [object](#statusparkoption) | no | Sets the park position to the current azimuth or to the driver's default, or writes the driver's park data. The status holds what the driver reports in `DOME_PARK_OPTION`. Clients such as KStars and Ekos change it. |
| <span id="status--backlash"></span>`backlash` | [object](#statusbacklash) | no | Whether the driver corrects the backlash of the dome's motor. The status holds what the driver reports in `DOME_BACKLASH_TOGGLE`. `spec.backlash` sets it. |
| <span id="status--backlashsteps"></span>`backlashSteps` | [object](#statusbacklashsteps) | no | The backlash of the dome's motor, in steps. The status holds what the driver reports in `DOME_BACKLASH_STEPS`. `spec.backlashSteps` sets it. |
| <span id="status--joystick"></span>`joystick` | [object](#statusjoystick) | no | Whether the driver moves the dome from a joystick. The status holds what the driver reports in `USEJOYSTICK`. `spec.joystick` sets it. |
| <span id="status--joystickdevice"></span>`joystickDevice` | [object](#statusjoystickdevice) | no | The INDI device of the joystick. The status holds what the driver reports in `SNOOP_JOYSTICK`. The operator decides it from the resources around the device, so it is not in spec. |
| <span id="status--display"></span>`display` | [object](#statusdisplay) | no | The values of the typed fields as a person reads them, with their units, for the printer columns. |

### status.conditions[]

One condition, in the shape of `metav1.Condition`.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="statusconditions--type"></span>`type` | string | yes | The condition's name, such as `Ready`. |
| <span id="statusconditions--status"></span>`status` | string | yes | Whether the condition holds: `True`, `False`, or `Unknown`. One of: `True`, `False`, `Unknown`. |
| <span id="statusconditions--observedgeneration"></span>`observedGeneration` | integer | no | The `metadata.generation` of the spec that the condition reflects. |
| <span id="statusconditions--reason"></span>`reason` | string | yes | One word in CamelCase for the cause. |
| <span id="statusconditions--message"></span>`message` | string | yes | The cause, for a person to read. It can be empty. |
| <span id="statusconditions--lasttransitiontime"></span>`lastTransitionTime` | string | yes | When `status` last changed. A write with the same status keeps this time. |

### status.lastReported[]

The last report of one condition.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="statuslastreported--type"></span>`type` | string | yes | The condition's name, such as `Open`. |
| <span id="statuslastreported--status"></span>`status` | string | yes | The status that the condition had when it left `conditions`. One of: `True`, `False`, `Unknown`. |
| <span id="statuslastreported--lasttransitiontime"></span>`lastTransitionTime` | string | yes | When the condition's status last changed before it left `conditions`. |

### status.procedures[]

The last run of one trigger.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="statusprocedures--trigger"></span>`trigger` | string | yes | The trigger: `activation`, `deactivation`, or `triggers[0]` for the first item of `spec.triggers`. |
| <span id="statusprocedures--since"></span>`since` | string | no | The transition time of the condition that started the run: the `lastTransitionTime` of `Active` for activation and deactivation. |
| <span id="statusprocedures--attempts"></span>`attempts` | integer | no | How often the operator has tried a trigger that only closes or parks since its condition took the trigger's status. Absent for every other run, and once the condition reports the opposite status. |
| <span id="statusprocedures--state"></span>`state` | string | yes | The run's progress: `Pending`, `Running`, `Done`, `Failed`, or `Skipped` when it had nothing to do. One of: `Pending`, `Running`, `Done`, `Failed`, `Skipped`. |
| <span id="statusprocedures--starttime"></span>`startTime` | string | no | When the run began to run. |
| <span id="statusprocedures--stoptime"></span>`stopTime` | string | no | When the run ended. |
| <span id="statusprocedures--summary"></span>`summary` | string | no | What the run waits for or did. |
| <span id="statusprocedures--actions"></span>`actions` | [\[\]object](#statusproceduresactions) | no | Each action of the run, in order. |

#### status.procedures[].actions[]

One action.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="statusproceduresactions--action"></span>`action` | string | yes | The action as its YAML reads, such as `state: Parked` or `cool: -10 °C within 0.5 °C`. |
| <span id="statusproceduresactions--state"></span>`state` | string | yes | The action's progress: `Pending`, `Running`, `Done`, `Failed`, or `Skipped` when it had nothing to do. One of: `Pending`, `Running`, `Done`, `Failed`, `Skipped`. |
| <span id="statusproceduresactions--moved"></span>`moved` | boolean | no | `true` once the operator may have sent the device a move. The operator writes it before it sends the change, so an operator that restarts never sends a move twice. When the driver refuses the change, the operator removes it. |
| <span id="statusproceduresactions--sentmove"></span>`sentMove` | [object](#statusproceduresactionssentmove) | no | The last move that `moved` is about. For a `Dome` that is its own move or its shutter's. When the operator restarts during the move, it reads here what can still start. |
| <span id="statusproceduresactions--starttime"></span>`startTime` | string | no | When the action began to run. |
| <span id="statusproceduresactions--stoptime"></span>`stopTime` | string | no | When the action ended. |
| <span id="statusproceduresactions--summary"></span>`summary` | string | no | What the action waits for or did. |

#### status.procedures[].actions[].sentMove

The last move that `moved` is about. For a `Dome` that is its own move or its shutter's. When the operator restarts during the move, it reads here what can still start.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="statusproceduresactionssentmove--property"></span>`property` | string | yes | The INDI property that moves, such as `DOME_PARK` or `DOME_SHUTTER`. |
| <span id="statusproceduresactionssentmove--time"></span>`time` | string | yes | When the operator began to send the move. It can be long after `startTime`, because an action can wait first. |

### status.endpoint

The INDI server that runs the device. A client such as KStars reaches the device at this address by the name in `indiDevice`. The field is present only while the pod of the device's driver runs and is not stopping, which for a device that another resource serves is that resource's pod, and it names the server in that pod's `observatory.liken.sh/server` label. The driver stops on that server before the pod is deleted. When a reservation ends, or a person deletes the device, the operator removes the field.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="statusendpoint--service"></span>`service` | string | yes | The name of the server's `Service`. |
| <span id="statusendpoint--host"></span>`host` | string | yes | The DNS name of the server's `Service` in the cluster. |
| <span id="statusendpoint--port"></span>`port` | integer | yes | The INDI port, 7624. |

### status.properties[]

One INDI property.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="statusproperties--name"></span>`name` | string | yes | The property's name, such as `CCD_TEMPERATURE`. |
| <span id="statusproperties--label"></span>`label` | string | no | The label that the driver gives the property. |
| <span id="statusproperties--group"></span>`group` | string | no | The group, or tab, that the driver puts the property in. |
| <span id="statusproperties--type"></span>`type` | string | yes | The type of the members' values. One of: `Number`, `Switch`, `Text`, `Light`, `BLOB`. |
| <span id="statusproperties--permission"></span>`permission` | string | yes | Whether a client can write the property: `ro` read-only, `wo` write-only, or `rw` read and write. One of: `ro`, `wo`, `rw`. |
| <span id="statusproperties--state"></span>`state` | string | yes | The property's state: `Busy` while the driver carries out a change, `Ok` or `Alert` when the change ends. One of: `Idle`, `Ok`, `Busy`, `Alert`. |
| <span id="statusproperties--rule"></span>`rule` | string | no | For a switch property, how many members can be on at once. One of: `OneOfMany`, `AtMostOne`, `AnyOfMany`. |
| <span id="statusproperties--members"></span>`members` | [\[\]object](#statuspropertiesmembers) | no | The property's members, in the driver's order. |

#### status.properties[].members[]

One member of the property.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="statuspropertiesmembers--name"></span>`name` | string | yes | The member's name, such as `CCD_TEMPERATURE_VALUE`. |
| <span id="statuspropertiesmembers--label"></span>`label` | string | no | The label that the driver gives the member. |
| <span id="statuspropertiesmembers--value"></span>`value` | string | no | The value as text: a number in the member's format, `On` or `Off` for a switch, a state for a light, or the text. A BLOB member has no value here. |
| <span id="statuspropertiesmembers--min"></span>`min` | number | no | For a number, the least value that the driver accepts. |
| <span id="statuspropertiesmembers--max"></span>`max` | number | no | For a number, the greatest value that the driver accepts. |
| <span id="statuspropertiesmembers--step"></span>`step` | number | no | For a number, the step between values. Zero means any step. |

### status.activeDevices

The INDI devices whose state the dome reads. The status holds what the driver reports in `ACTIVE_DEVICES`. The operator decides it from the resources around the device, so it is not in spec.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="statusactivedevices--state"></span>`state` | string | no | The property's state: `Busy` while the driver carries out a change, `Ok` when the last change ended well, `Alert` when it failed, and `Idle` before the first change. One of: `Idle`, `Ok`, `Busy`, `Alert`. |
| <span id="statusactivedevices--telescope"></span>`telescope` | string | no | The mount, for its park lock and for where it points. The member is `ACTIVE_TELESCOPE`. |
| <span id="statusactivedevices--input"></span>`input` | string | no | The input device that the dome reads. The member is `ACTIVE_INPUT`. |
| <span id="statusactivedevices--output"></span>`output` | string | no | The output device that the dome switches. The member is `ACTIVE_OUTPUT`. |

### status.mountPolicy

Whether the mount's park locks the dome's park: `MOUNT_LOCKS` or `MOUNT_IGNORED`. The status holds what the driver reports in `MOUNT_POLICY`. The operator decides it from the resources around the device, so it is not in spec.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="statusmountpolicy--state"></span>`state` | string | no | The property's state: `Busy` while the driver carries out a change, `Ok` when the last change ended well, `Alert` when it failed, and `Idle` before the first change. One of: `Idle`, `Ok`, `Busy`, `Alert`. |
| <span id="statusmountpolicy--value"></span>`value` | string | no | The name of the member that is on, such as `MOUNT_IGNORED`. Absent when no member is on. |

### status.shutter

Opens or closes the shutter. The status holds what the driver reports in `DOME_SHUTTER`. Clients such as KStars and Ekos change it.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="statusshutter--state"></span>`state` | string | no | The property's state: `Busy` while the driver carries out a change, `Ok` when the last change ended well, `Alert` when it failed, and `Idle` before the first change. One of: `Idle`, `Ok`, `Busy`, `Alert`. |
| <span id="statusshutter--value"></span>`value` | string | no | The name of the member that is on, such as `SHUTTER_OPEN`. Absent when no member is on. |

### status.shutterParkPolicy

Whether the driver closes the shutter when the dome parks, opens it when the dome unparks, or both. The operator turns both on, so the shutter follows the park. The status holds what the driver reports in `DOME_SHUTTER_PARK_POLICY`. The operator decides it from the resources around the device, so it is not in spec.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="statusshutterparkpolicy--state"></span>`state` | string | no | The property's state: `Busy` while the driver carries out a change, `Ok` when the last change ended well, `Alert` when it failed, and `Idle` before the first change. One of: `Idle`, `Ok`, `Busy`, `Alert`. |
| <span id="statusshutterparkpolicy--values"></span>`values` | []string | no | The names of the members that are on, such as `SHUTTER_CLOSE_ON_PARK`. |

### status.motion

Turns the dome clockwise or counterclockwise, as seen from above, or moves the roof. The status holds what the driver reports in `DOME_MOTION`. Clients such as KStars and Ekos change it.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="statusmotion--state"></span>`state` | string | no | The property's state: `Busy` while the driver carries out a change, `Ok` when the last change ended well, `Alert` when it failed, and `Idle` before the first change. One of: `Idle`, `Ok`, `Busy`, `Alert`. |
| <span id="statusmotion--value"></span>`value` | string | no | The name of the member that is on, such as `DOME_CW`. Absent when no member is on. |

### status.speed

The speed of the dome's rotation, in revolutions per minute. The status holds what the driver reports in `DOME_SPEED`. `spec.speed` sets it.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="statusspeed--state"></span>`state` | string | no | The property's state: `Busy` while the driver carries out a change, `Ok` when the last change ended well, `Alert` when it failed, and `Idle` before the first change. One of: `Idle`, `Ok`, `Busy`, `Alert`. |
| <span id="statusspeed--value"></span>`value` | number | no | The value that the driver reports. The unit is revolutions per minute. |

### status.relativePosition

Turns the dome by this many degrees in the direction of `motion`. The status holds what the driver reports in `REL_DOME_POSITION`. Clients such as KStars and Ekos change it.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="statusrelativeposition--state"></span>`state` | string | no | The property's state: `Busy` while the driver carries out a change, `Ok` when the last change ended well, `Alert` when it failed, and `Idle` before the first change. One of: `Idle`, `Ok`, `Busy`, `Alert`. |
| <span id="statusrelativeposition--value"></span>`value` | number | no | The value that the driver reports. The unit is degrees. |

### status.azimuth

The azimuth of the shutter, in degrees east of north. The status holds what the driver reports in `ABS_DOME_POSITION`. Clients such as KStars and Ekos change it.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="statusazimuth--state"></span>`state` | string | no | The property's state: `Busy` while the driver carries out a change, `Ok` when the last change ended well, `Alert` when it failed, and `Idle` before the first change. One of: `Idle`, `Ok`, `Busy`, `Alert`. |
| <span id="statusazimuth--value"></span>`value` | number | no | The value that the driver reports. The unit is degrees. |

### status.abortMotion

Stops every motion of the dome and of its shutter. The status holds what the driver reports in `DOME_ABORT_MOTION`. Clients such as KStars and Ekos change it.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="statusabortmotion--state"></span>`state` | string | no | The property's state: `Busy` while the driver carries out a change, `Ok` when the last change ended well, `Alert` when it failed, and `Idle` before the first change. One of: `Idle`, `Ok`, `Busy`, `Alert`. |
| <span id="statusabortmotion--value"></span>`value` | string | no | The name of the member that is on, such as `ABORT`. Absent when no member is on. |

### status.presets

Three azimuths, in degrees, that `gotoPreset` turns the dome to. The status holds what the driver reports in `Presets`. `spec.presets` sets it.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="statuspresets--state"></span>`state` | string | no | The property's state: `Busy` while the driver carries out a change, `Ok` when the last change ended well, `Alert` when it failed, and `Idle` before the first change. One of: `Idle`, `Ok`, `Busy`, `Alert`. |
| <span id="statuspresets--preset1"></span>`preset1` | number | no | The first azimuth, in degrees. The member is `Preset 1`. |
| <span id="statuspresets--preset2"></span>`preset2` | number | no | The second azimuth, in degrees. The member is `Preset 2`. |
| <span id="statuspresets--preset3"></span>`preset3` | number | no | The third azimuth, in degrees. The member is `Preset 3`. |

### status.gotoPreset

Turns the dome to one of its `presets`. The status holds what the driver reports in `Goto`. Clients such as KStars and Ekos change it.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="statusgotopreset--state"></span>`state` | string | no | The property's state: `Busy` while the driver carries out a change, `Ok` when the last change ended well, `Alert` when it failed, and `Idle` before the first change. One of: `Idle`, `Ok`, `Busy`, `Alert`. |
| <span id="statusgotopreset--value"></span>`value` | string | no | The name of the member that is on, such as `Preset 1`. Absent when no member is on. |

### status.autoSync

Whether the dome follows the mount, so the shutter stays in front of the telescope. The status holds what the driver reports in `DOME_AUTOSYNC`. `spec.autoSync` sets it.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="statusautosync--state"></span>`state` | string | no | The property's state: `Busy` while the driver carries out a change, `Ok` when the last change ended well, `Alert` when it failed, and `Idle` before the first change. One of: `Idle`, `Ok`, `Busy`, `Alert`. |
| <span id="statusautosync--value"></span>`value` | string | no | The name of the member that is on, such as `DOME_AUTOSYNC_ENABLE`. Absent when no member is on. |

### status.otaSide

Which side of the pier the driver takes the telescope to be on: east, west, from the mount, from the hour angle, or none. The status holds what the driver reports in `DM_OTA_SIDE`. `spec.otaSide` sets it.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="statusotaside--state"></span>`state` | string | no | The property's state: `Busy` while the driver carries out a change, `Ok` when the last change ended well, `Alert` when it failed, and `Idle` before the first change. One of: `Idle`, `Ok`, `Busy`, `Alert`. |
| <span id="statusotaside--value"></span>`value` | string | no | The name of the member that is on, such as `DM_OTA_SIDE_EAST`. Absent when no member is on. |

### status.autoSyncThreshold

How far, in degrees, the shutter can be from where the telescope points before the dome turns to follow it. The status holds what the driver reports in `DOME_PARAMS`. `spec.autoSyncThreshold` sets it.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="statusautosyncthreshold--state"></span>`state` | string | no | The property's state: `Busy` while the driver carries out a change, `Ok` when the last change ended well, `Alert` when it failed, and `Idle` before the first change. One of: `Idle`, `Ok`, `Busy`, `Alert`. |
| <span id="statusautosyncthreshold--value"></span>`value` | number | no | The value that the driver reports. The unit is degrees. |

### status.measurements

The dome's geometry, in meters, which the driver needs to turn the shutter to where the telescope points. The status holds what the driver reports in `DOME_MEASUREMENTS`. `spec.measurements` sets it.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="statusmeasurements--state"></span>`state` | string | no | The property's state: `Busy` while the driver carries out a change, `Ok` when the last change ended well, `Alert` when it failed, and `Idle` before the first change. One of: `Idle`, `Ok`, `Busy`, `Alert`. |
| <span id="statusmeasurements--radius"></span>`radius` | number | no | The radius of the dome, in meters. The member is `DM_DOME_RADIUS`. |
| <span id="statusmeasurements--shutterwidth"></span>`shutterWidth` | number | no | The width of the shutter's opening, in meters. The member is `DM_SHUTTER_WIDTH`. |
| <span id="statusmeasurements--northdisplacement"></span>`northDisplacement` | number | no | How far the mount's axes are north of the dome's center, in meters. The member is `DM_NORTH_DISPLACEMENT`. |
| <span id="statusmeasurements--eastdisplacement"></span>`eastDisplacement` | number | no | How far the mount's axes are east of the dome's center, in meters. The member is `DM_EAST_DISPLACEMENT`. |
| <span id="statusmeasurements--updisplacement"></span>`upDisplacement` | number | no | How far the mount's axes are above the dome's center, in meters. The member is `DM_UP_DISPLACEMENT`. |
| <span id="statusmeasurements--otaoffset"></span>`otaOffset` | number | no | How far the optical tube's axis is from the mount's axes, in meters. The member is `DM_OTA_OFFSET`. |

### status.sync

An azimuth, in degrees, that the driver takes as the dome's current azimuth, with no motion. The status holds what the driver reports in `DOME_SYNC`. Clients such as KStars and Ekos change it.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="statussync--state"></span>`state` | string | no | The property's state: `Busy` while the driver carries out a change, `Ok` when the last change ended well, `Alert` when it failed, and `Idle` before the first change. One of: `Idle`, `Ok`, `Busy`, `Alert`. |
| <span id="statussync--value"></span>`value` | number | no | The value that the driver reports. The unit is degrees. |

### status.park

Parks or unparks the dome. The `state` action changes it. The status holds what the driver reports in `DOME_PARK`. Clients such as KStars and Ekos change it.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="statuspark--state"></span>`state` | string | no | The property's state: `Busy` while the driver carries out a change, `Ok` when the last change ended well, `Alert` when it failed, and `Idle` before the first change. One of: `Idle`, `Ok`, `Busy`, `Alert`. |
| <span id="statuspark--value"></span>`value` | string | no | The name of the member that is on, such as `PARK`. Absent when no member is on. |

### status.parkPosition

The azimuth that the dome parks at, in degrees. The status holds what the driver reports in `DOME_PARK_POSITION`. `spec.parkPosition` sets it.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="statusparkposition--state"></span>`state` | string | no | The property's state: `Busy` while the driver carries out a change, `Ok` when the last change ended well, `Alert` when it failed, and `Idle` before the first change. One of: `Idle`, `Ok`, `Busy`, `Alert`. |
| <span id="statusparkposition--value"></span>`value` | number | no | The value that the driver reports. The unit is degrees. |

### status.parkOption

Sets the park position to the current azimuth or to the driver's default, or writes the driver's park data. The status holds what the driver reports in `DOME_PARK_OPTION`. Clients such as KStars and Ekos change it.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="statusparkoption--state"></span>`state` | string | no | The property's state: `Busy` while the driver carries out a change, `Ok` when the last change ended well, `Alert` when it failed, and `Idle` before the first change. One of: `Idle`, `Ok`, `Busy`, `Alert`. |
| <span id="statusparkoption--value"></span>`value` | string | no | The name of the member that is on, such as `PARK_CURRENT`. Absent when no member is on. |

### status.backlash

Whether the driver corrects the backlash of the dome's motor. The status holds what the driver reports in `DOME_BACKLASH_TOGGLE`. `spec.backlash` sets it.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="statusbacklash--state"></span>`state` | string | no | The property's state: `Busy` while the driver carries out a change, `Ok` when the last change ended well, `Alert` when it failed, and `Idle` before the first change. One of: `Idle`, `Ok`, `Busy`, `Alert`. |
| <span id="statusbacklash--value"></span>`value` | string | no | The name of the member that is on, such as `INDI_ENABLED`. Absent when no member is on. |

### status.backlashSteps

The backlash of the dome's motor, in steps. The status holds what the driver reports in `DOME_BACKLASH_STEPS`. `spec.backlashSteps` sets it.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="statusbacklashsteps--state"></span>`state` | string | no | The property's state: `Busy` while the driver carries out a change, `Ok` when the last change ended well, `Alert` when it failed, and `Idle` before the first change. One of: `Idle`, `Ok`, `Busy`, `Alert`. |
| <span id="statusbacklashsteps--value"></span>`value` | number | no | The value that the driver reports. The unit is the motor's steps. |

### status.joystick

Whether the driver moves the dome from a joystick. The status holds what the driver reports in `USEJOYSTICK`. `spec.joystick` sets it.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="statusjoystick--state"></span>`state` | string | no | The property's state: `Busy` while the driver carries out a change, `Ok` when the last change ended well, `Alert` when it failed, and `Idle` before the first change. One of: `Idle`, `Ok`, `Busy`, `Alert`. |
| <span id="statusjoystick--value"></span>`value` | string | no | The name of the member that is on, such as `ENABLE`. Absent when no member is on. |

### status.joystickDevice

The INDI device of the joystick. The status holds what the driver reports in `SNOOP_JOYSTICK`. The operator decides it from the resources around the device, so it is not in spec.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="statusjoystickdevice--state"></span>`state` | string | no | The property's state: `Busy` while the driver carries out a change, `Ok` when the last change ended well, `Alert` when it failed, and `Idle` before the first change. One of: `Idle`, `Ok`, `Busy`, `Alert`. |
| <span id="statusjoystickdevice--value"></span>`value` | string | no | The value that the driver reports. |

### status.display

The values of the typed fields as a person reads them, with their units, for the printer columns.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="statusdisplay--azimuth"></span>`azimuth` | string | no | The azimuth in degrees, such as `123.4°`. |
