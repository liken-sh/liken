---
title: Observatory
weight: 100
toc: true
---

<!-- Generated from deploy/observatories-crd.yaml by crdref. Do not edit. -->

# `Observatory`

An `Observatory` is the building and the site: the roof, the weather, and the location. `observatory-operator` runs one INDI server for the devices that no telescope owns, such as the `Dome` and the `WeatherStation`, while at least one `Reservation` of a telescope here is active.

## spec

The site.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="spec--location"></span>`location` | [object](#speclocation) | yes | Where the site is. The operator writes it to each mount and GPS as `GEOGRAPHIC_COORD`, which takes the longitude from 0 to 360 degrees east, and converts a negative longitude to that range. |
| <span id="spec--fitskeywords"></span>`fitsKeywords` | [\[\]object](#specfitskeywords) | no | The FITS keywords that the telescope's imaging cameras write into the header of every frame, such as `OBSERVER` or `TELESCOP`. Optional. The `Observatory`, the `Telescope`, the `Camera`, and the `Reservation` can each declare keywords, and the operator merges them in that order: a keyword at a later level replaces the value and the comment of the same name at an earlier one. The `PowerOn` step records the merged list of each `Camera` that no `Guider` guides with, and the `Configure` step writes it to the camera's `FITS_HEADER`, so the driver writes the keywords into each frame when it creates the file. An edit takes effect at the next session. The API server refuses a keyword that the driver writes from what it measures, such as `EXPTIME` or `DATE-OBS`, because a declared value would replace the measured one. It refuses `FRAMEID` too, because `astrophotography-operator` writes a new identity into each frame that it takes. |
| <span id="spec--requires"></span>`requires` | [\[\]object](#specrequires) | no | The conditions that must hold before a `Reservation`'s session starts this resource, as a pod's `readinessGates` hold a pod. A person's `SetUp`, or a `WeatherStation`'s `Safe`, keeps the equipment off until it holds. The requirements of the `Observatory` and of the devices on its server hold the `Wait` step, so they cannot name a condition that only a device on that server reports. The requirements of the `Telescope` and of its devices hold the `Requires` step, after `StartSite` and before `PowerOn`. The step's message names each condition it waits for. A reservation that still waits when the night ends is released with the telescope's equipment off. A night ends at astronomical dawn. A night with none ends at the first of nautical dawn, civil dawn, and sunrise that it has, and otherwise at solar noon. A requirement gates only the start: a condition that turns `False` later changes nothing, and a trigger acts on it. Optional. |
| <span id="spec--activation"></span>`activation` | [\[\]object](#specactivation) | no | The actions that run, in order, as this resource's `Telescope` or `Observatory` turns `Active`, while every device is still connected. For a `Telescope` or an `Observatory`, that is the resource itself. The `Reservation`'s `Activation` step waits for them. Each action is a target state, so a run that an operator restart interrupted runs again each action that is not `Done`. Optional. |
| <span id="spec--deactivation"></span>`deactivation` | [\[\]object](#specdeactivation) | no | The actions that run, in order, as this resource's `Telescope` or `Observatory` stops being `Active`, while every device is still connected. For a `Telescope` or an `Observatory`, that is the resource itself. The `Reservation`'s `Deactivation` step waits for them. Each action is a target state, so a run that an operator restart interrupted runs again each action that is not `Done`. Optional. |
| <span id="spec--triggers"></span>`triggers` | [\[\]object](#spectriggers) | no | Triggers on conditions. Each one runs its actions once for each transition of its condition to the status it names, while the resource is active: from when its activation is done until its deactivation begins. A condition that holds when the activation ends runs then. A run that began runs to its end, unless the resource's deactivation begins, and a resource runs one procedure at a time. Optional. |

### spec.location

Where the site is. The operator writes it to each mount and GPS as `GEOGRAPHIC_COORD`, which takes the longitude from 0 to 360 degrees east, and converts a negative longitude to that range.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="speclocation--latitude"></span>`latitude` | number | yes | The latitude, in degrees north, from -90 to 90. |
| <span id="speclocation--longitude"></span>`longitude` | number | yes | The longitude, in degrees east, from -180 to 180. A site west of Greenwich has a negative longitude. |
| <span id="speclocation--elevation"></span>`elevation` | number | yes | The elevation, in meters above mean sea level. |

### spec.fitsKeywords[]

One keyword: its name, its value, and a comment.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="specfitskeywords--name"></span>`name` | string | yes | The keyword, such as `OBSERVER`: 1 to 8 of the capital letters `A` to `Z`, the digits, `-`, and `_`. `INSTRUME` and `TELESCOP` are allowed, because the driver fills them with the names of INDI devices, such as `CCD Simulator`. |
| <span id="specfitskeywords--value"></span>`value` | string | yes | The value, at most 68 characters, the longest text that one 80-column card holds. The driver writes a value that reads as a number, such as `2026` or `-4.5`, as a number, and any other value as quoted text. The driver drops the spaces at the ends of a value. A value cannot be only spaces, because the driver ignores it. A value cannot hold `/`, because the driver writes each `/` in a value as `\`. |
| <span id="specfitskeywords--comment"></span>`comment` | string | no | The comment that follows the value on the card. Optional. At most 47 characters, which fit beside a number. |

### spec.requires[]

One condition, and the status it must have.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="specrequires--kind"></span>`kind` | string | no | The kind of the resource whose condition it reads. With no `kind`, the condition is the resource's own. A `kind` of `Observatory` or `Telescope` with no `name` means the resource's own observatory or telescope. One of: `Observatory`, `Telescope`, `OpticalTube`, `OpticalTrain`, `Mount`, `Camera`, `FilterWheel`, `Focuser`, `Rotator`, `DustCap`, `FlatPanel`, `PolarAligner`, `GPS`, `Dome`, `WeatherStation`, `Switch`, `Receiver`, `Guider`. |
| <span id="specrequires--name"></span>`name` | string | no | The name of the resource, in this namespace. A device kind needs a name. Pattern: `^[a-z0-9]([-a-z0-9.]*[a-z0-9])?$`. |
| <span id="specrequires--type"></span>`type` | string | yes | The condition's type, such as `Safe`, `Parked`, or `SetUp`. |
| <span id="specrequires--status"></span>`status` | string | no | The status that the condition must have: `True`, `False`, or `Unknown`. The default is `True`. One of: `True`, `False`, `Unknown`. |

### spec.activation[]

One action, which names exactly one of `job` and `notify`.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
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

One action, which names exactly one of `job` and `notify`.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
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

One action, which names exactly one of `job` and `notify`.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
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
| <span id="status--phase"></span>`phase` | string | no | The state in one word. `Idle`: no reservation needs it, and nothing runs. `Activating`: a reservation's activation steps run. `Ready`: everything it needs runs and is connected. `Deactivating`: a reservation's deactivation steps run. `Error`: a step failed, and the `Ready` condition gives the reason. The observatory's server runs from the first active reservation here to the end of the last one. One of: `Idle`, `Activating`, `Ready`, `Deactivating`, `Error`. |
| <span id="status--setupuntil"></span>`setUpUntil` | string | no | When the person's `SetUp` condition expires, in place of when the night ends at the resource's `Observatory`, which `setUpExpiryTime` describes. A person writes it with `SetUp`, as `kubectl liken observatory set-up --until` does, and the operator keeps it. Optional. |
| <span id="status--setupexpirytime"></span>`setUpExpiryTime` | string | no | When the `SetUp` condition expires: `setUpUntil` when the person wrote one, else the first end of a night after the condition's `lastTransitionTime` at the resource's `Observatory`. A night ends at astronomical dawn. A night with none ends at the first of nautical dawn, civil dawn, and sunrise that it has, and otherwise at solar noon. The operator writes it while `SetUp` is `True`, and removes it when `SetUp` turns `False`, as it does at the expiry. It is absent while a resource with no `Observatory` is set up, because such a `SetUp` has no night to end with. It is also absent while the operator doesn't know when the night ends, and the `SetUp` then stays `True`. The `NightKnown` condition of the `Observatory` says why. |
| <span id="status--procedures"></span>`procedures` | [\[\]object](#statusprocedures) | no | The last run of each trigger of the resource's procedures: `activation`, `deactivation`, and `triggers[0]` and so on for each item of `spec.triggers`. An operator that restarts resumes a run from this record. |
| <span id="status--conditions"></span>`conditions` | [\[\]object](#statusconditions) | no | `Ready` is `True` while the observatory's server and devices run and are connected. `LocksRelayed` is present while the observatory has a `Dome`. It is `True` while the operator relays the park states that the locks need, `False` with the reason `Waiting` while a dome or a mount does not report what the relay needs, and `False` with the reason `Idle` while no dome or mount runs. `NightKnown` is `True` while the operator knows when the night in `status.night` ends, and `False` with the reason `SkyNoAnswer` while the container `sky` of the operator's pod doesn't answer, or `SkyRefused` when `sky` can't compute this night. `Active` is `True` from the `Activation` step of the first reservation in the observatory until the `Deactivation` step of the last one. Its `lastTransitionTime` is the transition that starts the activation and deactivation procedures. `SetUp` is the condition that a person writes, such as with `kubectl liken observatory set-up`, and the operator keeps it until it expires and turns `False` with the reason `Expired`. `AttentionNeeded` is `True` while a `notify` action asks a person to do something. |
| <span id="status--server"></span>`server` | [object](#statusserver) | no | The observatory's own INDI server, while it runs. |
| <span id="status--telescopes"></span>`telescopes` | []string | no | Each `Telescope` whose `spec.observatory` names this observatory. While a session holds a `Telescope`, the observatory that the session recorded counts, until the session ends. |
| <span id="status--devices"></span>`devices` | [\[\]object](#statusdevices) | no | Each device whose parent is this observatory. |
| <span id="status--reservations"></span>`reservations` | []string | no | Each active `Reservation` of a telescope here. |
| <span id="status--display"></span>`display` | [object](#statusdisplay) | no | The spec as a person reads it, with its units, for the printer columns. |
| <span id="status--weather"></span>`weather` | string | no | The worst safety status of the observatory's weather stations, or `Unknown` when no station reports. One of: `Safe`, `Warning`, `Danger`, `Unknown`. |
| <span id="status--night"></span>`night` | [object](#statusnight) | no | The night that ends next at the observatory's location. A `SetUp` with no `setUpUntil` expires at its end, and a reservation that still waits for `spec.requires` gives up then. When the operator can't find the next night, another one that it knows is here, such as the last one, and the `NightKnown` condition says why. It is absent until the operator knows one. |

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

### status.server

The observatory's own INDI server, while it runs.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="statusserver--service"></span>`service` | string | yes | The name of the server's `Service`. |
| <span id="statusserver--host"></span>`host` | string | yes | The `Service`'s DNS name in the cluster. |
| <span id="statusserver--port"></span>`port` | integer | yes | The INDI port of the `Service`, 7624. |
| <span id="statusserver--pod"></span>`pod` | string | no | The name of the server's pod. |
| <span id="statusserver--node"></span>`node` | string | no | The node that runs the server's pod. |

### status.devices[]

One device, with its phase.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="statusdevices--kind"></span>`kind` | string | yes | The device's kind. One of: `Mount`, `Camera`, `FilterWheel`, `Focuser`, `Rotator`, `DustCap`, `FlatPanel`, `PolarAligner`, `GPS`, `Dome`, `WeatherStation`, `Switch`, `Receiver`. |
| <span id="statusdevices--name"></span>`name` | string | yes | The device's name. |
| <span id="statusdevices--phase"></span>`phase` | string | no | The device's `status.phase`. One of: `Inventory`, `Idle`, `Starting`, `Connecting`, `Connected`, `Disconnecting`, `Error`. |

### status.display

The spec as a person reads it, with its units, for the printer columns.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="statusdisplay--latitude"></span>`latitude` | string | no | The latitude in degrees north or south, such as `51.4769° N`. |
| <span id="statusdisplay--longitude"></span>`longitude` | string | no | The longitude in degrees east or west, such as `0.0005° W`. |

### status.night

The night that ends next at the observatory's location. A `SetUp` with no `setUpUntil` expires at its end, and a reservation that still waits for `spec.requires` gives up then. When the operator can't find the next night, another one that it knows is here, such as the last one, and the `NightKnown` condition says why. It is absent until the operator knows one.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="statusnight--noontime"></span>`noonTime` | string | yes | The solar noon before the night. |
| <span id="statusnight--endtime"></span>`endTime` | string | yes | The end of the night: astronomical dawn. A night with none ends at the first of nautical dawn, civil dawn, and sunrise that it has, and otherwise at the solar noon after it. |
