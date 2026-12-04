# 01, Brokers and client certificates

Proposed on 2026-12-04. Nothing is built.

[`00-design.md`](00-design.md) is the design of the component. This plan
builds the first version: the `Broker` kind, managed and external, and
the certificates of its clients. [Plan 02](02-bridges-and-the-move-of-liken-s-bus.md)
builds the `Bridge` kind and moves liken's own clients onto a `Broker`.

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

## What this plan builds

One signer, `mqtt.liken.sh/client`, with one CA, signs every client
certificate. A signer for each `Broker` would let RBAC decide which
pods reach which broker, but the identity in each certificate already
names the client, so a broker's access rules can decide that with one
CA. One CA is one key to rotate.

The operator copies the shape of `people-operator`: one `Deployment` in
`liken-system`, leader election, and watches through
`kubernetes/informer`.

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

### An outside broker is a `Broker` too

A `Broker` with `spec.external` describes a broker that the operator
does not run: its address, a `Secret` with the credentials to connect,
and the CA that the broker presents. A CEL rule in the CRD makes
`spec.external` and the fields of a managed broker exclusive. The
operator connects to an external `Broker` and reports a `Reachable`
condition, with the TLS version and key exchange it negotiated.

A cluster's own broker, such as the one Home Assistant reads, starts
as an external `Broker`. When the owner moves it under the operator,
they edit the same `Broker` to be managed, and each `Bridge` and
client that names it stays the same.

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

## The manual

The guides of this plan, each of which becomes a skill for the
component's users:

- Install `mqtt-operator`.
- Declare a broker, managed or external.
- Connect a client: the `RoleBinding`, the volumes, and the address.
- Troubleshoot a broker or a certificate.
