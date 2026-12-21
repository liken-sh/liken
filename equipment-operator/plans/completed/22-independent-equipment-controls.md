# 22, Control a receiver and TV independently

Proposed and built on 2026-12-20. [Equipment plan 23](23-main-zone-volume.md)
covers main zone volume and mute. [Equipment plan 24](24-main-zone-route.md)
adds receiver routes and driver capabilities. [Equipment plan 25](25-television-power.md)
adds TV power commands. A session blocks direct routes and TV power
commands until the handoff described below. The operator also supports
display selection, source readiness and a handoff through `Hold`.
The physical device drills and the removal of the session path in
release C remain in [root plan 99](../../../plans/completed/99-theater-operator.md).

A receiver session names a `Player` and an input even when
someone wants to operate a receiver on its own. A CEC
adapter reports Standby without a session even when another application
draws on the screen. Under [root plan 99](../../../plans/completed/99-theater-operator.md),
a client will control either device alone. `theater-operator` will decide
which devices to use together and when to act.

## One command at a time

A client will patch one entry in `status.commands` on the device. Each
entry will hold one complete request with a fresh opaque `id` and an
RFC 3339 `at` time. Requests will expire after five seconds. The
following entries will be independent so a volume press can never
replace a pending input change.

| Device | Entry | Fields in addition to `id` and `at` |
| --- | --- | --- |
| `Receiver` | `route` | Any of `power`, `input`, `soundMode` for the main zone |
| `Receiver` | `volume` | Absolute `level`, `mute`, or both |
| `Television` | `power` | `Read`, `On` or `Standby` in `power`, optional `display` for a wake |
| `Television` | `show` | The `display` to bring to the front |

As in [root plan 77](../../../plans/completed/77-the-media-bus-stops-at-media-operator.md),
a held key will leave the GitOps declaration and `metadata.generation`
alone. Trusted clients will need get and watch on the object and patch
on its status. RBAC grants that patch for the whole status. Each will
use a merge patch with `metadata.resourceVersion`, clearing omitted
fields in its entry with null. Server-side apply would give one client
ownership of the volume control. After a conflict, a client will reread
the device and recompute a still current request. A newer command in
that entry will supersede the old one. Other status writers will patch
only their own fields.

The operator will record `status.results.<entry>` with the same `id`
and `result` of `Started` before sending, conditional on the object UID,
version and current request. It will finish with `Sent`, `Unchanged`,
`Rejected` or `Failed` and a reason. `Sent` will mean the driver
accepted the command. A Denon driver queues the write. A WiiM driver
can show an accepted value before reading it back. Clients will watch
the matching result and device reports with a deadline. A replaced
request may have no result. They will never resubmit a press after a timeout.

On startup, ownership change or a watch gap, the writer will take the
first list as its baseline. It will skip existing commands, including
an interrupted `Started`, because a device may already have acted.
It will cancel superseded work, check the UID and request again before
each send and retry failed status writes alone. Reconnection will
never replay a command from a previous connection.

## At the receiver

`status.zones.main` will remain the reading, including changes made
with the knob. `status.capabilities` will report `standby`, supported
inputs and sound modes where known, and the volume range and smallest
step in receiver units. Unknown limits will stay absent. The operator
will enforce the declared volume ceiling. A client can choose a lower
ceiling, key increments and overlays. The driver will check the
hardware range and convert levels to native steps.

A route will wait for reachability and the first read, then serialize
power, input and sound mode in that order. The operator will accept
`On` or `Standby`, reject standby combined with input or mode, and
reject standby once on a WiiM that lacks it. After power on it will
wait up to ten seconds for `On`, then try the input as it does today.
It will compare modes through the driver. An input request without
power will skip both input and mode if the receiver is off or already
on that input at send time. A client can read the machine, monitor and
preferred mode from `spec.inputs` and include the mode in a route.
Volume alone will never switch an input. While waiting for a volume
report or one second, whichever comes first, the operator will keep
only the newest unsent volume. It will leave a later knob change alone.
Settings, secondary zones and wiring will remain separate.

A new `spec.power` edit will take precedence over pending commands.
The receiver will retain `status.settledPower` and the TV will retain
`status.powerGeneration`. A command will leave the declaration alone.
Once settled, the operator will never reassert it on drift or restart.

## At the TV

A client will publish `{ready, claim}` in `Television.status.sources`
keyed by `Display` name. Readiness will lapse when the named claim
(`namespace/name`) has no entry with a nonempty `region` in
`Display.status.surfaces`.
The client will clear readiness on sleep. Clearing it with Standby in
one patch will suppress Inactive Source. Only the current adapter
in `Control` mode will answer for it. It will use the physical address
from the display and the wiring in `status.displays`. A ready source
will report On. Only the active one will answer Request Active Source.
On loss of readiness it will withdraw once and leave the TV on.

Each adapter will write the latest `{id, action, cause, at}` in
`status.requests` keyed by display. Set Stream Path to a sleeping
source will request `Wake` and report a transition to On while waiting.
Broadcast Standby or standby from the TV to an awake source will
request `Sleep`. Clients will ignore requests present on their first
list and react once per new ID. The CEC receive loop will never wait
for an API write. A TV that goes dark silently will need an explicit
`Read`. The matching result will carry `power` if known. A caller can
stop waiting after three seconds.

Power alone will use the existing bounded CEC power sequence. A wake
with a display can turn the TV on before the screen can draw. It will
wait for source readiness before announcing Active Source. It will
retain the two-minute freshness limit and startup guard and yield
to a person's input choice.
After the TV selected the source itself, Active Source will suffice.
Only a successful wake through a receiver will request System Audio
Mode as in [equipment-operator plan 18](18-system-audio-mode-on-the-wake.md).
For an already awake source, `show` will send Image View On followed by
Active Source even when the TV reports On, to leave an internal TV app.
It will do nothing during a wake. Standby will cancel a pending wake.

## Change owners

Release A will add `spec.controlMode` to both devices. Its default,
`Legacy`, will keep today's sessions and allow independent volume changes.
`Direct` will accept only the new path. Each transition will pass through
`Hold`. The leader and every responsible CEC pod will stop accepting
actions, cancel queued work and drain sends, timers and writes before
acknowledging the new mode.
In `Hold` they will observe only. Clients may still stage state.
On rollback, `media-operator` will restore the receiver session in
`Hold`. The leader will derive the TV session. Both workloads will
adopt it silently before acknowledging `Legacy`.
No historical wake, key press or screen request will run.
The leader will publish `status.controlMode` and `ControlReady=True`
for the current generation once all owners agree. Missing acknowledgements
will block handoff. Each owner will baseline both paths on entry,
including power generations, so a mode edit cannot wake a device.

In release B the installer will move one idle room at a time, wait for
both devices in `Hold`, switch writers and wait for `Direct` before
resuming. Rollback will follow the same steps toward `Legacy`. Release C
will remove the gate, sessions, `screenAsk` and remote volume policy
after migration. The independent controls and volume ceiling will remain.

## Proof

With `apiservertest`, fake receivers, `cectest` and a fake clock, tests
will race two clients and a knob change, interrupt a wake at handoff,
restart after a send and replace an object under the same name. They
will assert the exact wire traffic including silence in both directions
through `Hold`. The install guide will start with equipment alone.
On hardware, use its `kubectl` examples without media or theater to
route and mute a receiver, turn its knob, select a display from the TV
and verify the return request and the source's power on the wire.
Repeat through migration and rollback with a room idle.
