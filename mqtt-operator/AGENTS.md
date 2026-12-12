# Working on mqtt-operator

`mqtt-operator` is a Go Kubernetes operator. `README.md` says what it
is for and describes its kinds.

## How it runs

The operator is one unprivileged `Deployment` in `liken-system`, with
leader election. The leader runs reconciliation and certificate signing
in the same process. The reconcile loop watches `Broker`s, `Bridge`s,
and the objects the operator creates for them. It applies those
objects and updates status. It also starts and stops connections to
each external broker and to each managed broker with a bridge, where
it subscribes to the bridge state that Mosquitto publishes. Both kinds
of connection report back to the reconcile loop.

The signer, `kubernetes/podcertificates`, uses the operator's watches
of the `PodCertificateRequest`s for `mqtt.liken.sh/client`, the
signer's `ClusterTrustBundle`s, and the CA's `Secret`. It signs or
denies each request and rotates the CA. If you set
`mqtt.liken.sh/compromised` on the `Secret`, it replaces the CA.
Kubernetes plan 01 describes the package.

Each managed `Broker` runs as a `StatefulSet` with one replica.
Both containers use the upstream Mosquitto image specified in
`spec.image`, or the operator's `MOSQUITTO_IMAGE` if that field is
omitted (plan 06). The `mosquitto` container copies `bridges.conf`
from the `<broker>-bridges` `Secret` to a memory volume and starts
Mosquitto with that copy. The `reloader` container runs the script
from `reloader.go` in the image's BusyBox shell. The script watches the
projected certificate and the `Secret` with BusyBox `inotifyd`. After
each change, it replaces the copy and sends Mosquitto a SIGHUP,
because Mosquitto reads its certificate and its bridges again only on
that signal. When the change would end two or more bridges, it stops
Mosquitto instead, and the kubelet starts the container again,
because Mosquitto 2.1.4 skips one of them on a SIGHUP (plan 04). The
pod shares its process namespace so the reloader can see Mosquitto.

The broker's pod template contains nothing that changes with the
operator's release, because each change to the template stops the
broker. If the broker has no volume, its clients lose all retained
messages. Use the Mosquitto image for the reloader to avoid restarting
brokers on operator upgrades.
`TestANewReleaseOfTheOperatorKeepsEachBrokersPod` fails if the pod
template depends on the operator's image. A change to the script
changes the template, so it replaces each broker's pod once. Test the
script in Docker because the Go tests start no containers. Run it in
`eclipse-mosquitto` beside Mosquitto. Use a third container to keep
the shared process namespace open, as the pod's pause container does.
Write each volume the way the kubelet does, with a rename of
`..data`, and give Mosquitto's container Docker's `--restart always`
in place of the kubelet's restart. Plan 04 describes the drill.

## Design

Every identity comes from Kubernetes. The kubelet requests a pod's
certificate, the API server checks with a `SubjectAccessReview`
whether the pod's `ServiceAccount` may `use` the signer, and an
admission policy allows a request for the signer only from the
kubelet of the node it names. So the operator never reads a pod's
token or keeps a list of clients. The signer reads the pod from the
API server before it denies a request, because a denial is final and
the kubelet does not retry it. A broker's own pod gets the DNS names
of its `Service` only when its `ServiceAccount` and its label both
name a managed `Broker`, because a pod can set any label. The signer
reads that `ServiceAccount` from the API server, because the watch can
be behind or down, and a broker's certificate with no names lasts
until its refresh.

RBAC cannot restrict a `delete` of a `ClusterTrustBundle` by label, so
a second admission policy, `mqtt-operator-trust-bundles`, lets the
operator delete only its own bundles: those of its signer with the
label `mqtt.liken.sh/client-ca`, and the bundles with no signer that
it names `mqtt.liken.sh.<namespace>.<name>` for external Brokers.

Mosquitto reads its CA file only at start. So the operator records
the names of the trusted bundles in an annotation of the pod
template, and a change to that set replaces the pod. While no CA
signs, such as after a person deleted the CA's `Secret`, the template
keeps the names it has, because a new pod could not get its
certificate. A CA rotation
publishes the new CA, waits for the kubelets to write it into each
pod, signs from it, and retires the old CA after the last certificate
it signed expires. A change to a `Bridge` does not replace the pod.
Every `Bridge` of a `Broker` is one connection in `bridges.conf`, and
each connection name contains a digest of its settings, so on SIGHUP
Mosquitto replaces only a bridge whose settings changed. A name that
leaves the file is never written again, because Mosquitto keeps the
retained state of a removed connection.

A `StatefulSet` never runs two pods of one ordinal, so the old broker
stops before the new one starts, and two Mosquittos with the same
bridges never take over each other's sessions on a remote broker. The
operator keeps that order itself when it replaces the workload: it
deletes a `Deployment` of an earlier release, or a `StatefulSet` whose
claim templates changed, with the propagation policy `Foreground`,
and creates the `StatefulSet` only after the watch reports the old
object gone. A `Broker` with `spec.storage` gets a claim template,
and Mosquitto saves its retained messages to the claim with
`persistence true`. Mosquitto saves no `$SYS` topic, so the retained
state of a bridge after a restart is always from the running bridge.
Plans 00 to 07 give the reasons for each choice.

## Finding things

- `managed.go` writes the objects of a managed `Broker`, and
  `apply.go` creates or updates each one with server-side apply.
  `stopPreviousPod` in `pass.go` deletes the old workload before the
  `StatefulSet` is written.
- `signer.go` configures `kubernetes/podcertificates` with this
  signer's names, and decides who may get a certificate and which
  DNS names it has. `identity.go` signs the operator's own
  certificate in memory.
- `external.go` keeps the connection to each external `Broker`, and
  `mqttwire.go` encodes the few MQTT packets it sends.
- `bridges.go` decides each `Bridge` and writes its status,
  `bridgeconfig.go` writes its connection for Mosquitto, and
  `bridgestate.go` reads its state from the local broker.
  `cawatch.go` watches the CA `ConfigMap`s that external `Broker`s
  name, and `trustbundle.go` publishes those CAs and writes
  `status.trustBundle`.
- `fakeapi_test.go` is the fake API server, and `world_test.go` runs
  the operator against it with fake MQTT brokers on `net.Pipe`.
