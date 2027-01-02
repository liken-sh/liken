# Working on display-operator

`display-operator` is a Kubernetes operator in Go and a DRA driver with
the driver name `display.liken.sh`. `README.md` says what it is for
and describes its kinds.

## How it runs

One `display-operator` pod runs on each node. It claims the graphics
card's primary node, its render node, and its i2c buses from `liken`.

The compositor in the `weston` container opens the card first and
becomes DRM master, which gives it exclusive permission to set modes
and display frames on the card. Weston reads its modes from
`weston.ini` only when it starts. So the `declare` init container
writes the file from each `Display` before Weston starts. To apply a
new mode, the operator rewrites the file and restarts the compositor.
The containers share one process namespace, so the operator can send
the compositor a signal.

The first process of the `weston` container is `display-compositor`, a
Rust program in `compositor/`. It runs Weston as a child, and starts it
again in place when the operator asked for the restart with a file
(`restartrequests.go`). An exit of the container would bring the
kubelet's crash backoff, with every screen on the card dark. Its parts
that don't know Weston are in `kubernetes/supervise/`.

Weston loads the layout module, a Weston plugin that the `weston`
component builds. The module opens one Wayland socket for each
prepared claim. A claim is prepared when the kubelet has asked the
operator to set it up for a pod on the node. The window of the
consumer pod connects to that socket. The operator tells the
module where to place each window over a private control socket.

The `operator` container reads the card's modes and each monitor's
EDID, and sends each panel's settings over DDC/CI on the i2c buses.
It serves DRA to the kubelet, publishes each output, and writes the
status of each `Display` on its node.

A capture request goes to the `display-api` `Deployment`, which
forwards it to the pod of the `display-capture` `DaemonSet` on the
node of the `Display`. The capture pod reads frames from the layout
module's capture socket in the host directory
`/var/run/display-capture`, encodes them on the render node, and
streams them back.

The capture server is the Rust crate `capture/`, and the rest of the
component is Go. `display-api` alone reads the public request. It sends
the server one JSON request, which `capturecontract.go` and
`capture/src/request.rs` describe, and the server refuses a field that it
doesn't know. The server holds no connection to weston and no thread
while no capture runs.

`display-api` also runs the signer `display.liken.sh/api` through
`kubernetes/podcertificates`, in the leader of the `Lease`
`display-api-signer`. Each capture pod gets a serving leaf for
`<node>.display-capture`, and no other name, from a `podCertificate`
projection. The signer takes the node from the request's
`spec.nodeName`, which the admission policy allows only from that
node's kubelet. The API keeps one client for each node, and dials the
pod by its IP address with the TLS server name
`<node>.display-capture`, so one node's capture pod cannot answer for
another node. The capture pod admits only the leaf of `display-api`'s
`ServiceAccount`. The API signs its own leaf in memory, because its
pod cannot project the signer that it runs, and the signer denies a
request from the API's own `ServiceAccount` with the reason
`SignedInMemory`. The hop between the API and a capture pod is mutual
TLS, and carries no token.

The API verifies a caller's leaf again at each request, against the
CAs that it trusts at that time, because a connection stays open
after its handshake while a CA retires or is dropped. A replica that
loses the `Lease` ends only its term as signer and campaigns again,
so open streams continue. While it leads, it watches the `Secret`s
`display-api-tls` and `display-capture-server` of the earlier release
and deletes them whenever they reappear. Run the capture server in
separate pods because the kubelet waits for each pod's signed leaf
certificate before starting it. If the kubelet had to wait for the
operator's pod, it couldn't set up any claims on that node.
Kubernetes plan 01 in `kubernetes/plans/` describes the design.

`media-operator` claims outputs for its `Player`s, and it sets the
override of a `Display` for its idle screen. `equipment-operator`
reads the HDMI physical address of a `Display`.

## Design

The operator publishes each connector, and it leaves each choice to a
claim or a `Display`. A connector whose monitor is gone stays
published with a taint. If the operator removed the device instead,
the kubelet would retry each claim on it with no limit.

The compositor is DRM master. The operator opens the card only while
it has a connection to Weston, and it gives up master again at once,
because the compositor fails every commit while it doesn't have
master. A claim is identified by the Wayland socket that its window
connects to, not by the app-id, because the client chooses its own
app-id. The control socket is in a volume that only this pod mounts,
because a client that can reach it can place any window.

The operator decides the arrangement of each screen. The layout module
in the `weston` component stores no layout of its own, so the
operator sends the whole state again on each new connection. The
operator rejects a module with a different protocol version, and any
change to the module needs a new revision of `weston`. Each `Display`
is named by the monitor's identity. `audio-operator` builds the same
identity from the monitor's ELD, so that a claim can pair a screen
with its speakers.

## Finding things

- `docs/content/docs/reference/openapi.json` and `routes.md` are
  generated from the operator's router, with text from
  `docs/apiref/`.
- `testdata/capture/` has the requests and the answers of the capture
  server. The tests of `display-api` and of `capture/` read the same
  files. `make test-capture` runs both programs together, over their
  mutual TLS.
- `smoke/display-capture.sh` checks that the `display-capture` image
  runs `/usr/bin/ffmpeg`, which is the path that the capture server
  calls.
- The EDID fixtures in `testdata/` come from real monitors. To read a
  monitor's EDID, run
  `od -An -tx1 /sys/class/drm/<card>-<connector>/edid`.
