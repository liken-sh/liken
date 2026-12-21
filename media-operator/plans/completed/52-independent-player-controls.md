# 52, A Player with an external volume control

Proposed and built through B on 2026-12-20. Two rooms switched to external
control. Playback continued through a Theater leader restart. We
skipped the rollback drill. [Plan 53](53-remove-legacy-control.md)
covers C.

A volume key can turn up the wrong speakers. Today a match between
a screen and a `Receiver` decides where the sound goes, even when
the person is listening on Bluetooth headphones. The player also
knows the volume scales of specific receiver drivers. Under
[root plan 99](../../../plans/completed/99-theater-operator.md), a provider will
decide which controls serve a room. Anyone will be able to supply
one without changing the player or connecting to its message bus.

## Choose a provider

Set `Player.spec.control` to `{mode: Local}` for the player's own
`Sink` objects. For external control, declare a `PlayerControl` in
`media.liken.sh/v1alpha1` in the player's namespace. Set its immutable
`spec.playerRef.name` to the player and set the player's control to
`{mode: External, name: studio}` for a control named `studio`. Both
references must agree. A separate resource will let the administrator
grant the provider permission to patch just this control's status
without granting it writes to players.

The two controllers will use separate field managers to apply their
own blocks of `PlayerControl` status. Each writer will serialize its
updates and include the latest requests alongside the facts it owns.

- Media will write `status.player` with the player's `uid`, `generation`
  and an opaque `session` unique to the binding. It will start a new
  session on replacement of either object, a change of binding or a
  change of screen. Removing the binding will clear this block.
- The provider will echo `session` in `status.provider` after reading
  current state. Its `leaseRef` will give the `namespace`, `name` and
  `holderIdentity` of its leader election `Lease`. Grant media a
  name-filtered list and watch in that namespace. A matching holder
  must renew within `leaseDurationSeconds` of `renewTime`.
- On expiry or a change of holder, media will discard pending writes
  and start a new session. The next leader must report afresh. Both
  sides will watch through client-go reflectors and check the binding
  and session before acting. Lease expiry will use a deadline.

## What the player reports

`status.player.screen` will give the allocated `node` and `monitor`.
It will name each allocated display claim as `namespace/name` in
`idleClaim` or `playClaim`. The screen identity alone will bridge
a gap of up to 90 seconds while the idle pod changes, then
disappear. The last known screen in `Player.status.screen` can
outlive this gap. Each entry of `sinks` will give the allocated
`request`, sink `name` and, when available, the audio device's
`monitor.liken.sh/id` as `monitor`. Keep the last allocation between
plays and invalidate it when the sink selection changes.

`active` will mean a `Play` is unfinished, including startup and pause.
`play` will give its `name`, `uid` and `phase` while active. `power`
will follow `spec.power`. `awake` will be false while off and otherwise
follow the panel desire since power-on. Preserve the previous value
until the retained desire arrives so a restart leaves a dark room dark.
A new player with no desire will default to awake when on.

Media will resolve remote focus and key mappings once. A press that
turns the player on will do nothing else. Power keys will still set
`spec.power` once per press. A new play will turn the player on.
Turning off will stop playback, put the screen to sleep and publish
`powerAsk.action: off` with `awake: false`. The provider will see
wake and playback starts as changes of `awake` and `active`.

For other initial presses media will send `inputAsk.action: ensure`
unless `status.provider.inputSelected` is true. Home will always send
`show`, including a home command without a remote. Ignore the command
echo of a remote press. Neither request will turn equipment on.
The provider can send `status.provider.screenAsk.action` of `Wake`
or `Sleep`. Media will relay it once on the non-retained power topic
for the bound screen. Sleep during playback will still have no effect.

Each request will carry an increasing `id` per kind and session and
an RFC 3339 `at` time. A reader will record the initial snapshot on
startup, rebind or watch recovery without acting on earlier requests
or power transitions. It will accept only newer IDs less than five
seconds old, once each. Only the latest of overlapping requests will
survive. A reconnect may lose a press. Replaying it could switch the
input back after someone selected another source.

## Where the level goes

A provider can omit `status.provider.volume` for local sound while
still handling the picture. During migration the theater provider
will keep today's screen match so a change of controller leaves
the same speakers in control. Choosing by sound path, including an
amplifier fed by the panel, will remain open in
[media plan 43](../43-the-level-follows-the-sound.md).

A reachable control will report `reachable: true`, absolute `level`,
boolean `mute`, inclusive limits `min` and `max` and positive `step`
in one device scale. Media will clamp to those limits and write
`status.player.volumeAsk` with absolute `level` and `mute`. Only media
will turn keys and MQTT commands into targets, as in
[root plan 77](../../../plans/completed/77-the-media-bus-stops-at-media-operator.md).
Held keys will step from the pending target, pace writes at 100 ms
and settle to the report after one second. Mute will ignore repeats.

Media will publish `(level - min) / (max - min)` and mute on the
retained volume topic. For `indicator: Player` the screens will draw
the bar. For `External` media will keep the existing wire value
`receiver` so deployed screens suppress it. The clients considered
in [media plan 51](../51-players-in-home-assistant.md) can use this same
topic and the existing commands.

A live provider reporting `reachable: false` or omitting volume will
return decoded sound to the sinks, each on its own scale. The first
sink will supply the displayed level. With no valid provider report,
an expired lease or invalid limits, media will disable volume and
publish `available: false` alongside the last level so clients can
gray it out. A route or scale change will discard pending targets.
Only a fresh reachable external control, `spec.passthrough: On` and a
single sink advertising the format will allow passthrough at startup.
If control disappears during passthrough, disable volume until it
returns. A sink cannot change the level of an encoded stream.

## Move one room at a time

**A.** Add the API, manual and client support. Omitted control will
keep today's behavior. In `Observe` the provider will read the existing
`Player`, `Play` and legacy sessions without a binding or device writes.

**B.** With each affected `Receiver` and `Television` held in
`spec.controlMode: Hold`, set explicit control on every affected player.
Media will stop legacy matching and screen relays, drain writes,
release its legacy sessions and clear `status.receiver`. Only then
will `Player.status.control` mirror the choice with `observedGeneration`.
Wait for that generation before selecting `Direct`. To reverse, return
to `Hold`, detach the provider, omit control and wait for media to
restore the legacy session and acknowledge `Legacy` before restoring
legacy device control.

**C.** Once every room has moved, omission will mean `Local`. Remove
equipment watches, permissions, types, driver tables and legacy status.
Update the manuals and test installation with no equipment CRDs.

Use `apiservertest` and fake time to cover focus, a held key across
handoff, lease loss, stale requests, replacement under the same name,
screen gaps and both fallback cases. In the lab, compare the level on
HDMI and Bluetooth, switch inputs by hand, restart each controller and
verify that the input stays put. Repeat the handoff in reverse.
