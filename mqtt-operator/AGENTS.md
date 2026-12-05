# Working on mqtt-operator

`mqtt-operator` is a Go Kubernetes operator. `README.md` says what it
is for and describes its kinds.

## How it runs

The operator is one unprivileged `Deployment` in `liken-system`, with
leader election. The copy that holds the Lease runs two loops in one
process. The pass loop watches every `Broker` and `Bridge` and the
objects it creates for them, writes those objects, and writes the
status of each. It also starts and stops one connection for each
external `Broker`, and one connection for each managed `Broker` that
runs a bridge, which subscribes to the state that Mosquitto publishes
for each bridge. Each connection reports back to the pass. The
authority loop is the signer. It watches the `PodCertificateRequest`s
for `mqtt.liken.sh/client`, the signer's `ClusterTrustBundle`s, and
the CA's `Secret`. It signs or denies each request, and rotates the
CA.

Each managed `Broker` runs as a pod with two containers, and both run
the upstream Mosquitto image. `mosquitto` runs Mosquitto. `reloader`
runs a script in the image's BusyBox shell, from `reloader.go`. The
script watches the projected certificate and the `Secret`
`<broker>-bridges` with BusyBox `inotifyd`, and sends Mosquitto a
SIGHUP after each change, because Mosquitto reads its certificate and
its bridges again only on that signal. The pod shares its process
namespace so the reloader can see Mosquitto.

The broker's pod template contains nothing that changes with the
operator's release, because each change to the template stops the
broker and its clients lose every retained message. So the reloader
does not run the operator's image, and
`TestANewReleaseOfTheOperatorKeepsEachBrokersPod` fails when the
template depends on the operator's image. A change to the script
changes the template, so it replaces each broker's pod once. Docker
tests the script, because the Go tests start no container: run it
in `eclipse-mosquitto` beside Mosquitto, in one process namespace,
and write each volume the way the kubelet does, with a rename of
`..data`.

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

Mosquitto reads its CA file only at start. So the operator records
the names of the trusted bundles in an annotation of the pod
template, and a change to that set replaces the pod. A CA rotation
publishes the new CA, waits for the kubelets to write it into each
pod, signs from it, and retires the old CA after the last certificate
it signed expires. A change to a `Bridge` does not replace the pod.
Each bridge's connection name ends with a digest of its settings, so
on SIGHUP Mosquitto replaces only a bridge whose settings changed.
Plans 00, 01, and 02 give the reasons for each choice.

## Finding things

- `managed.go` writes the objects of a managed `Broker`, and
  `apply.go` creates or updates each one with server-side apply.
- `signer.go` decides each request and signs it, and `authority.go`
  is the loop that runs it. `ca.go` is the CA and its rotation.
- `external.go` keeps the connection to each external `Broker`, and
  `mqttwire.go` encodes the few MQTT packets it sends.
- `bridges.go` decides each `Bridge` and writes its status,
  `bridgeconfig.go` writes its file for Mosquitto, and
  `bridgestate.go` reads its state from the local broker.
  `cawatch.go` watches the CA `ConfigMap`s that external `Broker`s
  name, and `trustbundle.go` publishes those CAs and writes
  `status.trustBundle`.
- `fakeapi_test.go` is the fake API server, and `world_test.go` runs
  the operator against it with fake MQTT brokers on `net.Pipe`.
