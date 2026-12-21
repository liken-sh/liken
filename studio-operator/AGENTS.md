# Working on studio-operator

`studio-operator` is a Go Kubernetes operator. `README.md` says what
it is for and describes its kinds.

## How it runs

The operator is one unprivileged `Deployment` in `liken-system`, with
leader election. It watches every `Studio`, `Mixer`, `Source`,
`DeviceClass`, and `ResourceSlice`. A pass reads all of them from the
watches' stores, evaluates the selectors, and writes the status of
each `Mixer` and `Studio` that changed.

Each `Mixer` has one driver, which runs in its own goroutine and holds
the only connection to that mixer. A driver keeps its last state in
memory and starts a pass when the state changes. The status keeps the
last reading, so a new operator process shows it until the mixer
answers.

## Design

Someone may be playing through the mixer, so no driver changes a
setting. `mixer.Driver` has no method that writes. In `behringer/`, a
message with an argument changes a setting, so the encoder takes an
address and nothing else. The fake mixer in `behringer/behringertest/`
fails a test when it receives any packet that isn't a query on its
allowlist. When you add a query, add its address to that allowlist.

The scheduler allocates a device from the class and the selector that
the status publishes. So `selection.go` evaluates them with the
scheduler's library and in the scheduler's order, and reports an error
where the scheduler would fail the allocation. The scheduler takes any
match, but here a second match is a fault, because a recording of the
wrong interface can't be repeated.

`recording-operator` imports `studio/` to resolve names, so a change to
an exported name or to the order of the channels changes what it
records. `studio/` imports no Kubernetes client.

`audio-operator` owns the `Source` kind. Its Go types are in its
`main` package, so `audiosource.go` declares the fields that this
operator reads.

## Finding things

- `studio/wiring.go` expands channel and group names.
- `behringer/protocol.go` has every address that the driver sends, the
  supported models, and where each part of the protocol is
  documented. Its package comment says what has been checked
  against a mixer, and what hasn't.
- `behringer/session.go` follows one connection, from the subscription
  to the loss of the mixer.
- `reasons.go` has the reasons of the conditions. The manual's guides
  explain each one, so a new reason needs an entry there.
