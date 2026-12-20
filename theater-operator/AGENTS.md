# Working on theater-operator

`theater-operator` will be a Go Kubernetes operator. `README.md`
describes its purpose and its resource, `Theater`.

## How it runs

One leader will read player state and equipment reports through the
Kubernetes API. A room in `Observe` must leave the player and devices
alone. In `Control`, the same decisions will become equipment commands
and replies on the player's `PlayerControl`.

## Design

Playback can start while a screen is already awake. Either change
can call for a switch of input. On startup the leader will adopt
both flags so a restart cannot take the TV away from someone using
another input. A turn of the receiver's knob will remain in effect
until someone asks to change the volume again.

## Finding things

[Theater plan 00](plans/00-design.md) defines the room's decisions.
[Root plan 99](../plans/99-theater-operator.md) links to both sides
of the API and describes which controller can act during the move.
