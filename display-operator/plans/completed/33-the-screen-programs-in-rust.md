# 33, The screen programs in Rust

Proposed and built on 2027-01-02. This is the part of `display-operator` in [root plan
112](../../../plans/112-go-for-the-operators-and-rust-for-their-programs.md), and it designs the
crate `podtls`. [`audio-operator` plan 21](../../../audio-operator/plans/completed/21-the-sound-programs-in-rust.md)
does the same for sound.

## The problem

The wrapper of weston and the capture server are modes of the operator's Go binary of 43.5 MB, and
neither calls the Kubernetes API. On a workstation on 2027-01-02, the capture server had 5.6 MB of
memory of its own before its first request, and 10.3 MB after twenty. It also repeats the whole
grammar of `display-api`'s public requests.

## The programs

| Crate | Program | Runs in |
| --- | --- | --- |
| `display-operator/compositor/` | `/display-compositor` | The container `weston` |
| `display-operator/capture/` | `/display-capture` | The `DaemonSet` `display-capture` |
| `kubernetes/podtls/` | A library | Both capture servers |
| `kubernetes/supervise/` | A library | The wrappers of weston, PipeWire, and WirePlumber |

`/display-compositor` is in the operator's image beside the Go binary, so that image grows by up to
1 MB. The image `display-capture` has ffmpeg and the capture server, and no Go.

## The wrapper of weston

[Plan 29](29-the-compositor-restarts-inside-its-container.md) says why weston restarts
inside its container. That stays:

- **The operator asks for a restart** with a file that has weston's pid. The wrapper starts weston
  again only for that pid. Each other end is a crash, and ends the container with weston's status.
- It clears old requests at its start, and waits up to 30 seconds for `weston.ini`.
- weston keeps its path `/usr/bin/weston`, because the operator finds its process by it. It keeps
  its umask of 0, so that clients with another user can connect. The library for hotplug is
  preloaded for weston alone.

The wrapper has one thread and one `poll`, as those of `audio-operator` have. What they share is in
the crate `kubernetes/supervise`: a daemon as a child, the signals that are passed on, the exit
status that the container ends with, and the watch for a file. An error there takes the sound or
the picture from a machine, so the repository has it once, with its own tests. A change to the crate
releases both operators. When a daemon starts again is a rule of each operator, and isn't in the
crate.

## The capture server

**`display-api` reads the public request, and the capture server captures:**

```json
{"connector": "DP-1", "format": "mp4", "beginSeconds": 0, "endSeconds": 10,
 "region": {"unit": "percent", "x": 0, "y": 0, "width": 50, "height": 100},
 "width": 1280, "framerate": 15}
```

- `POST /capture` captures, and `GET /screens/<connector>` gives the size, the scale, the refresh
  rate, and the codecs.
- The server refuses a field that it doesn't know, and checks each limit again. It alone knows the
  size of the screen, so it alone checks a region against it.
- A failure is a status and `{"reason", "message", "untilUnixSeconds"}`, with one of the reasons
  `NotFound`, `Invalid`, `Busy`, `CompositorUnavailable`, `CaptureDenied`, and `EncoderFailed`.
  `display-api` makes the public answer and `Retry-After` from it.
- A body that ends early ends without its last chunk.
- **No public answer changes.** `HEAD` of an MP4 names its codecs, so Go keeps the table of the
  levels of H.264 for that answer.

**It holds nothing between two requests:** no connection to weston, no thread, and no buffer. The
test of the GPU runs once, when the pod starts, because the metric
`display_capture_conversion` says its answer.

The Wayland client is the crate `wayland-client`, with code that is made from weston's protocol, in
place of about 1,200 lines by hand. The rows of a frame go from weston's memory straight into
ffmpeg's pipe. weston's layout module doesn't change.

**A panic in one request ends that request,** and the captures of the other screens go on.
`audio-operator` plan 21 says what it ends and what it costs.

**ffmpeg stays a process for each request.** A GPU driver that crashes or takes too much memory then
ends one capture. The CPU of a clip stays as it is, because nearly all of it is ffmpeg's.

**The `DaemonSet` stays,** for the reasons in `audio-operator` plan 21. A container in the
operator's pod isn't possible either: the kubelet starts a pod only after its certificate is there,
so no screen could be claimed while the signer is away.

## `podtls`

The crate serves what the server half of the Go package `kubernetes/podtls` serves, with rustls and
its provider `aws-lc-rs`:

- **The pod's files are read at each handshake,** so a new certificate or a new CA needs no restart.
- **A client needs a certificate** from that CA, and its one URI has to name the expected
  `ServiceAccount`. The check is in the handshake, so a refused client gets an alert and no request
  runs.
- **TLS 1.3 alone, with the three hybrid groups** `X25519MLKEM768`, `SecP256r1MLKEM768`, and
  `SecP384r1MLKEM1024`. There are no session tickets, and a handshake has 10 seconds.
- `TLS_MIN_VERSION` and `TLS_KEY_EXCHANGE_GROUPS` go from the capture server's manifest, so nobody
  can weaken this connection. `display-api` keeps both for its public port.

A prototype with rustls 0.23.49 and aws-lc-rs 1.20.0 met the Go client on 2027-01-02. All three
groups worked with a CA of ML-DSA-87 and one of ECDSA P-384. It refused a client without a
certificate, with one of another CA, with another `ServiceAccount`, and with a classical group
alone. The client refused the name of another node. New files worked without a restart. aws-lc-rs
calls its ML-DSA unstable, so each new release of these crates has to pass the same test.

## What stays in Go

`declare` shares the rules for modes with the operator. DDC/CI, the kernel's uevents, and the link
to weston's layout module meet the objects in the operator's passes. `display-api` signs, checks
tokens, and watches.

## Proof

- **Shared files.** `display-operator/testdata/capture/` has a file for each request, refusal,
  failure, and answer. The tests of `display-api` and of the server read the same ones. The smoke
  script repeats the refusals above with a certificate from the Go package.
- **The wrapper** passes the cases of the Go tests with a real child. On a real machine, a new mode
  restarts weston with a restart count of 0, and a weston that is killed ends its container with
  137.
- **A still has the same bytes** as the Go server's for the same frame. A clip plays in a browser,
  has the right length, and survives a slow reader. A new mode in the middle of a clip ends the body
  early.

Only hardware shows the DRM master and hotplug after a restart inside the container, VA-API on each
kind of GPU, and a certificate that a real kubelet wrote.

## What we set aside

- **An ffmpeg of our own, with only the parts that a capture needs.** In a trial on 2027-01-02 it
  was 2.9 MB, in place of a layer of 216 MB, and its PNG and JPEG had the same bytes as Debian's. It
  saves disk and has nothing to do with the language, so it needs a plan of its own.
