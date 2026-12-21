---
name: move-a-room-to-theater-control
description: "Give theater-operator control of a room or release it. Use when enabling external player control, checking a handoff or returning to local volume control."
---

This skill is the guide at https://liken.sh/theater/docs/guides/move-a-room-to-theater-control/, emitted for agents. Before the first command that reaches a cluster, run `kubectl config current-context` and confirm that it names the cluster the person means. A `liken` command that takes a deployment directory reaches that directory's cluster, whatever the context is.

# Move a room to theater control

[Declare the room in `Observe`](https://liken.sh/theater/docs/guides/declare-a-theater/) first.
Finish playback, put down the remotes and change one room at a time.
Check that no other controller will send commands to the same devices.

## Check each change

Use the names from your room. Omit the TV checks for a receiver alone.

```sh
kubectl get receiver amplifier -o yaml
kubectl get television panel -o yaml
kubectl -n media get player studio -o yaml
kubectl -n media get playercontrol studio -o yaml
kubectl -n media get theater studio -o yaml
```

Allow up to two minutes per step. Compare each acknowledgment's
`observedGeneration` with that object's `metadata.generation`. A
condition left over from a previous edit can still read `True`.
If a step times out, leave the room idle and inspect the conditions
before continuing.

## Give control to the theater

1. Verify `ControlReady=True` with reason `DirectControl` on the
   receiver and TV. Check `InCharge=True` on the TV. For `NoSender`,
   [check the CEC adapter](https://liken.sh/equipment/docs/guides/connect-a-cec-adapter/)
   for the display in the message. For `ControlAccepted`, follow the
   [upgrade instructions](https://liken.sh/theater/docs/guides/install-the-theater-operator/#upgrade-or-remove).
2. Check that the player acknowledges `External` and the name of this
   control. Verify `Ready=True` and `Observing=True` on the theater.
3. Set `spec.mode: Control` on the theater in your fleet configuration.
   Wait for `Ready=True` at the new generation. Check that
   `PlayerControl.status.provider` echoes the player's session and
   names the current holder of the `theater-operator` Lease in
   `liken-system`. When the receiver controls volume, compare the
   reported level with the knob.

The handoff itself should leave the input, power and volume alone.
Try a screen wake, Home from a TV app, playback and an explicit off
request. Check the picture and sound at the devices. Turn the knob
by hand and confirm that its new level holds. Check that no other room
changed. [Trace a remote press](https://liken.sh/theater/docs/guides/trace-a-remote-press/)
if an action is missing or repeats.

## Release the room

Set `spec.mode: Observe` on the theater. Wait for `Observing=True`
at the new generation. Check that the provider and the theater's
source report have cleared. Leave the operator running until this
finishes. Release the old room before binding its equipment elsewhere.

To keep observing the player, leave it on `External`. Volume control
is unavailable without a provider. To use the
player on its own, set `spec.control: {mode: Local}` on the player.
Wait for `status.control` to report `Local` at the new generation.
Check the volume before unmuting. A theater that still names the local
player will have `Observing=True` and `Ready=False` because the player
no longer reports activity on that control.
