---
aliases: [/docs/reference/dome-and-mount-locks/]
title: The dome and mount locks
weight: 50
---

# The dome and mount locks

The dome and the mounts of an observatory lock each other out of
moves that would damage the equipment. While an `Observatory` has a
`Dome`, a mount refuses to unpark while the dome is parked or moving, so the mount cannot swing into a closed roof. A dome
refuses to park while the mount of a reserved telescope in the
observatory is unparked or moving, so the dome cannot close on a moving
telescope. No field turns these locks off. INDI's drivers enforce both
locks, and the operator sets the lock policy in each driver and passes
each driver the park states it needs to read:

- Each mount's `DOME_POLICY` is `DOME_LOCKS`. The mount refuses to
  unpark while a dome is parked or moving. The mount does not park
  when the dome parks. In INDI, that is the job of the watchdog
  driver.
- Each dome's `MOUNT_POLICY` is `MOUNT_LOCKS`. The dome refuses to
  park while the mount of any reserved telescope in the observatory is
  unparked or moving.
- Each dome's shutter follows its park state:
  `DOME_SHUTTER_PARK_POLICY` has `SHUTTER_CLOSE_ON_PARK` and
  `SHUTTER_OPEN_ON_UNPARK` both On. The driver applies this policy
  itself, also while the operator is down, but only when its park state
  changes. So a dome's `state` action also sets `DOME_SHUTTER`: after
  `state: Unparked` the shutter is open, and after `state: Parked` it
  is closed. The simulator starts unparked with its shutter closed,
  and the `state: Unparked` activation of `examples/simulators.yaml`
  opens the shutter.

The operator treats a dome as connected only when its `MOUNT_POLICY` is
`MOUNT_LOCKS`, and no action moves the dome before that. When a driver
defines the property late, or another INDI client changes it, the
operator writes the policy again. A driver that has no `MOUNT_POLICY`
has no lock, so only the order of the procedures keeps such a dome off
the mount.

In an observatory with no dome, each mount's `DOME_POLICY` is
`DOME_IGNORED`. INDI's mount starts locked and unlocks only when a
dome reports that it is unparked, so a mount under `DOME_LOCKS` with no
dome to report never unparks. The observatory then has no
`LocksRelayed` condition.

When an observatory's last `Dome` is deleted, the operator writes
`DOME_IGNORED` to each running mount of the observatory immediately,
because a mount under `DOME_LOCKS` would otherwise stay locked to the
parked state that the deleted dome last reported. A `Dome` declared
during a session takes effect in the next session, when the
`Configure` step writes `DOME_LOCKS`. After each policy write
the operator saves the driver's configuration. Without the save, the
driver loads its older saved policy again when the next client, such as
PHD2 or KStars, connects to it.

A driver reads another device's park state from its own INDI server,
but the dome runs on the observatory's server and each mount runs on
its telescope's server. So the operator relays the park states between
the servers:

- Each mount receives the state of the domes, under the device name in
  its `ACTIVE_DEVICES.ACTIVE_DOME`.
- The dome receives one combined state for all the mounts, under the
  device name in its `ACTIVE_DEVICES.ACTIVE_TELESCOPE`. The state is
  unparked while any mount is unparked or moving. The rules below say what
  counts for a mount that doesn't report.

A dome that does not report its park state counts as parked. For a mount
that does not report, the last report counts. The operator keeps it in
the `Mount`'s `status.lastPark`:

- **`Parked`.** The mount counts as parked, so the dome can close over it.
  The machine of a mount can lose its power just before the rain, and the
  roof must not stay open for that.
- **`Unparked`.** The mount keeps the dome open. This is also what
  `lastPark` says for a mount that moves, and from when the operator
  sends an unpark until the driver reports where the mount is.

`Parked` counts only while the operator can't read the mount's driver. A
driver that is connected and defines no `TELESCOPE_PARK` can move the
mount without a report. The operator then removes `Parked` from
`lastPark`, and the mount counts as one that never reported.

**One risk remains.** Somebody can move a mount with its hand controller,
or with another INDI client, after its last report. `lastPark` still says
`Parked`, and the roof then closes over a mount that isn't parked. So when
a mount's driver is down, leave the mount parked, or switch off the power
of the roof's motor before you move the mount.

`lastPark` can also be out of date when another client unparks a mount
while the API server is away, and both the operator and the mount's driver
end before it is back.

**A dome needs a trigger for the rain.** When a mount's pod is gone at the
end of a session and no trigger closes the dome, `StopSite` closes it only
after the mount's park has timed out, which takes 10 minutes by default.
[Automate the equipment](/docs/guides/automate-the-equipment/) shows a
trigger that closes the dome.

When the driver comes back during the closing and reports that the mount is
unparked, the dome's move still goes to its end, because a roof that turns
round halfway can stop anywhere. The summary of the dome's run then names
the mount, such as `parked Dome lab, but Mount east reported before the end
that it is not parked`.

A mount that never reported a park state, or whose `Parked` the operator
removed, counts as unparked, because it can be in any position, until one
of these is true:

- The session never connected the mount, for example because its
  reservation still waits in `Requires`, or because the mount's pod
  never started.
- The mount's own `deactivation` ran, and its `state: Parked` is `Done`.
- The `Deactivation` step has ended, and the mount's `deactivation` has
  no `state: Parked`.

A person can delete a `Mount` or a `Dome` during a session, alone or
together with its reservation, or edit it so that it belongs to another
INDI server. Its state still counts on the first server while its
driver's pod runs there, because the device can move until its
`deactivation` parks it.

A mount's driver stops with its session, and then reports nothing. The
operator keeps the `Observatory` where the driver ran in
`status.lastObservatory`. While `lastPark` is `Unparked`, the mount keeps
that observatory's domes open, also after you delete its `Telescope`,
give the `Telescope` another `spec.observatory`, or give the `Mount`
another `spec.telescope`, unless its `deactivation` has no `state: Parked`.
The mount counts in the other observatory from when a session starts its
driver there, and no longer in the first one. The operator can't see
whether you carried the telescope, so park the mount before you reserve it
under another `Observatory`. An unparked mount without a session happens
when somebody removed the reservation's finalizer before the mount
parked. To free the dome, reserve the telescope again and end the
reservation, so that the mount parks. The `LocksRelayed` condition names
the telescope, and [The dome does not close after a reservation was
removed](/docs/guides/troubleshoot/#the-dome-does-not-close-after-a-reservation-was-removed)
gives the steps.

The operator also keeps the finalizer on such a `Mount`, so the dome
still refuses to park after you delete the `Mount`. [A delete does not
finish](/docs/guides/troubleshoot/#a-delete-does-not-finish) says what
to do.

The `Observatory`'s `LocksRelayed` condition reports the relay. It is
`True` with the reason `Relayed` while the operator relays each state,
and its message names what it relays. It is `False` with the reason
`Waiting` while a device does not report what the relay needs, and
with the reason `Idle` while no dome or mount runs. While the operator is down, each driver keeps
the last state that the operator relayed, and a later park or unpark is
not relayed. A driver that restarts loses that state, and the
operator relays it again when the driver connects.

When a driver refuses a move under a lock, it sets the property to
`Alert`, and the operator posts a `Warning` `Event` on the device:
`MountUnparkRefused` on the `Mount`, or `DomeParkRefused` on the
`Dome`. The action of the procedure that requested the move fails, and
its summary gives the same explanation as the `Event`, such as
`state: Parked: Dome lab refused to park, because Mount east is unparked or moving`.
When a trigger's dome park is refused, the summary adds that you can
set `after: [{kind: Mount}]` on the dome's park so that it runs after
the mounts park. A trigger needs this because the operator starts the
runs of a trigger on every resource at the same time. Deactivation
parks the telescope's devices, such as the mounts, before it parks the
observatory's devices, such as the dome.
