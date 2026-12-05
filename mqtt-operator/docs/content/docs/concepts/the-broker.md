---
title: The Broker
weight: 10
---

# The `Broker`

A `Broker` is one MQTT broker that clients in the cluster connect to.
Each domain of a cluster, such as media or an observatory, can declare
its own `Broker`, so each domain keeps its own topics and its own
clients. A `Broker` is namespaced, and a client names it by its
namespace and its name.

A `Broker` is either managed or external. A client reads the address
of either kind from `status.address`, so a client does not need to
know which kind it connects to.

## A managed `Broker`

A `Broker` with no `spec.external` is managed. `mqtt-operator` runs
Mosquitto for it in the `Broker`'s namespace. The operator creates
these objects, each with the `Broker`'s name and an owner reference to
the `Broker`, so Kubernetes deletes them when you delete the `Broker`:

* a `ServiceAccount` for the broker's pod;
* a `RoleBinding` of that `ServiceAccount` to the `ClusterRole`
  `mqtt-client`, so the broker's pod can get its own certificate from
  the signer;
* a `ConfigMap` with `mosquitto.conf` and `openssl.cnf`;
* a `Service`;
* a `Secret` `<name>-bridges` whose file `bridges.conf` has the
  settings of each `Bridge` whose local end is this `Broker`, which
  can contain the password of a remote broker;
* a `StatefulSet` with one replica, whose pod is `<name>-0`.

A `Broker` with `spec.storage` also gets the `PersistentVolumeClaim`
`data-<name>-0`, which the `StatefulSet` creates. Kubernetes keeps the
claim when you delete the `Broker`.

The broker listens with mutual TLS. It presents a certificate that the
operator signed, and it accepts only a client that presents a
certificate from the same signer.
[Client certificates](/docs/concepts/client-certificates/) explains
the signer. Mosquitto uses the common name of the client's
certificate as the client's username, so its log names each client by
its namespace and `ServiceAccount`. The operator writes no access
rules, so each client with a certificate can read and send every
topic on the broker.

Mosquitto does not tie a client identifier to a certificate. When a
client connects with the identifier of a client that is connected,
Mosquitto disconnects the first client. So a client can disconnect
another client whose identifier it knows. The operator's own
connection and the client of each bridge on the local broker have
identifiers that end with 128 random bits, and no status or `Event`
shows them. A client can still publish on any topic outside `$SYS`,
because the broker has no access rules. Mosquitto refuses a client's
publish under `$SYS`, where each bridge publishes its state, so a
client cannot change the `Connected` condition of a `Bridge`.

The owner can add a second listener with no TLS, in
`spec.plaintextPort`, for a device that cannot present a certificate.
That listener accepts any client with no name or password.

The default TLS settings are TLS 1.3 and the key exchange groups
`X25519MLKEM768`, `SecP256r1MLKEM768`, and `SecP384r1MLKEM1024`. Each
of these groups pairs ML-KEM, a post-quantum key exchange, with a
classical one. Mosquitto has no setting for the groups, so the
operator writes them into `openssl.cnf`, and OpenSSL reads that file
when the broker starts.

With no `spec.storage`, the broker keeps its retained messages in
memory only. When the broker's pod stops, the retained messages are
lost, and each client publishes its retained state again when it
connects again. With `spec.storage`, Mosquitto saves its retained
messages and the persistent sessions of its clients to a volume every
60 seconds and when it stops, and reads them when it starts, so they
survive a restart.
[Declare a broker](/docs/guides/declare-a-broker/#keep-retained-messages-on-a-volume)
shows how.

A `StatefulSet` never runs two pods of one ordinal, so the old pod
stops before the new pod starts, and two brokers never serve the
`Service` at the same time. Two brokers with the same bridges would
take over each other's bridge connections on the remote broker, and
the clients would split between them. For the same reason, when the
broker's node stops answering, Kubernetes does not start the broker on
another node until the old pod is gone from the API server.
[Troubleshoot](/docs/guides/troubleshoot/#a-broker-whose-node-is-down)
says what to do then.

The address of a managed `Broker` is
`mqtts://<name>.<namespace>.svc:<port>`. The port is 8883 unless
`spec.port` sets another one. When `spec.plaintextPort` is set,
`status.plaintextAddress` is the address of the plaintext listener,
as `mqtt://<name>.<namespace>.svc:<port>`.

The `Available` condition is `True` when the broker's pod is
available. The pod is ready when Mosquitto listens on each of its
ports. Its readiness probe finds the listening sockets in
`/proc/net/tcp` and `/proc/net/tcp6`, and opens no connection to the
broker, so the probe adds no line to the broker's log.

A `Bridge` copies topics from a managed `Broker` to a second `Broker`,
in either direction. Mosquitto's own bridge runs in the managed
broker's pod. A change to a `Bridge` does not replace the pod: the
`reloader` container tells Mosquitto to read the changed bridges, and
the broker's clients stay connected. When one change ends two or
more bridges, the reloader restarts Mosquitto instead, because
Mosquitto 2.1.4 skips one of them when it reads its bridges again.
Each restart disconnects every client, and the kubelet waits up to 5
minutes before a restart that follows another one within 10 minutes.
[Change a bridge](/docs/guides/bridge-two-brokers/#change-a-bridge)
says when that happens.
[Bridge two brokers](/docs/guides/bridge-two-brokers/) shows how.

`status.trustBundle` selects the CA of the broker's certificate for a
client pod's `clusterTrustBundle` projection, as
[Connect a client](/docs/guides/connect-a-client/#mount-the-certificate-and-the-ca)
shows.

## An external `Broker`

A `Broker` with `spec.external` describes a broker that the operator
does not run, such as one that Home Assistant already uses. You give
its address, a `Secret` with the credentials to connect, and a
`ConfigMap` with the CA that signed the broker's certificate. The
operator connects to the broker as an MQTT 3.1.1 client and keeps the
connection open. The `Reachable` condition is `True` while that
connection is open, and `status.tls` shows the TLS version and the key
exchange group that the connection negotiated.

The address of an external `Broker` is `spec.external.address`. When
the `Broker` names a CA, the operator publishes the CA in the
`ClusterTrustBundle` `mqtt.liken.sh.<namespace>.<name>`, so a client
pod in any namespace can mount it. The `CertificateAuthorityPublished`
condition is `True` while that bundle has the CA. Until it does,
`status.address` is empty, because a client that found no bundle would
check the broker against the CAs of its own image, and the clients of
the `Broker` wait as they wait for any `Broker` with no address.

A broker can start as an external `Broker` and move under the operator
later. You edit the same `Broker`: remove `spec.external`, and the
operator starts to run Mosquitto for it. `status.address` changes to
the address of the managed broker, so a client that reads its address
from `status.address` connects to the new broker, and nothing that
names the `Broker` changes. The resource definition refuses a `Broker`
that has `spec.external` together with a field of a managed broker:
`port`, `plaintextPort`, `tls`, `resources`, `image`,
`priorityClassName`, or `storage`. It also refuses a managed `Broker` whose name has a `.`, because the name of the
broker's `Service` cannot have one, so an external `Broker` with a `.`
in its name cannot move under the operator.

[Declare a broker](/docs/guides/declare-a-broker/) shows both kinds,
and the [reference](/docs/reference/brokers/) lists every field.
