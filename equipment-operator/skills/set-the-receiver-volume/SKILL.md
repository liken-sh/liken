---
name: set-the-receiver-volume
description: "Set the main zone's volume or mute state directly on a Receiver with kubectl. Use when you want to control the volume, check a command's result, or find out why the level stayed the same."
---

This skill is the guide at https://liken.sh/equipment/docs/guides/set-the-receiver-volume/, emitted for agents. Before the first command that reaches a cluster, run `kubectl config current-context` and confirm that it names the cluster the person means. A `liken` command that takes a deployment directory reaches that directory's cluster, whatever the context is.

# Set the receiver volume

You can lower the volume or mute a receiver. A command affects only the
main zone. It leaves the power, input and other zones alone.
If you turn the knob afterward, your choice stands.

## Check access and the current level

[Install the operator and declare a receiver](https://liken.sh/equipment/docs/guides/install/).

You can omit `spec.inputs` when you control the receiver directly.
The example uses `kubectl`, `jq` and `uuidgen`. Replace `amplifier`
with your receiver's name.

```sh
receiver=amplifier
kubectl auth can-i get receivers.equipment.liken.sh/"$receiver"
kubectl auth can-i patch receivers.equipment.liken.sh/"$receiver" --subresource=status
kubectl get receiver "$receiver"
```

Both checks should print `yes`. The `Receiver` is cluster-scoped.
An administrator can restrict a `ClusterRole` to this receiver with
`resourceNames`. Permission to patch `receivers/status` allows changes
to the entire status. Grant it only to trusted clients.

Check that `REACHABLE` is `True`, `POWER` is `On` and `VOLUME` shows a
level of at least one. The volume is in the receiver's own units.
`status.capabilities.volume` gives the protocol's `min`, `max` and
smallest `step`. A Denon or Marantz uses half steps from 0 to 98.
A WiiM uses whole steps from 0 to 100. The ceiling you declare in
`spec.volume.max` can be lower. The operator enforces that ceiling
on direct commands too.

## Lower the level by one unit

Run this block together. The operator accepts a command only while it
is less than five seconds old. Keep the client's clock in sync with
the cluster's clock.

```sh
id=$(uuidgen) &&
patch=$(kubectl get receiver "$receiver" -o json | jq -e --arg id "$id" '
  .metadata.generation as $g |
  select(any(.status.conditions[]?; .type == "ControlReady" and .status == "True"
    and .reason == "DirectControl" and .observedGeneration == $g)) |
  (.status.zones.main.volume | tonumber) as $level |
  select($level >= 1 and .status.zones.main.power == "On") |
  {metadata: {resourceVersion: .metadata.resourceVersion},
   status: {commands: {volume: {
     id: $id, at: (now | todateiso8601), level: ($level - 1), mute: null
   }}}}
') &&
kubectl patch receiver "$receiver" --subresource=status --type=merge -p "$patch"
```

The patch includes the version you read. If another write changed the
receiver, `kubectl` reports a conflict. Check the current level before
deciding whether to make a new request.

A merge patch keeps fields you leave out. Here `mute: null` removes
any mute request left by the previous command, so the receiver keeps
its current mute state. To mute without changing the level, use
`level: null, mute: true` in the same block. Give each command a new ID.

Check the level before you unmute with `mute: false`. When you send
both fields, the order depends on the mute setting.

- With `mute: true`, the operator will mute first so you won't hear
  the change in volume.
- With `mute: false`, it will set the level first so the receiver
  won't unmute at the old level.

The operator waits up to one second for the driver to report the
first change before making the second. If a newer command has arrived
by then, the operator leaves the second change to that command. On a
WiiM the amp's acknowledgement can count as the report before the next
reading. If the second change fails, the first can still take effect.

## Change the level repeatedly

To follow a held key, patch a new absolute level with a new ID for
each repeat. The operator sends one command at a time. It waits up to
one second for the receiver to report each change. If several commands
arrive during that wait, it sends only the newest.

To withdraw a command that the operator has yet to send, set
`status.commands.volume` to `null`. A command it has already sent
stays in effect.

## Check what happened

```sh
kubectl get receiver "$receiver" -o json | jq --arg id "$id" '
  {requested: $id, result: .status.results.volume, main: .status.zones.main}'
```

Match the result's `id` to `requested`. The operator sends the command
first and records the result after commands have paused for a quarter
of a second. Check `main.volume` and `main.mute` for the driver's
current state. An absent `mute` in a reported zone means `false`.

`Sent` means the driver accepted the command. The Denon and Marantz
driver queues it, so a lost connection can still prevent delivery.
The WiiM driver shows the setting as soon as the amp accepts it over
HTTPS. A later event or read can correct that value. To verify the
change yourself, check the receiver's display or its own app.

A receiver can be `Reachable` before it reports the values you need.
A Denon or Marantz must report each requested field on its current
connection. A WiiM can answer a status request while the separate
playback request fails. In either case a command can return
`Unreachable` while earlier readings are still visible.

| Result | Reason | What happened |
| --- | --- | --- |
| `Sent` | `CommandSent` | The driver accepted the command. |
| `Unchanged` | `AlreadySet` | The driver's state already matched the request. |
| `Rejected` | `InvalidCommand` | The time was invalid or both targets were absent. |
| `Rejected` | `Expired` | The time was in the future or at least five seconds ago. |
| `Rejected` | `Unreachable` | The connection dropped or the driver lacked current readings. |
| `Rejected` | `InvalidLevel` | The level was outside the device's range or between steps. |
| `Rejected` | `AboveMaximum` | The level exceeded `spec.volume.max` or the limit a WiiM reports. |
| `Failed` | `DriverError` | A driver call failed. Check the operator's log and both readings. |
| `Failed` | `LevelUnconfirmed` | The level did not match at the last check. The operator skipped unmute. |
| `Failed` | `MuteUnconfirmed` | The driver did not report mute at the last check. The operator skipped the level change. |
| `Failed` | `Interrupted` | The request expired or the connection dropped before the second change. |

A request can have no matching result. The operator skips commands
it finds on startup. A newer volume command can replace a request
before the operator sends it or records its result. A change to the
receiver's `spec` also drops a waiting request. After a timeout, check
the receiver before trying again. A second request could undo a change
made at the knob.
