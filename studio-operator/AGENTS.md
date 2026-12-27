# Working on studio-operator

`studio-operator` is a Go Kubernetes operator. `README.md` says what
it is for and describes its kinds.

## How it runs

The operator is one unprivileged `Deployment` in `liken-system`, with
leader election. It watches every `Studio`, `Mixer`, `Source`,
`DeviceClass`, and `ResourceSlice`, and the `MidiPort`,
`MidiConnection`, and `Synthesizer` of `midi-operator`. A pass reads all of them from the
watches' stores, evaluates the selectors, and writes the status of
each `Mixer` and `Studio` that changed. A pass waits for the stores of
the audio, and never for the MIDI ones, because the audio must stay
usable without MIDI.

Each `Mixer` has one driver, which runs in its own goroutine and holds
the only connection to that mixer. A driver keeps its last state in
memory and starts a pass when the state changes. The status keeps the
last reading, so a new operator process shows it until the mixer
answers.

## Design

Someone may be playing through the mixer, so no driver changes a
setting. `mixer.Driver` has no method that writes. In `behringer/`, a
message with an argument changes a setting, so the encoder takes an
address and nothing else. The request for levels is the one packet with
an argument, and it's a constant that no caller can change. The fake
mixer in `behringer/behringertest/` fails a test when it receives any
other packet that isn't a query on its allowlist. When you add a query,
add its address to that allowlist.

The scheduler allocates a device from the class and the selector that
the status publishes. So `selection.go` evaluates them with the
scheduler's library and in the scheduler's order, and reports an error
where the scheduler would fail the allocation. The scheduler takes any
match, but here a second match is a fault, because a recording of the
wrong interface can't be repeated.

`recording-operator` imports `studio/` to resolve names, instruments, and
backing tracks, so a change to an exported name or to the order of the channels changes
what it records. `studio/` imports no Kubernetes client. The levels in
`behringer/meters.go` are for a program that shows them. The operator
itself never asks for them.

The selector of an instrument's port in the status isn't the one in the
spec. The operator adds the direction, because a keyboard has a port in
each direction, and the scheduler would take either.

`audio-operator` owns the `Source` kind, and `midi-operator` the MIDI
kinds. Their Go types are in their `main` packages, so `audiosource.go`,
`midi.go`, and `synthesizer.go` declare the fields that this operator
reads.

## Finding things

- `studio/wiring.go` expands channel and group names.
- `studio/backingtracks.go` has the backing tracks, and
  `sinkselection.go` finds the `Sink` of their returns.
- `studio/instruments.go` has what a program needs to claim the ports of
  an instrument, and `portselection.go` finds them.
- `behringer/protocol.go` has every address that the driver sends, the
  supported models, and where each part of the protocol is
  documented. Its package comment says what has been checked
  against a mixer, and what hasn't.
- `behringer/session.go` follows one connection, from the subscription
  to the loss of the mixer.
- `reasons.go` has the reasons of the conditions. The manual's guides
  explain each one, so a new reason needs an entry there.
