# 01, Brokers and client certificates

Proposed on 2026-12-04. Built on 2026-12-04. The drill on the `lab`
fleet has not run, so no real kubelet has requested a certificate from
this signer yet. "As built" below records the design as built and the
evidence for it.

On 2026-12-05, [plan 07](07-retained-messages-on-a-volume.md) moved
each managed broker from the `Deployment` that this plan names to a
`StatefulSet`, and renamed the reasons `DeploymentAvailable` and
`DeploymentUnavailable` to `StatefulSetAvailable` and
`StatefulSetUnavailable`.

On 2026-12-04 the reloader moved out of the operator's image. It is
now a script for the BusyBox shell of the Mosquitto image, in
`reloader.go`, so a new release of the operator no longer changes the
broker's pod template and no longer replaces each broker's pod. The
script sends one SIGHUP each time it starts, in place of the
comparison of `..data` with the time of Mosquitto's process. That
comparison read the time of Mosquitto's directory in `/proc`, and a
new reloader container mounts a new `/proc`, whose directories take
the time of their first read. The script also sends a SIGHUP when the
kubelet adds or removes the link of a file, because the kubelet
creates the link of a new bridge's file after it renames `..data`.
The sections below describe the reloader as it was first built.

[`00-design.md`](../00-design.md) is the design of the component. This plan
builds the first version: the `Broker` kind, managed and external, and
the certificates of its clients. [Plan 02](02-bridges.md)
builds the `Bridge` kind and connects `liken`'s own clients to a
`Broker`.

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
integration, so it reads one broker, and a domain's messages reach
Home Assistant only through a bridge to that broker.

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

Each `Bridge` and client names a `Broker`, not an address. So an
external `Broker` can later become managed, by an edit of the same
`Broker`, and nothing that names it changes.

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

## As built

### The `Broker` API

`Broker` is a noun for the thing that a person declares, in the group
`mqtt.liken.sh`, version `v1alpha1`, namespaced. Each field follows
the Kubernetes API conventions in `brand/names.md`:

- **`spec.port`** and **`spec.plaintextPort`**: the ports of the
  mutual TLS listener, 8883 by default, and of the plaintext
  listener, which exists only when the field is set. "Plaintext" is
  the word that TLS and Mosquitto's documentation use for a
  connection with no TLS. A port number has no unit.
- **`spec.tls.minimumVersion`**: `1.2` or `1.3`, `1.3` by default.
  Mosquitto's `tls_version` is a minimum too, but its name does not
  say so, and the field's name states the restriction.
- **`spec.tls.keyExchangeGroups`**: OpenSSL's names of the groups,
  `X25519MLKEM768`, `SecP256r1MLKEM768`, and `SecP384r1MLKEM1024` by
  default. RFC 8446 calls them groups, and "key exchange" says which
  groups, because a certificate's curve is also a group. The CRD
  allows only letters and digits in a name, and the operator refuses
  any other name with `SettingRefused`, because the name is written
  into a configuration file.
- **`spec.resources`**: the `ResourceRequirements` of the Mosquitto
  container. A request of 10m of CPU and 16Mi of memory, and a limit
  of 64Mi, by default.
- **`spec.external.address`**: an `mqtt://` or `mqtts://` URL, the
  form that the clients of plan 02 read. **`credentialsSecretName`**
  follows the `secretName` of a `Secret` volume, with the word for
  what the `Secret` contains. **`certificateAuthority.configMapName`**
  and **`key`** follow a `configMapKeyRef`. A CEL rule refuses
  `external` together with `port`, `plaintextPort`, `tls`, or
  `resources`, and a second rule refuses a `plaintextPort` equal to
  the TLS port.
- **`status.address`** and **`status.plaintextAddress`**: the URLs
  that clients connect to. **`status.tls.version`** and
  **`status.tls.keyExchangeGroup`**: what the operator's connection to
  an external `Broker` negotiated.
- **Conditions**: `Available` on a managed `Broker`, which has the
  meaning of a `Deployment`'s condition of the same name, with the
  reasons `DeploymentAvailable`, `DeploymentUnavailable`, `NameInUse`,
  `SettingRefused`, and `WriteRefused`. `Reachable` on an external
  `Broker`, with the reasons `Connected`, `Connecting` (status
  `Unknown`), `InvalidAddress`, `CredentialsUnavailable`,
  `CertificateAuthorityUnavailable`, `Unreachable`,
  `TLSHandshakeRefused`, and `ConnectionRefused`. Each transition
  posts one `Event`.

### A managed `Broker`

The operator creates a `ServiceAccount`, a `RoleBinding` to the
`ClusterRole` `mqtt-client`, a `ConfigMap`, a `Service`, and a
`Deployment`, each named after the `Broker` and owned by it. It
creates an object with a POST when the cache does not have it, and
changes it with server-side apply only when the digest in the
annotation `mqtt.liken.sh/applied` differs, so a pass with nothing to
change writes nothing. An object of the same name that the operator
did not create is left alone, and the `Broker` reports `NameInUse`.
The watches select only the operator's own objects, so the deletion
of that object posts no event, and the pass tries the create again
after 30 seconds while the name is in use.
The operator has `bind` on `mqtt-client` alone, so it can bind a
broker's `ServiceAccount` to that role and to no other.

The pod has two containers. `mosquitto` runs the upstream image with
its root filesystem read-only, as uid 1883 with no capabilities.
`reloader` runs the operator's own image as `mqtt-operator reload`.
It watches the projected certificate's directory with inotify, and
sends Mosquitto a SIGHUP when the kubelet renames `..data` to a
renewed certificate. At start it also sends one when the certificate
is newer than Mosquitto's process, for a renewal while the reloader
was not running. Mosquitto reads its certificate and key again on
SIGHUP, but reads its CA file only at start. So the pod template
records the names of the trusted `ClusterTrustBundle`s in the
annotation `mqtt.liken.sh/trusted-authorities`, and a change to the
set replaces the pod.

Mosquitto has no setting for the key exchange groups. The
`ConfigMap` also contains `openssl.cnf`, which the container reads
through `OPENSSL_CONF`. Its `system_default` section sets `Groups`
and `MinProtocol` for every TLS connection in the process.

### The signer

The signer decides a request from the pod, which it reads from the
API server and not from a cache, because a denial is final. It waits
while the pod has no node, and denies with `PodGone` when the pod's
UID differs or it no longer exists, `WrongNode`, `WrongServiceAccount`, `NoProjection` when
the pod projects no certificate of this signer, and `NotPermitted`
when the `SubjectAccessReview` for `use` on `signers`
`mqtt.liken.sh/client` in the pod's namespace is not allowed. Each
denial except `WrongNode` posts the `Event` `MQTTCertificateDenied`
on the pod. A write that fails is tried 8 times with a backoff from 1
second to 2 minutes, and then the request fails with
`SigningFailed` and the `Event` `MQTTCertificateFailed`.

The certificate's common name is
`system:serviceaccount:<namespace>:<name>`, which Mosquitto's
`use_identity_as_username` makes the client's username, and its URI
SAN is `spiffe://mqtt.liken.sh/ns/<namespace>/sa/<name>`. A pod gets
the DNS names of a broker's `Service` and the server usage only when
its label `mqtt.liken.sh/broker`, its `ServiceAccount`, and a managed
`Broker` in its namespace all have the same name, and the operator
created that `ServiceAccount` for the `Broker`. A pod can set any
label, and a person can create a `ServiceAccount` of the same name,
which makes the `Broker` `NameInUse`. The
`ValidatingAdmissionPolicy` of the base allows a request for the
signer only from `system:node:<spec.nodeName>`.

The CA is in the `Secret` `mqtt-client-ca` in `liken-system`. Its
rotation is the state machine of `library-operator` plan 104, with no
procedure for a compromised key: publish the new CA in a second
`ClusterTrustBundle`, wait `BUNDLE_PROPAGATION` (10 minutes), sign
from the new CA, and delete the old bundle after the longest
certificate that the old CA signed has expired. A deleted `Secret`
starts a rotation that keeps the old bundles. The signer and the CA
rotation are now in both `library-operator` and `mqtt-operator`, so
they could move into the `kubernetes/` module.

### Key types and TLS

These results are from 2026-12-04, with `eclipse-mosquitto:2.1.4-alpine`,
which links OpenSSL 3.5.9, and the configuration that the operator
renders:

- With the default `openssl.cnf`, an OpenSSL 3.5.5 client and a Go
  1.27 client negotiated TLS 1.3 with `X25519MLKEM768`. A client that
  offered only `SecP384r1MLKEM1024` negotiated it. A client that
  offered only `X25519` got a `handshake_failure` alert, and a
  client that offered only TLS 1.2 got a `protocol_version` alert.
- A client with no certificate was refused, with "peer did not return
  a certificate" in Mosquitto's log. A client with a certificate
  connected with the username `system:serviceaccount:media:player`.
- Mosquitto ran with a read-only root filesystem, as uid 1883, with
  every capability dropped.
- OpenSSL verified a chain signed with ML-DSA-87. Go's `crypto/tls`
  does not offer the ML-DSA signature algorithms, so a Go client
  could not complete a handshake with a broker whose certificate an
  ML-DSA-87 CA signed. The CA is ECDSA P-384 by default, and the
  owner can set `CA_KEY_TYPE` to `ML-DSA-87` when every client uses
  OpenSSL 3.5 or newer. Each pod's key is ECDSA P-384.

### The connection to an external `Broker`

The operator keeps one MQTT 3.1.1 connection open to each external
`Broker`, and sends a PINGREQ every 60 seconds, the keep alive it
declares in CONNECT. A read with no packet for 90 seconds closes the
connection. So the condition changes when the connection drops, and
the operator does not connect again on a timer to check. After a
failure it waits from 1 second to 5 minutes before it connects again.
It reads the credentials `Secret` and the CA's `ConfigMap` each time
it connects. The operator can read every `Secret`, and a person who
may create a `Broker` may not, so it uses a credentials `Secret` only
when the `Secret`'s label `mqtt.liken.sh/broker` names the `Broker`.
Without that label, a `Broker` could send the username and password
of any basic-auth `Secret` in its namespace to an address that its
author chose. Its TLS is Go's, with TLS 1.2 as the minimum and Go's
default groups, which offer `X25519MLKEM768` first.

### Tests

The tests run the operator against the fake API server of
`kubernetes/apiservertest`, in synctest bubbles, with fake MQTT
brokers on `net.Pipe`. They cover the objects of a managed `Broker`,
`Available`, a pass that writes nothing, the plaintext listener,
`NameInUse`, a `Broker` that becomes external, a refused group, the
rendered listener and `openssl.cnf`, each denial reason, a pod with no
node, the DNS names of a broker's pod and of a pod with only its
label, the CA's mint, publication, rotation, and recovery from a
deleted `Secret`, each `Reachable` reason with real TLS on the pipe,
a dropped connection, no reconnection while the connection is open,
the election, and the reloader against a real inotify watch. The
coverage on 2026-12-04 was 84.1%. A test fails when the
`SubjectAccessReview` is removed from the signer, when the
`ServiceAccount` check is removed from the DNS names, and when the
listener stops requiring a certificate.

A managed broker has no access rules for topics, so every client with
a certificate that can reach its `Service` can read and send every
topic. The identity in each certificate lets a later plan add them.
The operator has no metrics yet.
