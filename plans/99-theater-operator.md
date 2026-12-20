# 99, Move room control to theater-operator

Proposed on 2026-12-20. The interfaces in A and the controller in B
are built. Hardware checks, migration and removal of the legacy path
are pending.

People should be able to use their receivers and TVs through
`equipment-operator` independently of `media-operator`. They should
also be able to choose what happens in the room when playback starts.

Today the two operators share the rules for a home theater.
`media-operator` records playback and screen activity in a `Receiver`
session. `equipment-operator` uses that activity to decide when to
wake the TV and switch inputs.

That split makes even basic hardware controls depend on playback
concepts. The receiver's session API requires a `Player` and an input
to change the volume. Without a player session, the HDMI-CEC adapter
reports standby even when another application is drawing on the screen.

`theater-operator` will own the rules for the room. Someone who wants
different behavior will be able to replace it and keep both the
player and the device drivers.

## Who decides

- [Equipment plan 22](../equipment-operator/plans/completed/22-independent-equipment-controls.md)
  will let any authorized client operate one device and see what
  happened. The drivers, connections, HDMI timing and device quirks
  will stay in `equipment-operator`.
- [Media plan 52](../media-operator/plans/completed/52-independent-player-controls.md)
  will let a player use its own sinks or name a `PlayerControl`.
  Media will own focus, playback, screen power, key repeats and the
  existing MQTT topics. It will decide whether a stream can pass
  through using the sink formats and the availability of external
  volume control.
- [Theater plan 00](../theater-operator/plans/00-design.md) will bind
  the two in a `Theater`. For example, when playback starts, theater
  will decide which input to select. When the TV selects that source,
  theater will ask the player to wake its screen.

`library-operator`, audio, display and the OS will need no change.
As in [root plan 77](completed/77-the-media-bus-stops-at-media-operator.md),
media alone will publish player volume. A later theater state topic could
let Home Assistant dim the lights. That can wait until the move works.

## How we will release it

We will pin each component's Flux `OCIRepository` to its published
deploy artifact before changing a room. Record the previous versions
and manifests privately. Each stage will use development builds from
`main`, then one CalVer tag after the drills pass. Unchanged components
will keep their versions. Check the published artifacts for each
component and wait for each rollout before changing the next pin.

On the test cluster we will install the schemas, check permissions and
exercise the handoff with fixtures. That will prove the deployment.
On a home cluster with real equipment we will change one idle room at
a time. Watch the device reports, the wire and the picture. Record
the versions, actions, results and any untested hardware in the drill
notes. Stop at the first unexpected wake, route change, double press
or lost manual adjustment.

### A. Add the interfaces

The [first equipment build](../equipment-operator/plans/completed/23-main-zone-volume.md)
adds independent volume and mute. Leave media pinned. The equipment
Deployment and CEC DaemonSet use the same image. In the fleet overlay,
keep the DaemonSet on its current image for this first drill. Stopping
an idle CEC pod can send Inactive Source. Check the rendered manifests
before applying them.

Install the receiver CRD before the Deployment. The Deployment uses
`Recreate` and controls every receiver, so choose a time when all
rooms are idle. Wait up to two minutes for the rollout and the
previously reachable receivers. Verify that the rooms stayed as they
were. Try [direct volume control](../equipment-operator/docs/content/docs/guides/set-the-receiver-volume.md)
on one receiver at a time. Lower the level by a half step where
supported and a whole step on an integer scale. Check mute alone and
a level change while muted. Confirm that the input and the other
room stayed put. Turn the physical knob and restart the Deployment.
Check that the chosen level survives, then hold a key on the old remote.

If a check fails, stop sending commands and restore the previous
equipment pin. Check the level with the physical remote before
unmuting. No application will depend on the new fields yet. After
both passes, remove the DaemonSet override in a separate idle window
and verify TV selection and standby on each route.

The [second equipment build](../equipment-operator/plans/completed/24-main-zone-route.md)
adds power, input and sound mode. Verify that a session still controls
its receiver even when the player sleeps. On an idle receiver without
a session, [choose an input](../equipment-operator/docs/content/docs/guides/choose-a-receiver-input.md)
and check that a later manual selection survives a controller restart.
Keep media pinned and leave existing sessions in place.

The [third equipment build](../equipment-operator/plans/completed/25-television-power.md)
adds TV power commands. Install the Television CRD before updating
the CEC pods. Leave media pinned. Check that a TV with a session
rejects a direct read even when the player sleeps. On an idle TV
without a session, [read the power](../equipment-operator/docs/content/docs/guides/control-tv-power.md)
and compare the reply with the screen. Try a wake and standby.
Image View On can switch inputs. Check the input after waking.

During one CEC rollout the picture disappeared while playback kept
running. A change of source was recorded, but the cause is unconfirmed.
Schedule CEC updates between plays and check the picture at the TV.

The last part of A adds source readiness, display selection and the
temporary handoff controls in equipment and `PlayerControl` in media.
Install equipment before media. Test the previous media with the new
equipment, then both new versions with no manifest changes. Confirm
that only the old sessions drive existing rooms. Prove independent
operation with each application absent. Release A will be the fallback
through the migration.

### B. Compare, then move one room

Install theater and declare one `PlayerControl` and one `Theater` in
`Observe` for each player that uses equipment. Copy the wiring,
volume ceiling and step. For a receiver that draws its own volume
bar, set the new indicator to `External`. Leave the player on its
old controls. Compare a playback start, a screen wake, Home from a TV
app, off and a manual input change. Resolve every difference and
repeat missing observations. Confirm no provider or device writes.

Apply the following changes in order in the fleet configuration.
At each step wait up to two minutes for the current generation on
every affected object. A timeout will stop the move. Keep remotes idle
and finish playback first.

1. Set `spec.controlMode: Hold` on the receiver and any TV. Wait for
   `status.controlMode: Hold` and `ControlReady=True` on both.
2. Set the player's control to `External` with the named binding.
   Wait for `status.control` to acknowledge it and the old sessions
   to clear. Leave unrelated players alone.
3. Move the devices to `Direct` and wait for the same acknowledgments.
   Set the theater to `Control`. Wait for `Ready=True`, a fresh
   provider report and matching volume. The switch itself must be quiet.

Start with a receiver that supports standby. The second pass will
use an amplifier that stays on. Off should put the TV in standby
in both cases. Only the first receiver should go into standby. Run
each pass with its own TV and remote because the CEC replies can
differ. Check that the other room stays unchanged.

Try a cold start, pause, stop, Home, explicit power off, a TV input
selection and a turn of the knob. Verify decoded audio, passthrough where supported,
an unreachable receiver, a screen pod replacement and a leader restart
while playing and while dark. Check one effect per action, silence on
restart and that ending playback leaves another source alone.

**Rehearse rollback in that room.** Set theater back to `Observe` and
wait for `Observing=True`. Hold both devices, remove the player's
control selection, wait for `Legacy` and the restored receiver session,
then return both devices to `Legacy`. Verify the old remote and TV.
If a step stalls, leave the devices held and restore the working
controllers before continuing. Repeat the forward move and use the
room normally before moving the next one.

### C. Remove the old path

Require a successful reversal and forward move, a normal viewing
session on each migrated route and no remaining legacy consumers.
Make local-only players explicit. Save the working B manifests.
First roll out theater able to use either acknowledged direct devices
or the new direct-only API. Then remove media's equipment watches,
permissions and session writes. Finally roll out equipment that
accepts the explicit `Direct` selection and ignores the old sessions.
Keep the B schemas in the fleet overlay until the old pods are gone.
Then drop the mode selections and switch to the C schemas. Repeat
the cold start and restart drills.

If cleanup fails, stop theater writes, restore the B schemas and
explicit direct selections before starting B's controllers. Confirm
the bindings before returning theater to control. We will retire
the transition code once these checks pass.
