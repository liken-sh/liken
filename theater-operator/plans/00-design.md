# 00, A `Theater` will control the equipment for one `Player`

Proposed and built on 2026-12-20. Hardware checks are pending.

Home should bring the picture back from a TV app even when the receiver
already has the right input. Today `media-operator` recognizes the press
and `equipment-operator` decides what to send to both devices. Neither
can change the rule alone. Under [root plan 99](../../plans/99-theater-operator.md),
`theater-operator` will make that decision. Someone who wants different
behavior will be able to replace it without replacing playback or the
device drivers.

## Declare the room

A cluster administrator will declare a `PlayerControl` and a namespaced
`Theater`. Only people trusted to operate cluster equipment should have
permission to create or edit these bindings. A namespace limits which
`Player` a room can use. The devices belong to the whole cluster.

```yaml
apiVersion: theater.liken.sh/v1alpha1
kind: Theater
metadata:
  name: studio
  namespace: media
spec:
  mode: Observe
  playerRef: {name: studio}
  controlRef: {name: studio}
  receiverRef: {name: amplifier}
  input: MPLAY
  televisionRef: {name: panel}
  displayRef: {name: acm-0001-receiver}
  volume: {target: Receiver, max: 70, step: 1, indicator: Player}
```

The `Player` and `PlayerControl` must be in the room's namespace. Both
`playerRef`s must name the same player. The named `Receiver` input's
`machine` and `monitor` must match the screen's node and monitor.
A receiver can present the same EDID on every input. Matching the
monitor alone could switch the room to the wrong machine. Omit both
TV and display references for a receiver alone. Otherwise the
`Television` must be `InCharge` and list that monitor as the named
`Display` in `status.displays`.

## Who can act

One separately installed `Deployment` will elect a leader by `Lease`.
It will use `kubernetes/informer` to watch all rooms, their references
and `Play` objects in `Observe`. It will need permission to
manage `Theater` finalizers, post `Event`s and patch status on
`Theater`, `PlayerControl`, `Receiver` and `Television`. RBAC grants the
whole status. The leader will write only its own fields and will need
no access to the media broker, the host network or a CEC adapter.

In `Observe`, the default, the leader will write only its own status,
events and election records. It will compare the declared route and
proposed actions with the legacy sessions, using the `Player`, its
unfinished plays and each new session request. `status.comparison`
will record the last trigger, both decisions and the last mismatch.
A missing observation will count as unknown. For example, neither
the reported input nor a session proves the TV showed the picture.
Once legacy sessions go away, observers will use `PlayerControl` for
the proposed decisions and leave the legacy comparison absent.

In `Control`, the leader will reject every overlapping claim on a
`Player`, `PlayerControl`, receiver, TV or display across all rooms in
that mode. It will check the `Player`'s acknowledgement of `External`
with the named control, the player UID, generation and session. During
migration each bound device must acknowledge `Direct` and report
`ControlReady=True` for its current generation.

`Ready` will report whether the selected mode can run. A missing
reference, wiring mismatch, conflict or incomplete handoff will set
`Ready=False` with the cause and stop control. On release, deletion
or rebind, the leader will cancel pending work, drain writes and remove
its provider report and source readiness before releasing the binding.
It will record the bound UIDs in status and keep a finalizer through
cleanup. The room will report `Observing=True` only after the leader
has stopped control writes and released the binding. Both conditions and
`status.observedGeneration` will identify the generation acknowledged.

## When to send a command

On election, a watch gap, a change of mode or a new binding, the leader
will adopt the flags and request IDs it finds. It will publish current
reports without waking the room or replaying a press. A replaced object
will have a new UID even when its name stays the same. Each new request
will count once within its session and expire after five seconds.
A later turn of a knob or change of input will stand.

The leader will serialize power and input decisions per room. Each
command will keep one ID through a version conflict or uncertain write.
After a reread, only a still current, unwritten decision can proceed.
A newer command will supersede it. `status` will distinguish the last
requested route, the matching results and the observed power and input.
A missing or failed result will never trigger another send. Condition
transitions will post `Event`s. Individual presses will go to the log.

- **Wake.** When either `active` or `awake` rises, even if the other
  was already true, the leader will request one receiver route with
  power `On`, input and the input's sound mode. By default it will ask
  the TV to wake and show the display at the same time. A room can
  [wake the receiver first](completed/01-receiver-first.md) to give the
  HDMI link time to settle. Both flags rising together will count once.
  While either flag holds, the leader will report readiness
  for the visible `playClaim` or `idleClaim` in `Display.status.surfaces`.
  When both fall, it will withdraw readiness and cancel the wake,
  leaving the equipment on.
- **Power off.** An explicit `off` request will take priority over the
  flags. For a readable TV, including `NoPowerStatus`, the leader will
  request `Read`, wait up to three seconds for that ID and fall back to
  the last TV power. `On` and `ToOn` will mean on. Without TV power it
  will use the reachable receiver. If the room is off or neither device
  reports power, it will stop there. Otherwise it will request TV
  standby and withdraw readiness together, and request standby from a
  reachable receiver if it is on and supports standby.
- **Input.** An `ensure` will select the input and its sound mode only
  if the receiver is on and reports another input. Home's `show` will
  also ask the TV to show a ready source, even if the receiver already
  reports that input. An ongoing wake will cover the press. A failed
  show will never switch the TV later.
- **TV remote.** For the bound display only, a fresh `Wake` or `Sleep`
  from `status.requests` will become a provider `screenAsk` with the
  original time. Media will relay it to the screen. Its response will
  drive readiness. Standby from the TV will leave `Player.spec.power`
  alone. A silent TV remote change can still go undetected.

The leader will use the screen in `PlayerControl.status.player`, which
media will keep through an allocation gap for up to 90 seconds. Rewiring
will still invalidate a match during the gap. After expiry the leader
will release the route. A returning screen will establish a new baseline.

## Who sets the level

The provider report will echo the session and identify the leader's
`Lease` and holder. It will report `inputSelected` for a reachable match
and the main zone's actual volume and mute, even between plays. The
room's ceiling and step will use receiver units within the advertised
range. An unknown maximum will require an explicit ceiling. The step
will default to one. `External` will suppress the player's volume bar
when the receiver draws its own. The leader will forward the latest
absolute level and mute together. Media will keep key repeats, pacing,
settling and publication on MQTT.

The default `spec.volume.target` will be `Receiver`, preserving today's
screen match. For separate speakers, choose `Sinks` and the provider
will omit volume. Automatic selection will remain open in
[media-operator plan 43](../../media-operator/plans/43-the-level-follows-the-sound.md).
If the receiver is unreachable, media will adjust the sinks for decoded audio.
Loss of the provider's lease will mean control is unavailable. Media
will require fresh, reachable external volume control for passthrough
at play start. A sink cannot change the level of an encoded stream.

## Proof and manual

Tests with `kubernetes/apiservertest` and a fake clock will check the
commands and silence for each case above, including competing rooms,
a leader change during a power read, delayed results and the gap
deadline. On hardware, compare Home from a TV app with an ordinary
press, select the source from the TV and restart each operator during
playback and with the room dark. Check the wire traffic and the picture.

The manual will have guides named “Install the theater operator”,
“Declare a theater”, “Move a room to theater control” and “Trace a
remote press”, plus the generated `Theater` reference.
