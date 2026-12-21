# Working on theater-operator

`theater-operator` is a Go Kubernetes operator. [README.md](README.md)
describes its purpose and its resource, `Theater`.

## How it runs

One leader watches rooms, players, controls, receivers, TVs and
displays through the Kubernetes API. In either mode, read activity
and requests from `PlayerControl.status.player`. A room in `Observe`
leaves the player and devices alone. In `Control` the leader patches
device commands and reports the route on `PlayerControl`. It keeps a binding
by UID until it has withdrawn its provider and source reports.

## Design

Playback can start while a screen is already awake. Either change
can call for a switch of input. Adopt both flags and existing requests
on startup or after a watch gap. Replaying them can take the TV away
from someone using another input or undo a turn of the volume knob.

## Finding things

Start in `binding.go` for wiring and ownership, `observe.go` for
proposed actions, `decisions.go` for room actions and `release.go`
for cleanup. Run `make test` here. The tests exercise a leader through
the in-memory Kubernetes API.

[Theater plan 00](plans/00-design.md) defines the room's decisions.
[Root plan 99](../plans/completed/99-theater-operator.md) links to both sides
of the API and describes which controller can act during the move.
