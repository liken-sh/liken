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

Someone may be playing through the mixer, so a driver changes one
setting only, the mute of an input, and only when a client asks for it.
`mixer.Driver` has one method that writes, `Mute`. In `behringer/`, a
message with an argument changes a setting, so the encoder takes an
address and nothing else. Two other places make a packet with an argument.
`muteMessage` builds the mutes, and it takes the key of an input and not an
address. The request for levels is a constant. The fake mixer in
`behringer/behringertest/` accepts exactly the switches of the inputs with
0 or 1, and that request. It fails a test when it receives any other packet
that isn't a query on its allowlist. When you add a query, add its address
to that allowlist.

`mutecommand.go` takes a mute from the watch of the Mixers straight to the
driver, because a pass can wait for a status write. The driver sends it
once, and asks for the switch again until the mixer reports it or two
seconds have passed. The result waits for the next pass, which is the only
writer of the status. The process remembers the last ID of each input, and
takes the commands that it finds at its start as sent.

No log line, `Event`, or error of a mute says which input it was, because
the keys can come from somebody who types a password. The error of a send
ends the session, and its text is in the condition `Reachable`, so
`writeMute` leaves out the address of the switch.

Any client with the verb `patch` on `mixers/status` can write
`status.commands` and nothing else. The policy in
`deploy/admission-policy.yaml` tells a client from the operator by the
verb `update`, which only the operator needs.

The scheduler allocates a device from the class and the selector that
the status publishes. So `selection.go` evaluates them with the
scheduler's library and in the scheduler's order, and reports an error
where the scheduler would fail the allocation. The scheduler takes any
match, but here a second match is a fault, because a recording of the
wrong interface can't be repeated.

`recording-operator` imports `studio/` to resolve names, instruments,
backing tracks, and playback, so a change to an exported name or to the order of the channels changes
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
- `studio/playback.go` has the channels that a computer plays on, and
  `playbackstatus.go` their status. `sinkselection.go` finds their `Sink`.
- `studio/backingtracks.go` has the backing tracks, and
  `backingtrackstatus.go` their status.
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
