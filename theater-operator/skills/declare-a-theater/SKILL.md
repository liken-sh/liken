---
name: declare-a-theater
description: "Bind a Player and PlayerControl to a receiver input and optional television in Observe mode. Use when wiring a room, waking the receiver before the TV, choosing volume limits or checking proposed actions before giving the operator control."
---

This skill is the guide at https://liken.sh/theater/docs/guides/declare-a-theater/, emitted for agents. Before the first command that reaches a cluster, run `kubectl config current-context` and confirm that it names the cluster the person means. A `liken` command that takes a deployment directory reaches that directory's cluster, whatever the context is.

# Declare a theater

Start with a working player. Grant permission to edit a `Theater` or
`PlayerControl` only to people you trust with the cluster's equipment.
The player and its control live in the room's namespace. A receiver,
TV or display can be reached from any namespace.

## Follow the cable

Look up the player, receiver and TV. Substitute your own names for
the examples throughout this guide.

```sh
kubectl -n media get player studio -o yaml
kubectl get receiver amplifier -o yaml
kubectl get television panel -o yaml
```

Find the receiver input whose `machine` and `monitor` match the
player's screen. Two machines can see the same monitor through the
receiver. Check both values. The TV must report `InCharge=True` and
list that display in `status.displays`. For a receiver alone, omit
both `televisionRef` and `displayRef`.

## Start in Observe

Save the two objects in your fleet configuration. A `PlayerControl`
names one player for its lifetime. Use a new control if you replace
the binding with another player.

```yaml
apiVersion: media.liken.sh/v1alpha1
kind: PlayerControl
metadata:
  name: studio
  namespace: media
spec:
  playerRef: {name: studio}
---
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

Choose a ceiling and step in your receiver's own units. Check the
advertised range and increment in `status.capabilities.volume`
before using the example values. Supply a ceiling if the
maximum is unknown. `Theater` also stays under
`status.zones.main.volumeMax` when the receiver marks it with
`volumeMaxFixed`. A Denon's reported maximum moves with the volume,
so `Theater` ignores it. Choose `indicator: External` if the receiver
draws a volume bar. For separate speakers choose `target: Sinks`.
An encoded stream needs a reachable external volume control to start
passthrough.

Apply the objects. Between plays, set the following fields on the
`Player` in your fleet configuration. Use the name of the
`PlayerControl`. If another provider controls this player, release
it first.

```yaml
spec:
  control:
    mode: External
    name: studio
```

The player now reports activity on the control. While the theater is
observing, it publishes no provider report. Without a live provider,
media disables volume control and decodes the audio. Check the level
on the equipment before playing anything. Wait until the room has
control to test passthrough and the volume keys.

Inspect the [Theater status](https://liken.sh/theater/docs/reference/theaters/).

```sh
kubectl -n media wait --for=condition=Ready theater/studio --timeout=2m
kubectl -n media get player studio -o yaml
kubectl -n media get playercontrol studio -o yaml
kubectl -n media get theater studio -o yaml
```

Check that `Player.status.control` acknowledges the selection at the
current generation. The UID and generation in `PlayerControl.status.player`
must match that player. Check for a session and a screen on that report.
If the room is still waiting, read the message on its `Ready` condition.

Check `Observing=True` and `Ready=True` for the room's current generation.
Try waking the screen and starting playback. After each action, read
`status.comparison.trigger` and `status.comparison.proposed` on the
room. For example, `Playback` should propose waking the receiver and
selecting `MPLAY`. The equipment should stay as it was. Compare the
proposal with the actual power and input in `status.observed`.

When the proposals match the wiring, [move one room to theater
control](https://liken.sh/theater/docs/guides/move-a-room-to-theater-control/).

## Wake the receiver before the TV

By default, the operator asks the receiver and TV to wake together
(`Parallel`). If the TV opens its home screen before the receiver
can pass the player's picture through, try `ReceiverFirst`. Add this
to the `Theater` alongside `spec.televisionRef` and `spec.displayRef`.
The order takes effect in `Control` mode.

```yaml
spec:
  wake:
    strategy: ReceiverFirst
    settleSeconds: 3
```

The operator asks the receiver to turn on and select the player's
input. Once the main zone reports both, the operator gives HDMI
three seconds to settle before asking the TV to turn on and show
the display. If the receiver is already on with that input selected,
the operator asks the TV immediately.

Set `settleSeconds` to a whole number from 0 through 5. The default
is 3. Zero skips the settling time while still waiting for the
receiver's report. Some receivers need the TV on to establish a
signal, so the operator requests TV power after at most eight
seconds from the start of the wake, including any settling time.

Start with both devices off. Wake the screen and check which picture
appears on the TV. To compare with `Parallel`, remove the entire
`wake` block and repeat the test. Only `ReceiverFirst` accepts
`settleSeconds`.
