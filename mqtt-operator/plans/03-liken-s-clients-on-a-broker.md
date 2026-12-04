# 03, `liken`'s clients on a `Broker`

Proposed on 2026-12-04. The part in `mqtt-operator` is built:
`status.trustBundle` of a `Broker`, and the `ClusterTrustBundle` of an
external `Broker`'s CA. The `library-operator` client is built on
2026-12-04, with the Go types of the `Broker` in `mqtt-operator`'s
`mqtt` package. The clients of `media-operator` and of the
`media-screen` crate are not built. The drill on the `lab` fleet has
not run.

[Plan 01](completed/01-brokers-and-client-certificates.md) builds the
`Broker` kind and its client certificates, and
[plan 02](completed/02-bridges.md) builds the `Bridge` kind. This plan connects
the MQTT clients of `media-operator`, `library-operator`, and the
`media-screen` crate to a `Broker`, with mutual TLS when the `Broker`
asks for it. It is the bus item of part 1 of root plan 96.

## The problem

`media-operator/deploy/bus.yaml` runs one Mosquitto `Deployment` and
`Service` named `bus` in `liken-system`. It listens on port 1883 in
plaintext, with `allow_anonymous true`. Each operator's `Deployment`
names it in an environment variable, `MEDIA_BUS_ADDRESS` or
`LIBRARY_BUS_ADDRESS`, as `bus.liken-system.svc:1883`, and the
operator copies that value into each pod that it creates. Each client
dials it over TCP and sends no name, no password, and no certificate.
So any pod in the cluster can read and send button presses, plays,
and progress.

The clients are:

- `media-operator`'s Go client in `bus.go` and `mqtt.go`, used by the
  operator, a `Remote`'s pod, and the `command` sidecar of a `Play`'s
  pod.
- `library-operator`'s Go client in `bus.go` and `bussession.go`, used
  by the operator, the catalog's `reporter`, the progress pod, the
  Jellyfin pod, and the `Job`s that close a library, fill in facts,
  fit and place titles, and fill in Jellyfin's history.
- The `media-screen` crate's `rumqttc` client, used by the idle screen
  of `media-operator` and the media browser of `library-operator`.
  `rumqttc` is built without TLS.

Every client pod runs in the namespace of the object that it serves,
as that namespace's `default` `ServiceAccount`, with no token.

## How a client finds its broker

Each operator has a setting that names one `Broker` as
`<namespace>/<name>`: `MEDIA_BROKER` for `media-operator` and
`LIBRARY_BROKER` for `library-operator`. These replace
`MEDIA_BUS_ADDRESS` and `LIBRARY_BUS_ADDRESS` in the operators'
`Deployment`s. Each base sets `liken-system/bus`, and
`media-operator`'s base declares that `Broker` in place of `bus.yaml`.
Both operators must name the same `Broker`, because
`library-operator`'s progress pod and the media browser read
`media-operator`'s topics.

The operator watches that one `Broker` with an informer that selects
its name, and reads two fields of its status:

- **`status.address`**, the URL from plan 01: `mqtts://` for a managed
  `Broker` and for an external one with TLS, and `mqtt://` for an
  external one in plaintext. A managed `Broker`'s `plaintextAddress` is
  for devices, and no `liken` client uses it.
- **`status.trustBundle`**, a new field that this plan adds to the
  `Broker`. It has the fields of a `clusterTrustBundle` projection
  that select the CA of the broker's certificate: `signerName` and
  `labelSelector` for a managed `Broker`, and `name` for an external
  one. A client operator copies it into its pods' projection.
  `mqtt-operator` publishes the CA of each external `Broker` that
  names `certificateAuthority` in a `ClusterTrustBundle` with no
  signer, named `mqtt.liken.sh.<namespace>.<name>`, because a pod can
  mount a `ConfigMap` only from its own namespace. An external
  `mqtts://` `Broker` with no `certificateAuthority` has no
  `trustBundle`, and its clients check its certificate against the
  roots of their own image. An external `Broker` that names a CA has
  no `status.address` until its bundle has the CA, so its clients wait
  as the next section describes, and never fall back to the roots of
  their image. Its condition `CertificateAuthorityPublished` gives the
  reason: `Publishing`, `CertificateAuthorityUnavailable`,
  `NameTooLong`, `NameInUse`, or `WriteRefused`.

This is the most native contract that we found. The address is a
field of the object that a person declares, the trust is a projection
that the kubelet writes, and the certificate is a `podCertificate`
that the kubelet requests. No `liken` client reads a `Secret`, and no
CA is copied into a client's namespace.

### What a client pod gets

For an `mqtts://` address, each pod that connects gets:

- the environment variable `MEDIA_BUS_ADDRESS` or `LIBRARY_BUS_ADDRESS`,
  set to the URL. The variables keep their names, and their value is
  now a URL. A client refuses a value that is not an `mqtt://` or
  `mqtts://` URL.
- a `projected` volume at `/var/run/mqtt/certificate` with a
  `podCertificate` source for `mqtt.liken.sh/client`, key type
  `ECDSAP384`, `certificateChainPath: tls.crt`, and `keyPath: tls.key`.
- a `projected` volume at `/var/run/mqtt/trust` with a
  `clusterTrustBundle` source from `status.trustBundle`, at the path
  `ca.crt`.
- `serviceAccountName`: `media-client` for `media-operator`'s pods and
  `library-client` for `library-operator`'s pods.
  `automountServiceAccountToken` stays `false`, because a pod
  certificate does not need a token.

For an `mqtt://` address, a pod gets only the environment variable.
A `liken` client sends no username or password. A broker that needs
one is reached through a `Bridge` from a managed `Broker`, as plan 02
describes.

The paths are fixed, so each client reads its certificate, key, and CA
from the same files, and the manual's guide for another idle-screen
controller can name them.

### The `ServiceAccount` and its binding

Before an operator creates a client pod in a namespace, it creates the
`ServiceAccount` `media-client` or `library-client` there, and a
`RoleBinding` of the same name to the `ClusterRole` `mqtt-client`. The
operator's `ClusterRole` grants `create` on `serviceaccounts` and
`rolebindings`, and `bind` on the `ClusterRole` `mqtt-client` alone.
The certificate then names the component, as in
`system:serviceaccount:den:media-client`, so a broker's access rules
can tell the components apart later. An object of the same name that
the operator did not create is left alone, and the condition that
reports the pod gives the reason `NameInUse`, as for a managed
`Broker` in plan 01.

Each operator's own `Deployment` mounts the same certificate volume,
and its base has a `RoleBinding` in `liken-system` that binds its
`ServiceAccount` to `mqtt-client`. The operator reads the CA from the
`ClusterTrustBundle`s that `status.trustBundle` selects, through the
API server, because it has a token and a `ClusterRole` already, and a
static projection in its `Deployment` could not follow a change to an
external `Broker`'s CA.

### While the `Broker` has no address

When the named `Broker` does not exist, or its status has no address,
the operator's own client does not dial. The operator creates no new
client pod, and each object whose pod waits gives the reason
`BrokerUnavailable` in the condition that already reports its pod,
with an `Event` for the transition. Pods that already run keep
running.

### When the address or the trust changes

A change of `status.address` or `status.trustBundle` arrives on the
informer. The operator's own client closes its connection and dials
the new address. The operator computes each pod again, and its
existing path for a changed pod replaces the long-lived ones: a
`Remote`'s pod, a Player's idle pod, the catalog, progress, Jellyfin,
and screen pods. A `Play`'s pod and a `Job`'s pod keep their values
until they end, because a replacement would stop the film or the work.

An address changes when the owner edits the `Broker`: an external
address, or an external `Broker` that becomes managed, and when the
operator names another `Broker`. So a replacement is rare.

## The clients

Each client parses the URL. For `mqtts://`, it connects with TLS, with
the host of the URL as the server name. It reads the certificate and
key at each handshake and the CA file at each connection, because the
kubelet renews the certificate and the CA rotates while the client
runs. It accepts TLS 1.2 and 1.3, because an external broker can have
an older TLS, and a managed broker refuses less than its own
`spec.tls.minimumVersion`.

- **Go**, in `media-operator` and `library-operator`: `crypto/tls`,
  which offers `X25519MLKEM768` first. The tests use real TLS on
  `net.Pipe`, as `mqtt-operator`'s tests of an external `Broker` do.
- **Rust**, in `media-screen`: `rumqttc` with its
  `use-rustls-no-provider` feature, and a `rustls` `ClientConfig` with
  the `aws-lc-rs` provider and `prefer-post-quantum`, at the version
  that the media display pins. A certificate resolver reads the
  certificate files again when they change, and a verifier reads the
  CA file again at each connection, because `rumqttc` keeps one TLS
  configuration across reconnections. `MEDIA_BUS_ADDRESS` becomes a
  URL in `Wiring`.

A Player's `status.idle.bus` gets a field `broker`, with the namespace
and name of the `Broker`, so another idle-screen controller can read
its address and trust. `library-operator`'s screen pod uses its own
`LIBRARY_BROKER`, which names the same `Broker`.

## Alternatives set aside

- **An address in a `ConfigMap` in each client namespace**, mounted
  as a file, would follow a change without a pod replacement. Each
  client would then watch a file for a value that changes only when a
  person edits a `Broker`, and each operator would copy a `ConfigMap`
  into each namespace.
- **An `ExternalName` `Service` in each namespace** cannot carry the
  scheme or the trust, and the broker's certificate does not have its
  name.
- **A `ServiceAccount` for each role**, such as one for a `Remote`'s
  pod and one for a `Play`'s pod, gives finer identities for access
  rules. No access rules exist yet, so one `ServiceAccount` for each
  component is enough, and a later plan can split it.
- **Credentials for an external broker in each client pod** would copy
  a password into each namespace that has a client. A `Bridge` keeps
  the password in the managed `Broker`'s namespace.

## How the work will be proved

Each component's tests run in synctest bubbles against
`kubernetes/apiservertest`. They cover: the volumes, the
`ServiceAccount`, and the environment of each client pod for an
`mqtts://` and an `mqtt://` address; the reason `BrokerUnavailable`;
the replacement of a long-lived pod and not of a `Play`'s pod after an
address change; and a TLS connection with a renewed certificate. The
`media-screen` tests connect with `rustls` to a broker in the test's
process. On the `lab` fleet, a drill installs `mqtt-operator`,
`media-operator`, and `library-operator`, plays a film with a remote,
and checks with `openssl s_client -groups X25519MLKEM768` that the
broker negotiates the hybrid group.

## The manual

- `mqtt-operator`: `status.trustBundle` in the reference of `Broker`,
  and the guide to connect a client.
- `media-operator`: the install guide requires `mqtt-operator`, the
  reference of the bus says that an outside program connects with a
  certificate or through a `Bridge`, and the guide for another
  idle-screen controller shows the URL, the `broker` field, and the
  fixed paths.
- `library-operator`: the install guide and the reference of the bus.
