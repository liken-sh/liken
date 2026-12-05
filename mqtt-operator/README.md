# mqtt-operator

`mqtt-operator` lets you run MQTT brokers in a Kubernetes cluster
and connect pods to them with a certificate in place of a password.
You declare a `Broker` in a namespace, and the operator runs
Mosquitto for it. A pod that needs the broker mounts a certificate
that the kubelet requests and the operator signs, and connects over
mutual TLS with TLS 1.3 and a post-quantum hybrid key exchange.

The certificate comes from Kubernetes' own pod certificates. The
kubelet sends a `PodCertificateRequest` for each pod that projects a
`podCertificate` volume with the signer `mqtt.liken.sh/client`. The
operator signs the request when a `SubjectAccessReview` shows that the
pod's `ServiceAccount` may use that signer, and the certificate names
the `ServiceAccount`. The CA's certificate is published in a
`ClusterTrustBundle`, which a pod mounts with a `clusterTrustBundle`
projection. So no `Secret` with a password or a key is copied into a
client's namespace. A `Broker` can also describe a broker that the
operator does not run, such as one that Home Assistant already uses.
The operator then keeps a connection open to it and reports whether
it is reachable.

The operator depends on no other component, and on nothing that only
`liken` provides. It needs Kubernetes 1.37 or newer, where pod
certificates and `ClusterTrustBundle`s are generally available.

## The kinds

- A `Broker` is one MQTT broker in a namespace. With no
  `spec.external`, the operator runs it as a Mosquitto `StatefulSet`
  and `Service` named after the `Broker`, with an optional volume for
  its retained messages, and the condition
  `Available` says whether its pod is available. With
  `spec.external`, it names a broker outside the operator's control,
  and the condition `Reachable` says whether the operator's
  connection to it is open. Clients read the address of either kind
  from `status.address`.
- A `Bridge` copies the topics that it names between a managed
  `Broker` and a second `Broker`, managed or external, through
  Mosquitto's own bridge in the managed broker's pod. The condition
  `Connected` says whether Mosquitto reports the bridge's connection
  open.

## A broker

```yaml
apiVersion: mqtt.liken.sh/v1alpha1
kind: Broker
metadata:
  name: bus
  namespace: media
spec: {}
```

The manual is at [liken.sh/mqtt](https://liken.sh/mqtt/), and
[`plans/00-design.md`](plans/00-design.md) is the design.

MIT. See [LICENSE](LICENSE).
