# Working on mqtt-operator

`mqtt-operator` is a Go Kubernetes operator. `README.md` says what it
is for and describes its kind.

## How it runs

The operator is one unprivileged `Deployment` in `liken-system`, with
leader election. The copy that holds the Lease runs two loops in one
process. The pass loop watches every `Broker` and the objects it
creates for them, writes those objects, and writes each `Broker`'s
status. It also starts and stops one connection for each external
`Broker`, and each connection reports its state back to the pass. The
authority loop is the signer. It watches the `PodCertificateRequest`s
for `mqtt.liken.sh/client`, the signer's `ClusterTrustBundle`s, and
the CA's `Secret`. It signs or denies each request, and rotates the
CA.

Each managed `Broker` runs as a pod with two containers. `mosquitto`
runs the upstream Mosquitto image. `reloader` runs the operator's own
image as `mqtt-operator reload`. It watches the projected certificate
with inotify, and sends Mosquitto a SIGHUP after each renewal,
because Mosquitto reads its certificate again only on that signal.
The pod shares its process namespace so the reloader can see
Mosquitto.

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
name a managed `Broker`, because a pod can set any label.

Mosquitto reads its CA file only at start. So the operator records
the names of the trusted bundles in an annotation of the pod
template, and a change to that set replaces the pod. A CA rotation
publishes the new CA, waits for the kubelets to write it into each
pod, signs from it, and retires the old CA after the last certificate
it signed expires. Plans 00 and 01 give the reasons for each choice.

## Finding things

- `managed.go` writes the objects of a managed `Broker`, and
  `apply.go` creates or updates each one with server-side apply.
- `signer.go` decides each request and signs it, and `authority.go`
  is the loop that runs it. `ca.go` is the CA and its rotation.
- `external.go` keeps the connection to each external `Broker`, and
  `mqttwire.go` encodes the few MQTT packets it sends.
- `fakeapi_test.go` is the fake API server, and `world_test.go` runs
  the operator against it with fake MQTT brokers on `net.Pipe`.
