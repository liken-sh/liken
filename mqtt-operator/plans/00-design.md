# The mqtt-operator design

Proposed on 2026-12-04. Nothing is built.

## The problem

`media-operator`, `library-operator`, and `media-screen` send button
presses, play reports, and scanner status over MQTT. Today the broker
is one `Deployment` in `media-operator/deploy/bus.yaml`. It listens in
plaintext and lets any client connect without a name or a password.
Root plan 96 asks for TLS and a client certificate on that bus, and
`media-operator` would then also have to be a certificate signer for
pods of other components.

The bus is not `media-operator`'s. Several components use it, and
`observatory-operator` and `astrophotography-operator` may use MQTT
later. A home cluster often runs its own broker as well, for Home
Assistant and Zigbee2MQTT. Home Assistant accepts only one MQTT
integration, so a cluster that wants liken's Players in Home
Assistant has put liken's traffic on that broker, beside every other
device in the house.

## The design

`mqtt-operator` is a Go operator that runs MQTT brokers, issues their
certificates, and connects them with bridges. It ships as its own
image and `deploy/` base, separately from the OS, so a change to a
broker does not need a release that reboots the fleet. It copies the
shape of `people-operator`: one `Deployment` in `liken-system`, leader
election, and watches through `kubernetes/informer`.

### `Broker`

A `Broker` in `mqtt.liken.sh` is one Mosquitto broker in the
`Broker`'s namespace. The operator creates its `Deployment`, its
`Service`, and its configuration. Each domain declares its own
`Broker`: `media-operator`'s base declares the one that media and
library use, and an observatory can declare another. A broker
requests about 16 MiB, so a private broker for each domain costs
little, and each domain keeps its own topics.

A listener with mutual TLS is the default. A client presents a
certificate that the operator signed, and the broker presents one
too. The owner can add a plaintext listener to a `Broker`, for a
device that cannot present a certificate. Mosquitto's OpenSSL must be
3.5 or newer to offer the hybrid key exchange that root plan 96 asks
for.

### Certificates

The operator is a signer for `PodCertificateRequest`s, as
`library-operator` is for gossip in its plan 104. A client pod mounts
a `podCertificate` volume and a `clusterTrustBundle` volume, and the
kubelet requests and renews the certificate. The operator keeps its CA
in a `Secret` in `liken-system` and publishes the CA's certificate in
a `ClusterTrustBundle`.

A pod receives a certificate only when its `ServiceAccount` may `use`
the signer. The operator checks this with a `SubjectAccessReview`
against a rule in `certificates.k8s.io` on `signers`, with the signer's
name as the `resourceName`. The base ships a `ClusterRole` that grants
it. An operator that creates client pods, such as `media-operator`,
creates their `ServiceAccount` and its `RoleBinding` in the pod's
namespace, and its own `ClusterRole` has `bind` on that role. A person
grants it to their own clients, such as Home Assistant, with one
`RoleBinding`. The identity in each certificate is a URI SAN with the
pod's namespace and `ServiceAccount`, so a broker's access rules can
name a client later.

### `Bridge`

A `Bridge` connects two brokers with Mosquitto's own bridge. Each end
is a `Broker` in the cluster or the address of a broker outside the
operator's control, with a `Secret` for its credentials. The bridge
lists each topic pattern, its direction, and the prefix that each side
sees, so only the named topics cross. A `Bridge` is its own kind and
not a field of one `Broker`, because it is a relation between two
brokers, and with a broker for each domain the bridges are how a
person sees which domains talk.

The first use is Home Assistant: the media `Broker` bridges each
Player's state out to the broker that Home Assistant reads, and each
Player's commands back in.

### Clients

Each client of a bus reads its address as a URL. `mqtts://` makes it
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

A cluster that runs its own broker can move it under a `Broker` later,
and bridge the media `Broker` to it.

## Open questions

- Is there one signer for the operator, or one for each `Broker`? One
  CA is simpler. A signer for each `Broker` lets RBAC decide which
  pods may reach which broker.
- Does Mosquitto apply a changed bridge on a reload, or only on a
  restart? A restart drops every connection for a moment.
- Can Home Assistant's MQTT integration discover a `media_player`, or
  does a Player need a custom integration?
- How does the operator adopt a running Mosquitto with its data and
  its clients?

## The manual

The guides, each of which becomes a skill for the component's users:

- Install `mqtt-operator`.
- Declare a broker.
- Connect a client: the `RoleBinding`, the volumes, and the address.
- Bridge two brokers, in the cluster or outside it.
- Adopt an existing Mosquitto.
- Troubleshoot a broker, a certificate, or a bridge.
