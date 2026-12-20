---
name: choose-a-receiver-input
description: "Choose an input, turn a receiver on or put it in standby, and set the main sound mode with kubectl. Use when you want to control a receiver without a Player or check why a route command did not switch inputs."
---

This skill is the guide at https://liken.sh/equipment/docs/guides/choose-a-receiver-input/, emitted for agents. Before the first command that reaches a cluster, run `kubectl config current-context` and confirm that it names the cluster the person means. A `liken` command that takes a deployment directory reaches that directory's cluster, whatever the context is.

# Choose a receiver input

You can switch a receiver to a source such as a game console without
a `Player`. One request, called a route, can turn on the receiver,
select the input and set the sound mode, in that order. It affects
only the main zone. If you switch inputs by hand afterward, the
operator leaves your choice alone.

## Check the receiver

[Install the operator and declare a receiver](https://liken.sh/equipment/docs/guides/install/).
You can omit `spec.inputs` for direct control. The example uses
`kubectl`, `jq` and `uuidgen`. Replace `amplifier` with the name of
your `Receiver`.

```sh
receiver=amplifier
kubectl auth can-i get receivers.equipment.liken.sh/"$receiver"
kubectl auth can-i watch receivers.equipment.liken.sh/"$receiver"
kubectl auth can-i patch receivers.equipment.liken.sh/"$receiver" --subresource=status
kubectl get receivers.equipment.liken.sh "$receiver" -o json | jq '{
  session: (.status.session // .spec.session),
  capabilities: .status.capabilities,
  main: .status.zones.main
}'
```

Each permission check should print `yes`. Grant access to patch
`receivers/status` only to trusted clients. It covers the entire
status, including the session.

A receiver in `Hold` ignores commands. Wait for any
[change of control mode](https://liken.sh/equipment/docs/guides/install/#change-control-modes) to finish.

Continue only if `session` is `null`. A `Player` can hold a session
even when its screen sleeps. While it does, use the player's controls.
The operator rejects direct routes to keep two clients from switching
the same receiver to different inputs.

Use the spelling from the receiver's protocol. `capabilities.inputs`
and `capabilities.soundModes` list the choices the driver knows.
An absent list means the driver cannot enumerate the choices, as
on a Denon or Marantz. Check the receiver's manual or select the input
by hand and read `main.input`. A WiiM lists input names such as
`optical` and `line-in`. Its empty `soundModes` list means it has no
sound mode command. Each name must contain 1 to 63 printable ASCII
characters, with no `?` or leading or trailing spaces. On a Denon,
a name starting with `QUICK` recalls a preset that can change several
settings at once. The driver rejects it as a sound mode.

## Switch inputs

Check the volume and make sure nobody is using the receiver. Changing
inputs can start sound immediately. The example selects `GAME` on a
Denon or Marantz that is already on. Substitute the input you want.

Run the block together. The operator has five seconds from `at` to
start the route, so keep the client's clock in sync with the cluster.

```sh
input=GAME
id=$(uuidgen) &&
patch=$(kubectl get receivers.equipment.liken.sh "$receiver" -o json | jq -e --arg id "$id" --arg input "$input" '
  select(.status.session == null and .spec.session == null) |
  select(any(.status.conditions[]; .type == "Reachable" and .status == "True")) |
  select(.status.zones.main.power == "On") |
  {metadata: {resourceVersion: .metadata.resourceVersion},
   status: {commands: {route: {
     id: $id, at: (now | todateiso8601), power: null, input: $input, soundMode: null
   }}}}
') &&
kubectl patch receivers.equipment.liken.sh "$receiver" --subresource=status --type=merge -p "$patch"
```

If a check fails, the block stops before the patch. If the receiver
object changes between the read and the patch, the API server returns
a conflict. Check the receiver again before deciding whether to make
a new request. Give each request a fresh ID.

A merge patch keeps fields you omit. Set each unused route field to
`null` to clear it from the previous command. A route leaves
`spec.power` and any [volume request](https://liken.sh/equipment/docs/guides/set-the-receiver-volume/)
alone.

## Check the result

```sh
kubectl get receivers.equipment.liken.sh "$receiver" --watch --request-timeout=25s -o json |
  jq --unbuffered --arg id "$id" '
    select(.status.results.route.id == $id) |
    {result: .status.results.route, main: .status.zones.main}'
```

The watch shows only results with your ID. Check `main.input` and
the receiver itself. A WiiM can take up to ten seconds to report
its input. Wait for the report before making another selection.
Stop the watch with Ctrl+C when you have the answer.

If you reverse a choice before the receiver reports it, the last
reading can still match your new request. For example, the receiver
can still report standby while it wakes. The operator sends the new
standby command in that case.

| Result | What to check |
| --- | --- |
| `Started` | The operator recorded the request. Wait for a final result. |
| `Sent` | The driver accepted the command. The Denon driver queues writes, so a lost connection can still prevent delivery. |
| `Unchanged` | The receiver already matched the request (`AlreadySet`) or was off (`ReceiverOff`). |
| `Rejected` | The operator sent nothing for this route. Check `reason` below. |
| `Failed` | The driver refused a command or the route was interrupted. An earlier step may have taken effect. Check power, input and sound mode. |

A session (`SessionPresent`) or a pending power edit (`PowerPending`)
takes precedence. `Unreachable` can mean the driver lacks current
readings even if the receiver answers. `Expired` means the timestamp
was in the future or at least five seconds old. For `InvalidInput` or
`InvalidSoundMode`, check the spelling. For `UnsupportedStandby` or
`UnsupportedSoundMode`, check the driver's capabilities.

A newer route can replace yours before you see a result. The operator
also skips requests it finds on startup. If the watch times out,
check the receiver before taking any further action. Repeating the
command could undo a manual change.

## Change power or sound mode

For a new request, adjust the block under [Switch inputs](#switch-inputs).

* To turn the receiver on and select the input, remove the line
  `select(.status.zones.main.power == "On") |` and use `power: "On"`.
  After sending power on, the operator waits up to ten seconds for
  `On` before trying the input.
* To select a sound mode on the current input, use `input: null`
  and, for example, `soundMode: "STEREO"`. If you send both an input
  and a mode without power, the operator skips both when the
  receiver is off or already on that input.
* To put a receiver in standby, first check that
  `capabilities.standby` is `true`. Set `power: "Standby"` and set both
  `input` and `soundMode` to `null`. A WiiM has no standby command.
