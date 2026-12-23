# Working on theater-operator

`theater-operator` is a Go Kubernetes operator. [README.md](README.md)
describes its purpose and its resource, `Theater`.

## How it runs

One leader watches rooms, players, controls, receivers, TVs and
displays through the Kubernetes API. In either mode, read activity
and requests from `PlayerControl.status.player`. A room in `Observe`
leaves the player and devices alone. In `Control`, require
`ControlReady=True` with reason `DirectControl` at each device's
current generation. The leader patches device commands and reports
the route on `PlayerControl`. It keeps a binding by UID until it
has withdrawn its provider and source reports.

## Design

Playback can start while a screen is already awake. Either change
can call for a switch of input. Adopt both flags and existing requests
on startup or after a watch gap. Replaying them can take the TV away
from someone using another input or undo a turn of the volume knob.
Keep screen request IDs increasing across a release. Media remembers
the last ID while the player session and the leader stay the same.

A held volume key changes its target every 100 ms, and a pass takes
several API calls. The receiver's own reports also make a pass start
over. Keep volume requests out of the pass. When a pass finds the room
settled, it grants authority to that room's volume sender. The sender
takes each request from the `PlayerControl` watch and writes only
`commands.volume`, with no `resourceVersion`. Revoke that authority as
soon as a watch shows a change of session, an edit of the `Theater`, a
gap, or the deletion of the `Theater`, the `Receiver` or the
`PlayerControl`. Before a release cancels commands, wait for the
request in flight and read the `Receiver` again. Never wait for an API
call in a watch handler, because the next volume request is behind it.

Each volume command changes the `Receiver`, and a pass sends nothing if
a device changed after it read it. While a pass has a route or a TV
command to send, the volume sender holds its newest request. It stops
waiting after five seconds, when the press has expired too.

When only the player session changes, keep the binding and the
same ready source while the picture stays visible. A momentary
withdrawal can make the CEC adapter send Inactive Source and
switch the TV away from the player.

## Finding things

Start in `binding.go` for wiring and ownership, `observe.go` for
proposed actions, `decisions.go` for room actions and `release.go`
for cleanup. `volume_authority.go` decides when volume requests may
skip the pass, and `volume_sender.go` sends them. Run `make test`
here. The tests exercise a leader through the in-memory Kubernetes API.

[Theater plan 00](plans/00-design.md) defines the room's decisions.
[Root plan 99](../plans/completed/99-theater-operator.md) links to both
sides of the API and explains the upgrade order.
