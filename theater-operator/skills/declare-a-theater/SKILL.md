---
name: declare-a-theater
description: "Bind a Player and PlayerControl to a receiver input and optional television in Observe mode. Use when wiring a room, waking the receiver before the TV, choosing volume limits or comparing theater decisions with legacy sessions before handoff."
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

Save the two objects in your fleet configuration. Keep the player's
existing controls in place. A `PlayerControl` names one player for its
lifetime. Use a new control if you replace the binding with another
player.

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

Copy the ceiling and step in your receiver's own units. The example
level is specific to this example. Check the advertised range and
increment in `status.capabilities.volume`. Supply a ceiling if the
maximum is unknown. Choose `indicator: External` if the receiver
draws a volume bar. For separate speakers choose `target: Sinks`.
An encoded stream needs a reachable external volume control to start
passthrough.

Apply the objects, then inspect the [Theater status](https://liken.sh/theater/docs/reference/theaters/).

```sh
kubectl -n media wait --for=condition=Ready theater/studio --timeout=2m
kubectl -n media get theater studio -o yaml
```

Check `Observing=True` for the current generation. The operator
writes its observations on the room and leaves the devices and
player alone. Try waking the screen, starting playback, selecting
another input by hand, pressing Home from a TV app and turning the
room off. Read `status.comparison` after each action. Repeat an
`Unknown` observation and investigate any `lastMismatch`. Even a
`Match` cannot confirm what appeared on the TV.

Once those checks agree with what you saw, [move one room to
theater control](https://liken.sh/theater/docs/guides/move-a-room-to-theater-control/).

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
