---
title: mqtt-operator
---

# `mqtt-operator`

`mqtt-operator` lets you run MQTT brokers on a Kubernetes cluster and
connect your pods to them with mutual TLS. You declare a broker as a
`Broker`, and the operator runs Mosquitto for it in the `Broker`'s
namespace. Each client pod gets a certificate from the kubelet, which
the operator signs, so you write no certificate and no password for a
client by hand.

Some things you can build with it:

* A private broker for one domain of a cluster, such as the button
  presses and play reports of a home theater, that only the pods you
  name can connect to.
* A client in any namespace, such as Home Assistant, that connects
  with a certificate that names its namespace and `ServiceAccount`.
* A `Broker` for a broker that you already run outside the operator.
  The operator connects to it and reports whether it is reachable, and
  you can move it under the operator later with one edit.
* A bridge that copies the status of your Players to the broker that
  Home Assistant reads, and Home Assistant's commands back.

Start here:

* [Install](/docs/guides/install/) the operator.
* [Declare a broker](/docs/guides/declare-a-broker/), managed or
  external.
* [Connect a client](/docs/guides/connect-a-client/) to a broker.
* [Bridge two brokers](/docs/guides/bridge-two-brokers/).
* [Troubleshoot](/docs/guides/troubleshoot/) a broker, a bridge, or a
  client's certificate.
* Reference: every field of a [`Broker`](/docs/reference/brokers/) and
  of a [`Bridge`](/docs/reference/bridges/).

The operator signs certificates through the Kubernetes
`PodCertificateRequest` API, and publishes its CA as a
`ClusterTrustBundle`.
The kubelet requests, writes, and renews each pod's certificate.
[The `Broker`](/docs/concepts/the-broker/) and
[Client certificates](/docs/concepts/client-certificates/) explain how
the parts work together.

* [The source](https://github.com/liken-sh/liken/tree/main/mqtt-operator)
* [The `liken` manual](https://liken.sh/docs/)
