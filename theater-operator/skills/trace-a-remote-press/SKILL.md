---
name: trace-a-remote-press
description: "Follow a request from PlayerControl to Theater and the equipment result. Use when Home leaves a TV app visible, a screen stays asleep, a volume key has no effect or a room refuses control."
---

This skill is the guide at https://liken.sh/theater/docs/guides/trace-a-remote-press/, emitted for agents. Before the first command that reaches a cluster, run `kubectl config current-context` and confirm that it names the cluster the person means. A `liken` command that takes a deployment directory reaches that directory's cluster, whatever the context is.

# Trace a remote press

Open these watches in separate terminals, then press Home once.
Use the names from your [room](https://liken.sh/theater/docs/guides/declare-a-theater/).
Each watch prints the current object and its changes for two minutes.

```sh
timeout 2m kubectl -n media get playercontrol studio -w -o yaml
timeout 2m kubectl -n media get theater studio -w -o yaml
timeout 2m kubectl get receiver amplifier -w -o yaml
timeout 2m kubectl get television panel -w -o yaml
```

## Where did the press stop?

1. Check `Theater.status.conditions`. A false `Ready` condition
   explains which reference, wiring, volume setting or acknowledgment
   needs attention. Check `kubectl get theaters -A` for competing
   rooms, including rooms in other namespaces. In `Observe`, the room
   records proposed actions in `status.comparison` and leaves the
   devices alone. Media needs a live provider to send input and
   volume requests. [Give the room control](https://liken.sh/theater/docs/guides/move-a-room-to-theater-control/)
   before testing these keys.
2. Look for a new `status.player.inputAsk` in the control. Home asks
   to `show` the picture even if the input is already selected. An
   ordinary `ensure` only selects a different input on a powered
   receiver. A wake already in progress can cover the press.
3. Match IDs in `Theater.status.commands` with the device's
   `status.commands` and `status.results`. Compare the request with
   `status.observed` on the theater. A successful send alone cannot
   tell you whether the picture appeared. An old or failed request
   should never switch the input later.
4. If the TV stays on its own app, check the display's
   `status.surfaces` for the visible claim and the TV's
   `status.sources` for that display. The operator must have a ready
   picture before it asks the TV to show it. A replacement screen can
   retain its identity for up to 90 seconds while awaiting allocation.

A new leader adopts the requests it finds. Requests older than five
seconds expire. After correcting a problem, try a fresh press. Use
`kubectl -n media describe theater studio` for condition changes and
`kubectl -n liken-system logs deployment/theater-operator --since=5m`
for the leader's decisions.

## Check the return to the browser

If the TV switches inputs when you press Back, watch the display's
`status.surfaces` and the TV's `status.sources` for that display.
While both surfaces have a region, the theater reports playback in
`claim` and the browser in `alternateClaim`. When playback loses its
region, the browser becomes the only `claim`. As long as the player
stays awake and the browser keeps its region, `ready` should stay
true throughout the change.

## Check a leader change

Keep the watches open during the change. When media starts a new
session, check that `status.binding.session` on the theater and
`status.provider.session` on the control match `status.player.session`.
The theater clears the previous provider report and old commands.

If only the session changes and the player stays awake or playing,
the same visible claim should stay ready in the TV's `status.sources`
throughout the change. Even a brief withdrawal can prompt the CEC
adapter to send Inactive Source and the TV to switch inputs. If the
picture disappears, check the display's `status.surfaces` and the
room's `Ready` condition at the time of the switch.

## Why did the TV wake later?

With [`ReceiverFirst`](https://liken.sh/theater/docs/guides/declare-a-theater/#wake-the-receiver-before-the-tv),
compare `status.commands.route.at` and `status.commands.power.at` on
the theater for the same wake. Look for `receiverPower: On` and the
requested `input` in `status.observed`. A `Sent` result alone cannot
start the settling time. If the screen wakes and playback starts
during the wait, they share one wake.

A missing report interrupts the settling time. A fresh match starts
it again, but the eight-second deadline stays put. In the leader's
log, `Queued TV wake` with `deadlineReached=true` means the deadline
ended the wait. Match the ID with the TV command to check whether
the request reached the API server.

The operator cancels a pending TV wake if you turn the room off or
the screen sleeps while nothing is playing. If you switch inputs
after the receiver confirms the route, your choice stands. A new
leader skips any wake that was pending when it took over.

## Check the other direction

Selecting the source with the TV remote can produce a `Wake` in the
TV's `status.requests`. Look for the corresponding
`status.provider.screenAsk` on the control. The screen's response
determines readiness. TV standby asks the screen to sleep and leaves
the player's power setting alone. A TV that sends no CEC message
can change inputs without the operator hearing about it.

If the room loses control and regains it, check the next
`screenAsk.id`. With the same leader and player session, each press
gets a higher ID. The player ignores IDs it has already seen.

## Follow a held volume key

Compare `status.player.volumeAsk` with the receiver's
`status.commands.volume`. Media sends the first change immediately
and combines repeats into one target every 100 ms. While the room is
`Ready` with reason `Controlling`, the theater sends each target to the
receiver as it arrives, one at a time. A newer target replaces the
unsent one. If the API server refuses a target, the theater tries the
newest one again until it is five seconds old. After an edit to the
`Theater`, the volume waits until the theater has checked the room
again. Releasing the room withdraws the last volume command. An input
or power press during a hold goes first, so the volume can pause for a
moment.

The room's own `status.commands.volume` changes about half a second
after the last request, so read the receiver during a hold.

After you release the key, compare the last target with the provider's
reported level and mute. Check the holder of the `theater-operator`
Lease in `liken-system` against `status.provider.leaseRef`. A stale
report cannot provide volume control. Decoded audio can use the
player's sinks when the receiver is unavailable. A sink cannot adjust
an encoded stream.
