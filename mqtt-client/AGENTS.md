# Working on mqtt-client

This directory contains `mqtt-client`, a Rust crate. `README.md` says
what it is for and describes its calls.

## How it runs

The crate runs inside the process of each program that links it
through a path dependency. To list them, run
`grep -rl --include=Cargo.toml mqtt-client .` at the top of the
repository. `media-screen` links it for the idle screen and the media
browser. A change here reaches each of them in the same commit, so run
the tests of the crate and of each program.

## Design

The crate knows how a pod connects, and nothing about what it says. A
rule about a topic belongs to the program that uses the topic.

`Outbox` holds what waits for the broker, and every rule about order,
outages, and acknowledgements. It opens no socket and reads no clock,
so its tests give it each answer of the broker directly.

`Connection` owns `rumqttc`'s event loop. It is the only place that
gives `rumqttc` something to send, and it does so only while a session
is open. Two properties of `rumqttc` 0.25 require this:

- Its queue keeps what a program wrote during an outage and sends it
  at the next connect, ahead of the SUBSCRIBE. When the queue is full,
  a SUBSCRIBE finds no room, and the program hears nothing for the
  whole session.
- `EventLoop::clean` keeps a packet that waited for its identifier,
  and the next session then sends nothing. So the connection makes a
  new `MqttState` after each session.

A poll of the event loop is never dropped halfway, because that would
start a connect again. The connection fills the queue while the poll
waits.

`retained` sends a SUBSCRIBE and an UNSUBSCRIBE one after the other. A
broker answers the packets of a connection in their order, so the
UNSUBACK says that every retained message has arrived.

## Finding things

- The Go clients of the same bus are `media-operator/bus.go` and
  `library-operator/bus.go`. They use the same backoff, keepalive,
  form of a client identifier, and paths of the certificate, so a
  change to one of these needs the same change in the others.
- `tests/broker/` runs the client against `FakeBroker` over real
  sockets. The rules that depend on an exact order of the broker's
  answers have their tests in `src/outbox/tests.rs`.
