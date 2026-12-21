# 99, Move room control to theater-operator

Proposed and built on 2026-12-20. A home cluster ran both wake
strategies under Theater control. The leader restarted during playback
without interrupting picture or sound. A second restart left both
screens asleep and preserved the receiver inputs and volume. Both
testbed players acknowledged local control. The second route needed
an extra input request to restore the picture after a deep wake.
See the drill notes below for the remaining checks.

People should be able to use their receivers and TVs through
`equipment-operator` independently of `media-operator`. They should
also be able to choose what happens in the room when playback starts.

The two operators used to share the rules for a home theater.
`media-operator` recorded playback and screen activity in a `Receiver`
session. `equipment-operator` used that activity to decide when to
wake the TV and switch inputs.

That split made even basic hardware controls depend on playback
concepts. The receiver's session API required a `Player` and an input
to change the volume. Without a player session, the HDMI-CEC adapter
reported standby even when another application was drawing on the screen.

`theater-operator` owns the rules for the room. Someone who wants
different behavior can replace it and keep both the
player and the device drivers.

## Who decides

- [Equipment plan 22](../../equipment-operator/plans/completed/22-independent-equipment-controls.md)
  lets any authorized client operate one device and see what
  happened. The drivers, connections, HDMI timing and device quirks
  stay in `equipment-operator`.
- [Media plan 52](../../media-operator/plans/completed/52-independent-player-controls.md)
  lets a player use its own sinks or name a `PlayerControl`.
  Media owns focus, playback, screen power, key repeats and the
  existing MQTT topics. It decides whether a stream can pass
  through using the sink formats and the availability of external
  volume control.
- [Theater plan 00](../../theater-operator/plans/00-design.md) binds
  the two in a `Theater`. For example, when playback starts, Theater
  decides which input to select. When the TV selects that source,
  Theater asks the player to wake its screen.

`library-operator`, audio, display and the OS needed no change.
As in [root plan 77](77-the-media-bus-stops-at-media-operator.md),
Media alone publishes player volume. A later theater state topic could
let Home Assistant dim the lights. That can wait until the move works.

## How to move a cluster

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

The [first equipment build](../../equipment-operator/plans/completed/23-main-zone-volume.md)
adds independent volume and mute. Leave media pinned. The equipment
Deployment and CEC DaemonSet use the same image. In the fleet overlay,
keep the DaemonSet on its current image for this first drill. Stopping
an idle CEC pod can send Inactive Source. Check the rendered manifests
before applying them.

Install the receiver CRD before the Deployment. The Deployment uses
`Recreate` and controls every receiver, so choose a time when all
rooms are idle. Wait up to two minutes for the rollout and the
previously reachable receivers. Verify that the rooms stayed as they
were. Try [direct volume control](../../equipment-operator/docs/content/docs/guides/set-the-receiver-volume.md)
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

The [second equipment build](../../equipment-operator/plans/completed/24-main-zone-route.md)
adds power, input and sound mode. Verify that a session still controls
its receiver even when the player sleeps. On an idle receiver without
a session, [choose an input](../../equipment-operator/docs/content/docs/guides/choose-a-receiver-input.md)
and check that a later manual selection survives a controller restart.
Keep media pinned and leave existing sessions in place.

The [third equipment build](../../equipment-operator/plans/completed/25-television-power.md)
adds TV power commands. Install the Television CRD before updating
the CEC pods. Leave media pinned. Check that a TV with a session
rejects a direct read even when the player sleeps. On an idle TV
without a session, [read the power](../../equipment-operator/docs/content/docs/guides/control-tv-power.md)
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

The rollout continued forward after the successful handoffs. Save
the working manifests and verify every room before removing the old
API. If a step stalls, keep the devices held and inspect their current
conditions before continuing.

### C. Remove the old path

Make local-only players explicit with `spec.control.mode: Local`.
Check that every other player acknowledges its named `External` control
at the current generation, that the provider echoes the player session
and names the current leader, and that no equipment retains a player
session. Check `Ready` in each room. Record power, input and volume
before the rollout. Keep both screens idle while replacing Media and
Equipment. The CEC adapters disconnect during an update.

Keep the B deploy artifacts, including their CRDs and permissions,
while changing the controller images. Wait for each rollout and check
the rooms before moving to the next one.

1. Start the transition build of Theater. It accepts either an explicit
   `Direct` selection acknowledged by the old controller, or the new
   `DirectControl` reason on `ControlReady=True`. Both must match the
   device generation. Missing fields alone cannot identify a new
   controller. The old controller defaulted to player sessions.
2. Start Media without the equipment watches and session writes.
   Verify that all local and external players recover. The media
   [implementation](../../media-operator/plans/completed/53-remove-legacy-control.md)
   explains why the player retains its control acknowledgment.
3. Replace the CEC pods before the Equipment deployment. An old adapter
   stops answering when the new deployment drops the mode acknowledgment.
   Wait for every bound receiver and TV to report
   `DirectControl` and for each room to be ready.
4. Switch to the C deploy artifacts. The new schemas must be in
   place **before** deleting `spec.controlMode` from the fleet.
   The B schema requires a detour through `Hold`. Remove the old
   receiver volume step and indicator too. Keep any hardware ceiling.
   Verify that Media has lost its equipment permissions and Theater
   no longer watches plays.
5. Retire the transition check in Theater after both device types
   have the new acknowledgment. Repeat wake and leader checks. Keep
   an eye on the picture as well as device reports.

### Drills

The [transition build](https://github.com/liken-sh/liken/commit/600cb6545255ab0c4f87d88224cfebc255498384)
ran on the testbed and a home cluster. Both local players on the
testbed recovered. A server dry run accepted a receiver, TV,
player control and room. On both clusters Media lost its equipment
permissions and Theater lost its watch on plays.

Both home adapters rejoined before the new Equipment deployment
started. The old controller reported `WaitingForAdapters` until
that deployment took over. All four bound devices then reported
`DirectControl`. The rooms recovered without changing inputs or
volume. One TV stopped reporting power after the adapter restarted.
Its adapter still held a logical address and could accept a wake.

The first route passes video through a receiver. In one cold start
the TV and receiver both asked for the active source after the screen
had gone idle. The adapter stayed silent and the TV picked a streamer.
After [the CEC fix](https://github.com/liken-sh/liken/commit/4779528ac7dad959a97d0f3212adc5ba42c39daf),
both requests got a reply in about 110 ms. The TV selected the right
input and the picture stayed up. See also the
[receiver-first wake](../../theater-operator/plans/completed/01-receiver-first.md).

In another run, Flux reconciled the player and its power went from
`Off` to the default `On`. For a standby drill use the remote and
check that `spec.power` stays `Off` across a reconciliation. A
temporary patch can disappear. An apply with a dedicated field
manager preserved standby through the next reconciliation.

Both active-source requests got replies again. About 14 seconds
after the TV wake request, the TV sent Set Stream Path for the
streamer. The streamer claimed Active Source one second later.
Equipment reported `Chosen`. After the first ten seconds, the
[CEC guard](../../equipment-operator/cecnode_source.go) respects a
TV's explicit route because the input menu sends the same message.
Check the picture even when the CEC replies look right.

The second route carries HDMI straight to the TV and returns audio
over optical. In Observe the wake and playback decisions matched the
previous sessions. A person verified both picture and sound. Switching
to Control left the TV asleep, the amp on optical and its volume
unchanged. A theater takeover alone cannot prove the next wake.

During a deep wake in Control the second TV reported itself as
Active Source about 23 seconds after the request. Equipment treated
that as an input choice and stopped the wake. The TV showed no
signal. The player still had a browser surface and a ready HDMI
source. A single `show` command restored the picture. Playback then
started with the amplifier on optical. This recovery required an
extra command. The [adapter](../../equipment-operator/cecnode_source.go)
cannot tell this announcement from a person selecting the tuner.

On the first route after the upgrade, the streamer took the input
6.1 seconds after the adapter's first claim. This time the adapter reclaimed it. The
picture flickered and returned without a second press. The receiver
reported Dolby Digital Plus during playback. Replacing the browser
while paused preserved the playback pod and sent no device command.
The next Theater build also preserved the paused playback position.
See [plan 100](100-held-volume-through-a-provider.md) for a volume
regression during the drill.

A later leader change on the second route revealed why the wire
matters. The playback pod stayed up and the position advanced. Yet
the adapter sent Inactive Source about 280 ms after the new leader
took the lease. The TV claimed the input 2.4 seconds later. Home
restored the picture. No power or input command had caused the
switch. Releasing the old player session briefly removed the TV's
ready source before the next session restored it.

Check the whole stream of TV status changes during a handoff. When
only the session changes and the same picture is still visible,
the ready source should remain in place. Still retire pending
commands. A dark screen, a different binding or an actual release
must still give up the source.

No rollback rehearsal was run. The remaining live checks include a
manual TV input change, receiver disconnection and a screen replacement
during active playback. The automated tests exercise ownership changes,
stale commands and controller restarts without reaching a device.
