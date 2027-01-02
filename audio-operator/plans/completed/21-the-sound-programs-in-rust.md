# 21, The sound programs in Rust

Proposed and built on 2027-01-02. This is the part of `audio-operator` in [root plan
112](../../../plans/112-go-for-the-operators-and-rust-for-their-programs.md). [`display-operator` plan
33](../../../display-operator/plans/completed/33-the-screen-programs-in-rust.md) does the same for
the screen, and it designs `podtls`, which both capture servers use.

## The problem

Four things beside the operator run its whole Go binary of 43.7 MB: the wrappers of PipeWire and
WirePlumber, the capture server, and the hook that gives a container realtime priority. The hook's
copy is on the disk of each machine with sound. On a workstation on 2027-01-02, each wrapper had 5.5
MB of memory of its own, and the daemon that it wraps had 2.1 MB.

## The programs

| Crate | Program | Runs in |
| --- | --- | --- |
| `audio-operator/daemons/` | `/audio-daemons`, with the modes `pipewire`, `wireplumber`, and `endpoints-registered` | The containers `pipewire` and `wireplumber` |
| `audio-operator/realtime/` | `/allow-realtime`, static | The machine, as a hook of the container runtime |
| `audio-operator/capture/` | `/audio-capture` | The `DaemonSet` `audio-capture` |

They're in the operator's image. The nodes with the capture server have that image already, and
another one would store PipeWire's client library twice. The image grows by a few megabytes, because
the operator in Go stays in it. The gain is memory, and a hook that should take about 1 MB on each
machine.

## The wrappers

**A daemon still needs a wrapper.** PipeWire and WirePlumber restart for a new configuration. If the
daemon were the container's first process, the kubelet would put each of these restarts through its
crash backoff, and the second one within ten minutes would be 10 seconds without sound. No rule for
restarts in Kubernetes 1.37 avoids that wait.

- **PipeWire and WirePlumber keep a container each,** with one program for both. One process would
  lose the separate logs, restart counts, and capabilities.
- **A crash isn't repaired in place.** The wrapper ends with the daemon's status, so the kubelet's
  count shows crashes and nothing else.
- **A daemon restarts once for each change,** also when several events come for it. The watch opens
  before the daemon starts.
- **WirePlumber follows a new PipeWire.** It waits up to 6 minutes for one to return.
- **A lost registration with BlueZ ends the container,** after one minute of grace and three misses
  20 seconds apart. The reason is in the container's termination message. The watch of BlueZ never
  blocks the wait for the daemon.

Each wrapper has one thread that waits in one `poll` for the daemon, a signal, a change of a file,
the connection to BlueZ, and a deadline. So the program has no lock, and no second thread can hold
up the end of the container. The wait for PipeWire's socket is an inotify watch too, and a try at
least every 2 seconds finds a PipeWire that no event reported. The daemon starts with an empty mask
of blocked signals.

**The crate `kubernetes/supervise` has what these wrappers share with the one of weston:** the
daemon as a child, the signals, the exit status, the `poll`, and the watch for a file.
[`display-operator` plan 33](../../../display-operator/plans/completed/33-the-screen-programs-in-rust.md)
says why.

**The probe `graph-answers` goes away.** `pw-cli info 0` takes its place as the startup probe. It
exits with 255 without a PipeWire, and with one it prints 1 KB, where `pw-dump` prints more than the
kubelet keeps. The operator still proves the whole graph with its own first read.

## The realtime hook

The container runtime starts the hook as root before each container with realtime priority. **It
always exits with 0,** because another status keeps the container from starting, and a container
without the priority is better than none. That holds after a panic too. So this program is an
exception to root plan 112's rule that a panic aborts: its panic handler exits with 0.

A static Rust program with the same wait took 1.5 ms for each run on 2027-01-02, and the Go one 16.6
ms.

## The capture server

**`audio-api` reads the public request, and the capture server captures.** The server gets a
small document in place of the routes, the `Accept` headers, and the time ranges:

```json
{"node": "liken.audio.card1-pcm3", "direction": "sink", "format": "opus",
 "beginSeconds": 0, "endSeconds": 5, "bitrate": 96}
```

- `POST /capture` records, and `GET /nodes/<direction>/<name>` gives the rate and the channels.
- The server refuses a field that it doesn't know, and checks each limit again.
- A failure is a status and `{"reason", "message"}`, with one of the reasons `NotFound`, `Invalid`,
  `NoSuchNode`, `Busy`, `PipeWireUnavailable`, `WrongTarget`, and `EncoderFailed`. `audio-api`
  makes the public answer and `Retry-After` from it.
- A body that ends early ends without its last chunk, so the client can tell.
- The server always has TLS 1.3 with the three hybrid key exchanges. `TLS_MIN_VERSION` and
  `TLS_KEY_EXCHANGE_GROUPS` go from its manifest, so nobody can weaken this connection. `audio-api`
  keeps both for its public port.

**It's a client of PipeWire itself,** and only while somebody records. An event tells it that the
link is there, in place of a `pw-dump` every 20 to 250 ms. PipeWire's thread copies the samples into
a buffer of two seconds and never waits for the client, so a slow client loses whole blocks. On
2027-01-02, four slow clients of a `Source` with 18 channels took the server to 43 MB, and its limit
is 64Mi. A `Source` keeps its channels numbered and unmixed, and a `Sink` is heard through its
monitor.

**The recording stays on its node.** By WirePlumber's defaults, a stream whose device goes away
moves to the default one, and the client would hear another room. The stream forbids that, so its
body breaks off.

**The client isn't `recording-operator`'s crate `hearing`.** That one doesn't know the monitor of a
`Sink`, and a hardware operator must not depend on an application.

**A panic in one request ends that request.** The log has a line for it, and the stream, the encoder,
and the place in the limit are free again. The body breaks off without its last chunk. A panic in
PipeWire's callbacks can't go through its C library, so it ends the connection of that recording.
A panic in the listeners or the metrics ends the process, because it would go on with nothing that
anybody sees. The tables that unwind the stack take 0.25 MB.

**`flac` and `opusenc` stay processes.** An encoder that fails ends one recording. Their libraries
would save less than 2 MB for each recording, and need `unsafe` code.

**The `DaemonSet` stays.** A pod for each recording would wait for the scheduler, a claim, and a
certificate, and `audio-api` would need the right to create pods. A prototype of the idle server had
less than 1 MB of memory of its own on 2027-01-02.

## What stays in Go

`declare` shares the rules for layouts with the operator. The graph, the controls of ALSA, and BlueZ
meet the objects in one pass of the operator, and a second process would need a protocol for all of
it. `audio-api` signs, checks tokens, and watches.

## Proof

- **Shared files.** `audio-operator/testdata/capture/` has a file for each request, refusal,
  failure, and answer. The tests of `audio-api` and of the server read the same ones, and
  `make test-capture` runs both programs together on a real PipeWire. The smoke script of the image
  takes a null sink in each format, with a client certificate.
- **The wrappers** pass the cases of the Go tests with real children. On a real machine, a new
  layout restarts PipeWire, and WirePlumber follows, with a restart count of 0. A daemon that is
  killed ends its container with 137.
- **The hook** raises the limit, and exits with 0 for bad input, a process that is gone, a closed
  input, and a panic.
- **A known tone** in FLAC and WAV decodes to the samples that PipeWire's node got, at several
  levels. The channels of a `Source` with 18 inputs stay in place.
- **A client that leaves** leaves no encoder and no stream behind.

Only hardware shows a receiver that turns off and on, a lost registration with BlueZ, and the
priority of PipeWire's thread.
