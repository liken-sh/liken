---
name: select-a-display
description: "Register a screen with a Television, check a CEC wake or sleep request, and select a ready Display with kubectl. Use when an application draws on a screen or the TV shows a different input."
---

This skill is the guide at https://liken.sh/equipment/docs/guides/select-a-display/, emitted for agents. Before the first command that reaches a cluster, run `kubectl config current-context` and confirm that it names the cluster the person means. A `liken` command that takes a deployment directory reaches that directory's cluster, whatever the context is.

# Select a display on a TV

An application that draws on a `Display` can register it as an HDMI
source. The TV can then ask the application to wake the screen or put
it to sleep. You can try this with `kubectl`.

[Check the TV and your permissions](https://liken.sh/equipment/docs/guides/control-tv-power/#check-the-tv).
Keep other clients idle. Use a `Display` named by one of the bus's
adapters.

```sh
tv=living-room
kubectl get television "$tv" -o json | jq '.status.displays'
display=acm-0001-receiver
kubectl get display "$display" -o json |
  jq '.status.surfaces[]? | {claim, region}'
```

Replace both names and use your application's claim below. The
adapter checks for a surface of that claim with a nonempty `region`
before it announces the picture. A different application's window
on the same monitor doesn't count.

If two claims take turns supplying the picture, register the second
as `alternateClaim` before switching surfaces. For example, a browser
can remain visible when a player closes. The adapter keeps the input
active while either claim has a visible surface on this `Display`.
If a read fails, it keeps the last confirmed picture while it retries
as long as the registered claims stay the same.

## Register the source

Leave an entry with `ready: false` while the screen sleeps. A TV
that asks for the source's power then hears Standby. The example
clears any previous `alternateClaim`. Replace `null` with the second
claim in quotes if you use one.

```sh
claim=media/screen
ready=false
patch=$(kubectl get television "$tv" -o json |
  jq --arg display "$display" --arg claim "$claim" --argjson ready "$ready" '
    {metadata: {resourceVersion: .metadata.resourceVersion},
     status: {sources: {($display): {ready: $ready, claim: $claim, alternateClaim: null}}}}') &&
kubectl patch television "$tv" --subresource=status --type=merge -p "$patch"
```

A conflict means something changed after you read the TV. Check the
current state before deciding whether the same request still applies.

Watch the requests and select this HDMI input from the TV's menu.

```sh
kubectl get television "$tv" --watch --request-timeout=2m -o json |
  jq --unbuffered --arg display "$display" '.status.requests[$display]'
```

Ignore any request in the initial read. Handle each new `id` once.
A Set Stream Path for a sleeping screen produces `Wake`. The adapter
reports that the source is waking for up to two minutes while it waits.
For five seconds after that selection, a wake for the same display
yields to a newer choice of input or a Standby. Look for `Chosen` in
the result. You can still use `show` to select the screen once it has
a picture.

A broadcast Standby, or one sent to this source by the TV, produces
`Sleep` when the source has a picture.

## Wake the TV and select the input

Use `power` below for a wake. This can turn on the TV and switch inputs
before the application can draw. Start your application and repeat the
registration with `ready=true` within two minutes. You can also
register an already visible surface first.

Use `show` instead when the screen already has a picture and someone
wants to leave an internal TV app. It sends Image View On followed by
Active Source, even if the TV reports On. This can wake a TV in standby.

```sh
entry=power
id=$(uuidgen) &&
patch=$(kubectl get television "$tv" -o json |
  jq --arg id "$id" --arg entry "$entry" --arg display "$display" '
    {id: $id, at: (now | todateiso8601), display: $display} as $request |
    {metadata: {resourceVersion: .metadata.resourceVersion},
     status: {commands: {($entry):
       (if $entry == "power" then $request + {power: "On"} else $request end)}}}') &&
kubectl patch television "$tv" --subresource=status --type=merge -p "$patch"
kubectl get television "$tv" --watch --request-timeout=3m -o json |
  jq --unbuffered --arg id "$id" --arg entry "$entry" '
    .status.results[$entry] | select(.id == $id)'
```

Each request must start within five seconds. After `Started`, look for
`Sent`. A wake waits for a picture before broadcasting Active Source.

For `show`, `Sent` with reason `Confirmed` means the kernel reported
successful transmission of Image View On and Active Source. Check the
picture on the TV. A successful transmission cannot tell you which
input the TV shows. If the adapter reports `Failed` with reason
`Refused`, check the CEC pod's log for the message that failed.
For example, `NACK` on Image View On means the TV didn't acknowledge
that message.

A TV or receiver may ask for the active source before the TV reports
On. During a wake that names a display, the adapter can answer with
Active Source once the picture is ready, even if the display gave up
the input when it went idle. The wake continues after the reply.

If the TV just selected the source itself, Active Source alone suffices
to claim it. The adapter [guards the input](https://liken.sh/equipment/docs/guides/connect-a-cec-adapter/#wake-the-tv-with-the-room)
for 30 seconds. Only a successful wake through a receiver requests
System Audio Mode. A `show` during a wake reports `Unchanged` with
`Waking`.

If the result says `Chosen`, check which input the TV shows. A TV
can select another input on startup using the same Set Stream Path
message it sends when you choose an input from its menu. If that
happens before the adapter claims the input, the adapter yields.

For `UnknownDisplay`, check the adapter's `display` and the physical
address in `status.displays`. For `SourceNotReady` or `TooLate`, compare
the registered claims with the visible surfaces. Check the TV if
you get [another failure](https://liken.sh/equipment/docs/guides/control-tv-power/#check-the-result)
or no final result. Don't automatically repeat a request.

## Let the screen sleep

Repeat the registration with `ready=false`. If the TV still shows that
input, the adapter sends Inactive Source once and leaves the TV on.
The same happens if the display disappears or the last visible
surface of the registered claims closes. If you also want to turn
off the TV, include the readiness change in the same status patch as
[Standby](https://liken.sh/equipment/docs/guides/control-tv-power/#wake-the-tv-or-put-it-in-standby).
The adapter then skips Inactive Source.

Standby replaces a pending wake. To cancel your own wake without
turning the TV off, check that its `id` is still current and clear
`status.commands.power` with `null` in the same versioned merge patch
that clears readiness.
