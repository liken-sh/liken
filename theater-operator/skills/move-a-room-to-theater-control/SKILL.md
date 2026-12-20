---
name: move-a-room-to-theater-control
description: "Hand one room from legacy sessions to theater-operator and back. Use when enabling external player control, checking a handoff or rolling back a room without disturbing another player."
---

This skill is the guide at https://liken.sh/theater/docs/guides/move-a-room-to-theater-control/, emitted for agents. Before the first command that reaches a cluster, run `kubectl config current-context` and confirm that it names the cluster the person means. A `liken` command that takes a deployment directory reaches that directory's cluster, whatever the context is.

# Move a room to theater control

[Compare the room in Observe](https://liken.sh/theater/docs/guides/declare-a-theater/) first.
Finish playback, put down the remotes and change one room at a time.
Keep the old wiring in place for rollback. Do each step as a separate
change in your fleet configuration. Applying all the edits together
can leave two controllers trying to operate the equipment.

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
On a timeout stop, inspect the conditions and leave the devices held
while you restore the working controllers.

## Give control to the theater

1. Set `spec.controlMode: Hold` on the receiver and TV. On each,
   wait for `status.controlMode: Hold` and `ControlReady=True` for
   the current generation. This gives in-flight operations time to
   finish and blocks new ones.
2. Set `spec.control: {mode: External, name: studio}` on the player.
   Wait for `status.control` to acknowledge that mode, name and
   generation. Check that the old device sessions are gone and
   `PlayerControl.status.player` has a session for the player's UID.
3. Set `spec.controlMode: Direct` on the receiver and TV. Wait for
   `status.controlMode: Direct` and current `ControlReady=True` on
   each before proceeding.
4. Set `spec.mode: Control` on the theater. Check for current
   `Ready=True` and a `status.provider` on the control that echoes
   the player's session and names the current Lease holder. When the
   receiver controls volume, compare the reported level with the knob.

The handoff itself should leave the input, power and volume alone.
Try a screen wake, Home from a TV app, playback and an explicit off
request. Check the picture and sound at the devices. Turn the knob
by hand and confirm that its new level holds. Check that no other room
changed. [Trace a remote press](https://liken.sh/theater/docs/guides/trace-a-remote-press/)
if an action is missing or repeats.

## Return to legacy control

1. Set `spec.mode: Observe` on the theater. Wait for current
   `Observing=True`. Check that the provider and the theater's source
   report have cleared. Leave the operator running until this finishes.
2. Put the receiver and TV in `Hold` and wait for both acknowledgments
   as above.
3. Remove `spec.control` from the player. Wait for the player to report
   `Legacy` for this generation and for the receiver session to return.
4. Return the devices to `Legacy` and wait for `ControlReady=True`
   at the new generations. Check the level before unmuting and try
   the original remote.

Rehearse this return before moving a second room. If you are changing
the wiring, release the old room before binding its equipment elsewhere.
