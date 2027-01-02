# Working on media-operator

This directory contains `media-operator`, a Go Kubernetes operator
with the programs of its pods in Rust. `README.md` says what it is for
and describes its kinds.

## How it runs

The operator is a `Deployment`, and a Lease makes sure that only one
replica acts at a time. It creates the `ResourceClaim`s and pods for
`Player`, `Play`, and `Remote`, and writes status for its resources.
Playback runs in a separate pod.

The pod of each `Remote` runs the pod build of this Go program. The pod
build is the same code built with the build tag `pod`, and it leaves out
leader election. The operator and `media-api` use the full build because
both use a `Lease` for leader election. For each
`Play`, the operator creates a playback pod. In that pod, the
`player` container runs the Rust program in `player/`, which builds the
arguments for `mpv` and then becomes `mpv`. The
`command` sidecar runs the Rust program in `sidecar/`, which reads
presses and commands from the bus and publishes the playback report. The
`display` sidecar runs the Rust program in `display/`, which draws the
on-screen display over the film. Both sidecars write to `mpv`'s IPC
socket. The `command` sidecar sends each navigation press to the
display as a script message, and the display sends `mpv` the command
it maps to that key, such as seeking, pausing, or changing tracks or
delay.
The display also sets the properties that place the subtitles. An idle
pod runs the Rust program in `idle/`, which links the `media-screen`
crate. The pod of each `Remote` publishes each press of its
controller.

Presses, commands, reports, and screen requests go through the
`Broker` of mqtt-operator that `MEDIA_BROKER` names, which
`deploy/broker.yaml` declares as `bus` in `liken-system`. The operator
watches that `Broker` and passes its `status.address` to each pod that
it creates. For an `mqtts://` address, each such pod runs as the
`ServiceAccount` `media-client` of its namespace and presents a pod
certificate from the signer `mqtt.liken.sh/client`
(`clientgate.go`, `busbroker.go`). A screen client from another
component, such as `library-operator`'s media browser, reads and
publishes the same topics. The `media-api` `Deployment` serves the
capture of a `Player`. It muxes the screen from `display-operator`'s
API with the sound from `audio-operator`'s API. It runs the signer
`media.liken.sh/api` from `kubernetes/podcertificates` behind the
`Lease` `media-api-signer` (`apisigner.go`), stops only the signer
when the `Lease` is lost (`apisignerlead.go`), signs its own leaf in
memory (`apiidentity.go`), and calls the two APIs over mutual TLS with
that leaf. Root plan `kubernetes/plans/01` gives the design. The `DaemonSet` in
`capabilities/` reads through libva what the media driver of each
render node can do. It publishes a `media.liken.sh` device for each
render node with those facts.

## Design

The pods that the operator creates have no Kubernetes credential. The
playback pod decodes media from the network, so it is the least
trusted process in the system. Each pod sends its reports on the bus,
and only the operator writes them to the API server. A press goes on
the bus from a `Remote`'s pod to the playback pod or the idle screen,
not through the operator. So remotes keep working while the operator
restarts.

The hardware operators own their devices and their kinds. To change a
device, this operator sets the fields that the owning operator reads,
and the owning operator applies the change to the device. This
operator's watches of their kinds are optional, so it runs on a
cluster that does not have them. When this operator needs a new fact
about a device, the operator that owns the device publishes the fact,
and this operator reads it. Claims, `ResourceSlice`s, and CDI files
are the interfaces between this operator and `liken`.
`library-operator` reads `media-operator`'s resources and subscribes
to its bus. `media-operator` reads no data from `library-operator`.

For local volume, send a complete merge patch to
`Sink.status.commands.volume`. Other clients can set the same
output. A partial command could keep another client's mute setting.
The player chooses the step on each `spec.sinks` entry. Keep that
step out of the claim and the saved selection so a change while
idle leaves the speakers available.

With external control, media owns the player half of `PlayerControl`.
The provider owns the other half and watches equipment. A Lease change
or a new binding invalidates outstanding presses. Check the current
session before a delayed write, since a volume key can still be held
when the user changes rooms. Omitted `spec.control` means `Local`. The
player uses its own sinks and needs no equipment API. Keep room
policy in the provider as described in
[root plan 99](../plans/completed/99-theater-operator.md).

## Finding things

- `keycodes.go` is generated from the kernel's `input-event-codes.h`.
  `make codes` regenerates it.
- `player/` is a crate with its own `Cargo.lock`, so a change to the
  screens' dependencies does not rebuild the player image. It also has
  the programs that `local/music` and `local/video` run on a
  workstation, and the one that the build of the player image runs to
  change the fonts of some scripts. `player/testdata/` holds the
  recorded arguments, titles, and timelines.
- `sidecar/` is a crate with its own `Cargo.lock` too. In
  `sidecar/src/command/`, `playback.rs` decides everything from what mpv,
  the bus, and the clock say, and its effects say what to send.
  `sidecar/testdata/runs.json` holds whole runs: what came in, when, and
  every message and mpv command that went out.
- `mpv-ipc/` has the lines of mpv's socket and the names of the script
  messages, for the `command` sidecar and the display.
- The rule that chooses the subtitle track is in
  `media-screen/src/tracks/choice.rs`, because library-operator's media
  browser marks the same track on a movie's page.
- `openapi.json` is the OpenAPI document of `media-api`. A test fails
  when it differs from the router, and `go generate` regenerates it.
  `docs/Makefile` generates the route reference from it.
- `patterns/` contains the committed test patterns. `make patterns`
  creates the missing files, and their names match those in
  `patterns.go`.
- `topics.go` builds every bus topic, and
  `docs/content/docs/reference/bus.md` lists each topic with its
  writer and its readers.
- `wire.go` declares the environment variables that the operator sets, and
  `media-screen/src/wiring.rs` and `sidecar/src/command/settings.rs`
  declare the ones that they read, so a change to one needs the same
  change in the others.
