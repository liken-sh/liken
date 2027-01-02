# Working on audio-operator

`audio-operator` is a Kubernetes operator in Go and a DRA driver with the
driver name `audio.liken.sh`. `README.md` says what it is for and
describes its kinds.

## How it runs

One `audio-operator` pod runs on each node that has a sound card or a
Bluetooth radio. Its claim selects every device with `sound.liken.sh/supportsSound` set to
`true`. This includes the sound cards that `liken` publishes and the
media bus that `bluetooth-operator` publishes for a Bluetooth radio.
The media bus is a D-Bus connection to the radio's `bluetoothd`.
The comments in `deploy/operator.yaml` explain the order in which
the containers start.

The first process of the `pipewire` and the `wireplumber` container is
`audio-daemons`, a Rust program in `daemons/`. It runs its daemon as a
child, and starts it again in place for a new channel layout or a new
PipeWire. An exit of the container would bring the kubelet's crash backoff,
with no sound on the machine. Its parts that don't know PipeWire are
in `kubernetes/supervise/`.

PipeWire owns the PCM devices of the cards. Every process that plays
or records, in the pod and in a consumer pod, connects to PipeWire's
socket. PipeWire reads its node declarations only when it loads its
configuration, so the `declare` init container writes them from the
claimed cards before PipeWire starts. WirePlumber owns the connection
to `bluetoothd` over the media bus, and registers the A2DP endpoint
there.

The `operator` container reads the PipeWire graph with `pw-dump -m`,
the control devices of the cards, the kernel's uevents for cards that
arrive and leave, and the paired devices from BlueZ.
It applies each `spec` to PipeWire and to the controls of the card.
It writes the `ResourceSlice` `<node>-audio.liken.sh`, the `status`
of each `Sink` and `Source` on its node, and the CDI spec that mounts
PipeWire's socket into a consumer pod. A consumer then plays through
PipeWire directly.

A `DeviceClass` can set the opaque parameter `realtime`. The CDI spec
then also has a hook that raises the container's realtime limit. The
container runtime runs the hook as root on the machine, from a copy of
the program `allow-realtime` in the operator's plugin directory. The
runtime refuses to start a container when a hook fails or its file is
missing, so `realtime/` and `hookprogram.go` must never let either happen.

A capture request goes to the `audio-api` `Deployment`. `audio-api`
checks authentication and authorization, reads `status.node` of the
`Sink` or `Source`, and forwards the request to the pod of the
`audio-capture` `DaemonSet` on that node. The capture pod records from
PipeWire's socket, encodes the sound with `flac` or `opusenc`, and
streams it back. `audio-api` posts a `Captured` `Event` on the `Sink` or `Source`
for each capture request. Neither `audio-api` nor the capture pod
stores any sound.

The capture server is the Rust crate `capture/`, and the rest of the
paragraph above is Go. `audio-api` alone reads the public request, and
sends the server one JSON request, which `capturecontract.go` and
`capture/src/request.rs` describe. The server refuses a field that it
doesn't know, and has no connection to PipeWire while no capture runs.

`audio-api` also runs the signer `audio.liken.sh/api` through
`kubernetes/podcertificates`, in the leader of the `Lease`
`audio-api-signer`. Each capture pod gets a serving leaf for
`<node>.audio-capture` from a `podCertificate` projection, and the API
checks that name when it dials the pod by its IP address, so one
node's capture pod cannot answer for another node. The API signs its
own leaf in memory, because its pod cannot project the signer that it
runs. The API connects to the capture pod over mutual TLS without a
token. Kubernetes plan 01 in `kubernetes/plans/` describes the design.

## Design

The operator publishes what the hardware can do, and it leaves each
choice to a claim or to a `spec`. An endpoint that can't play stays
published, with a taint that says why. If the operator removed the
device instead, the kubelet would retry each claim on it with no
limit. For the same reason, a failed read from PipeWire or BlueZ
changes taints, not the list of devices. The operator writes only the
settings that a `Sink` or a `Source` declares.

The operator talks to `liken`, `display-operator`, and
`bluetooth-operator` only through claims and device attributes. When
it needs a new fact about a card or a radio, the driver that owns the
device publishes that fact as an attribute.

Clients patch `Sink.status.commands.volume`. Keep commands out of the
operator's status patch or a hardware update can erase a command.
Apply each command once so a later turn of a physical knob stays.
Root plan 101 explains why the operator limits its own writes and
why preparing a claim leaves the volume alone.

## Finding things

- The reference page of the routes is generated from the OpenAPI
  document, with text from `docs/apiref/`.
- `make openapi` writes `docs/static/v1/audio/openapi.json` from the
  route table. A test fails when the committed file differs from it.
- `testdata/capture/` has the requests and the answers of the capture
  server. The tests of `audio-api` and of `capture/` read the same
  files. `make test-capture` runs both programs together, over their
  mutual TLS, on a real PipeWire without a sound card.
- `smoke/audio-operator.sh` checks that the image contains every file
  that PipeWire and WirePlumber load by name. `ldd` doesn't list these
  files.
- The ELD fixtures in `testdata/` follow the layout that the kernel's
  `hda_eld.c` writes. They exist because a machine with no monitor
  attached reports no ELD that you could capture.
