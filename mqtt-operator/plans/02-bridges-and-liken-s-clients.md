# 02, Bridges and liken's clients

Proposed on 2026-12-04. Nothing is built.

[Plan 01](completed/01-brokers-and-client-certificates.md) builds the
`Broker` kind and its client certificates. This plan builds the
`Bridge` kind, and connects `liken`'s own clients to a `Broker` with
TLS and a pod certificate.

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

The first use is Home Assistant. Home Assistant accepts one MQTT
integration, so it reads one broker. A domain's private `Broker`
reaches Home Assistant through a `Bridge` to that broker: the media
`Broker` bridges each Player's state out to it, and each Player's
commands back in.

### Clients

`media-operator`'s base declares its bus as a managed `Broker`, in
place of the Mosquitto `Deployment` of `bus.yaml`. A component whose
clients use a bus, such as `media-operator`, names that bus as a
`Broker`, and reads the address from the `Broker`'s status. The
address is a URL. `mqtts://` makes a client connect with TLS and
present its pod's certificate, and `mqtt://` makes it connect in
plaintext. The `Broker`'s mutual TLS listener is the default. A
plaintext listener is an exception that the cluster's owner declares
on the `Broker`, for a device that cannot present a certificate.

A client names the `Broker`, not its address. So an external `Broker`
can later become a managed one, by an edit of that `Broker`, and no
client changes. The Go clients and `rumqttc` gain TLS on rustls with
the `aws-lc-rs` provider, which root plan 96 part 2 moved every Rust
client to.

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
