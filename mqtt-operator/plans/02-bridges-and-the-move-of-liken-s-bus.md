# 02, Bridges and the move of liken's bus

Proposed on 2026-12-04. Nothing is built.

[Plan 01](01-brokers-and-client-certificates.md) builds the `Broker`
kind and its client certificates. This plan builds the `Bridge` kind,
gives liken's own clients TLS, and moves them from
`media-operator/deploy/bus.yaml` onto a `Broker`.

## What this plan builds

### `Bridge`

A `Bridge` connects two brokers with Mosquitto's own bridge. Each end
names a `Broker`, managed or external, so every `Bridge` has the same
shape. At least one end is managed, because Mosquitto runs the bridge
inside a broker that the operator configures. The bridge
lists each topic pattern, its direction, and the prefix that each side
sees, so only the named topics cross. A `Bridge` is its own kind and
not a field of one `Broker`, because it is a relation between two
brokers, and with a broker for each domain the bridges are how a
person sees which domains talk.

The first use is Home Assistant: the media `Broker` bridges each
Player's state out to the broker that Home Assistant reads, and each
Player's commands back in.

### Clients

A component that the operator's clients belong to, such as
`media-operator`, names its bus as a `Broker`, and the operator's
status of that `Broker` gives the address and whether it uses TLS. A
client outside liken reads its address as a URL. `mqtts://` makes it
connect with TLS and present its pod's certificate, and `mqtt://`
makes it connect in plaintext to a broker that the person runs. The
Go clients and `rumqttc` gain TLS on rustls with the `aws-lc-rs`
provider, which root plan 96 part 2 moved every Rust client to.

## The move from today's bus

1. `mqtt-operator` ships, with no change to any other component.
2. `media-operator`'s base replaces `bus.yaml` with a `Broker` that
   has a mutual TLS listener and, for this one release, a plaintext
   listener. `media-operator` and `library-operator` give each pod
   they create a certificate and an `mqtts://` address. A cluster that
   points them at its own broker with an `mqtt://` address sees no
   change.
3. The next release removes the plaintext listener from the media
   `Broker`.

A cluster that runs its own broker declares it as an external
`Broker`, bridges the media `Broker` to it, and can move it under the
operator later by editing that `Broker`.

## Open questions

- Does Mosquitto apply a changed bridge on a reload, or only on a
  restart? A restart drops every connection for a moment.
- Can Home Assistant's MQTT integration discover a `media_player`, or
  does a Player need a custom integration?
- How does the operator adopt a running Mosquitto with its data and
  its clients?

## The manual

- Bridge two brokers, in the cluster or outside it.
- Adopt an existing Mosquitto as a managed `Broker`.
- Troubleshoot a bridge.
