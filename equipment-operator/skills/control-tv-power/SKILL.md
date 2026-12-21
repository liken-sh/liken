---
name: control-tv-power
description: "Read a TV's power state, wake it or put it in standby over HDMI-CEC with kubectl. Use when you want to control a TV, check a stale power report or find out why a TV did not answer."
---

This skill is the guide at https://liken.sh/equipment/docs/guides/control-tv-power/, emitted for agents. Before the first command that reaches a cluster, run `kubectl config current-context` and confirm that it names the cluster the person means. A `liken` command that takes a deployment directory reaches that directory's cluster, whatever the context is.

# Control TV power

You can ask a TV whether it's on, wake it or put it in standby without
a `Receiver`. Each request leaves the
[`Television`](https://liken.sh/equipment/docs/reference/televisions/)'s `spec.power` alone.
If you turn the TV off with its remote after a successful wake, the
operator leaves it off.

## Check the TV

[Install the operator](https://liken.sh/equipment/docs/guides/install/#apply-the-manifests) and
[connect a USB-CEC adapter](https://liken.sh/equipment/docs/guides/connect-a-cec-adapter/).
The bus must be in `Control` with a live command adapter. In
`kubectl get cecbus living-room -o wide`, look for `MODE` of
`Control` and `JOINED` of `True`. If the adapter hasn't joined,
[check its logical address and pod](https://liken.sh/equipment/docs/guides/connect-a-cec-adapter/#give-the-adapter-control).

The examples use `kubectl`, `jq` and `uuidgen`. In the adapter guide,
the `CECBus` and `Television` are both named `living-room`. Substitute
the names from your cluster.

```sh
tv=living-room
kubectl auth can-i get televisions.equipment.liken.sh/"$tv"
kubectl auth can-i watch televisions.equipment.liken.sh/"$tv"
kubectl auth can-i patch televisions.equipment.liken.sh/"$tv" --subresource=status
kubectl get television "$tv" -o json | jq '{
  bus: .spec.cec.bus,
  inCharge: any(.status.conditions[]?; .type == "InCharge" and .status == "True"),
  controlReady: (.metadata.generation as $g |
    any(.status.conditions[]?; .type == "ControlReady" and .status == "True"
      and .reason == "DirectControl" and .observedGeneration == $g)),
  powerPending: (.spec.power != null and .status.powerGeneration != .metadata.generation),
  lastPower: .status.power,
  request: .status.commands.power,
  result: .status.results.power
}'
```

Each permission check should print `yes`. A `Television` is
cluster-scoped. Grant permission to patch `televisions/status` only
to trusted clients. It covers the entire status.

Continue when `inCharge` and `controlReady` are `true` and `powerPending`
is `false`. Only one `Television` controls each bus. An edit to
`spec.power` takes precedence until the operator applies it.

## Ask for a fresh reading

A TV can turn off without sending a message, leaving `lastPower` at
`On`. Use `Read` to ask the TV directly. Even a read replaces the
previous request, so let any power change finish first.

Keep the client's clock in sync with the cluster. Run the block
together so the adapter can start within five seconds of `at`.

```sh
power=Read
id=$(uuidgen) &&
patch=$(kubectl get television "$tv" -o json | jq -e --arg id "$id" --arg power "$power" '
  select(any(.status.conditions[]?; .type == "InCharge" and .status == "True")) |
  .metadata.generation as $g |
  select(any(.status.conditions[]?; .type == "ControlReady" and .status == "True"
    and .reason == "DirectControl" and .observedGeneration == $g)) |
  select(.spec.power == null or .status.powerGeneration == .metadata.generation) |
  {metadata: {resourceVersion: .metadata.resourceVersion},
   status: {commands: {power: {id: $id, at: (now | todateiso8601), power: $power, display: null}}}}
') &&
kubectl patch television "$tv" --subresource=status --type=merge -p "$patch"
```

If a check fails, the block stops before the patch. If the object
changes between the read and the patch, the API server reports a
conflict. Check the TV again before deciding whether to make a new
request. Give each request a fresh ID. The patch clears any earlier
display selection with `null`.

## Check the result

```sh
deadline=3s
if [ "$power" != Read ]
then
  deadline=40s
fi
kubectl get television "$tv" --watch --request-timeout="$deadline" -o json |
  jq --unbuffered --arg id "$id" '.status.results.power | select(.id == $id)'
```

The watch shows only results with your ID. If you see `Started`,
wait for a final result. Stop the watch with Ctrl+C when you have it.

For a successful read, `power` shows the TV's reply. `ToOn` means it's
waking and `ToStandby` means it's entering standby. If the TV doesn't
answer, the result omits `power` even if `status.power` still shows an
earlier reading.

| Result | Reason | What happened |
| --- | --- | --- |
| `Started` | | The adapter recorded the request before sending. |
| `Sent` | `Confirmed` | The TV answered a read or confirmed the requested state after a command. |
| `Unchanged` | `Confirmed` | The TV already reported the requested state. |
| `Rejected` | `PowerPending` | An edit to `spec.power` took precedence. |
| `Rejected` | `Expired` | The timestamp was in the future or at least five seconds old. |
| `Rejected` | `InvalidCommand` | Check the request against the [reference](https://liken.sh/equipment/docs/reference/televisions/). |
| `Failed` | `NoReply` | The TV didn't answer the read. A TV in deep standby can stop answering. |
| `Failed` | `Refused` or `Unconfirmed` | The adapter couldn't send a command or the TV didn't confirm the change. Check the TV itself. |

If a watch resumes from its last version, the adapter continues the
current wake. If Kubernetes must replace the list of TVs or CEC
buses, the adapter can miss a change of owner. It stops the wake
and skips the requests it finds, just as it does on startup or
when it takes charge.

A new request, a change of adapter or a failed check can also
interrupt a command. If the result stays at `Started`, check the TV.
Don't repeat the command automatically. It may already have worked.

## Wake the TV or put it in standby

Make sure nobody is using the TV. A wake sends Image View On, which
can switch the TV's input. With `display: null`, the adapter sends
neither Active Source nor System Audio Mode Request. To choose an
input, [select a display](https://liken.sh/equipment/docs/guides/select-a-display/).

Run the [request block](#ask-for-a-fresh-reading) with `power=On` or
`power=Standby`, then [check the result](#check-the-result). Standby
goes to the TV alone. The adapter can send up to three commands over
30 seconds while it waits for the TV to report the requested state.
The five-second limit applies only to starting the request.
