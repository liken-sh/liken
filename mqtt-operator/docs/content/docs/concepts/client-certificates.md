---
title: Client certificates
weight: 20
---

# Client certificates

Each client of a managed broker presents a certificate, and the
broker presents one too. `mqtt-operator` signs both, as the signer
`mqtt.liken.sh/client`. You do not make a key or copy a certificate
for a client. The pod asks for a certificate in a volume, and the
kubelet makes the key, requests the certificate, writes it into the
pod, and renews it before it expires.

## How a pod gets a certificate

A pod mounts a `projected` volume with a `podCertificate` source that
names the signer `mqtt.liken.sh/client`. When the kubelet starts the
pod, it makes a key and creates a `PodCertificateRequest`. The request
names the pod, its node, and its `ServiceAccount`. The operator signs
the request, and the kubelet writes the certificate and the key into
the volume. The pod's containers do not start until the volume has a
certificate.

The pod also mounts a `projected` volume with a `clusterTrustBundle`
source, which gives it the CA's certificate. A client checks the
broker's certificate against that file, and the broker checks the
client's certificate against the same CA.

[Connect a client](/docs/guides/connect-a-client/) shows both volumes.

## The identity in a certificate

A certificate names the pod's namespace and `ServiceAccount`, and
nothing else:

* the URI SAN is
  `spiffe://mqtt.liken.sh/ns/<namespace>/sa/<serviceaccount>`;
* the common name is
  `system:serviceaccount:<namespace>:<serviceaccount>`, the name that
  the Kubernetes API server gives the `ServiceAccount`'s user.

On the mutual TLS listener, Mosquitto uses the common name as the
client's username. So every pod that runs as the same `ServiceAccount`
connects with the same name.

The certificate of a broker's own pod also has the DNS names of the
broker's `Service`: `<broker>`, `<broker>.<namespace>`,
`<broker>.<namespace>.svc`, and `<broker>.<namespace>.svc.cluster.local`.
A client checks one of these names against the address it connects
to.

## Who may get a certificate

The operator signs a request only when the pod's `ServiceAccount` may
use the signer. It asks the API server with a `SubjectAccessReview`
for the verb `use` on the resource `signers`, with the name
`mqtt.liken.sh/client`, in the API group `certificates.k8s.io`, in the
pod's namespace. The `ClusterRole` `mqtt-client` of the install grants
this, so you allow a `ServiceAccount` with a `RoleBinding` to
`mqtt-client` in its namespace. A `ClusterRoleBinding` allows it too.

The operator also checks the request against the pod that the API
server serves. It denies a request when the pod is gone, when the pod
runs on another node or as another `ServiceAccount` than the request
names, or when the pod has no `podCertificate` volume for the signer.

A `PodCertificateRequest` does not record who created it. So the
install includes a `ValidatingAdmissionPolicy` that allows a request
for `mqtt.liken.sh/client` only from the kubelet of the node that the
request names. Without it, a principal that may create a
`PodCertificateRequest` could name a pod on another node and get a
certificate with that pod's identity.

One CA signs the certificates of every client and every broker in the
cluster. So a client with a certificate can connect to each managed
broker that it can reach on the network, in any namespace. A managed
broker has no access rules for topics, so each client that connects
can read and send every topic on that broker. To keep a broker's
clients apart from another namespace's pods, limit who can reach its
`Service` with a `NetworkPolicy`.

## The CA

The CA's key and certificate are in the `Secret` `mqtt-client-ca` in
`liken-system`. The operator creates the CA when it first starts, and
publishes its certificate as a `ClusterTrustBundle` named
`mqtt.liken.sh:client:<serial>`, where `<serial>` is the CA's serial
number in hexadecimal. Each bundle has the label
`mqtt.liken.sh/client-ca: "true"`, and each `clusterTrustBundle`
volume selects the bundles by that label.

The CA's key type is P-384 by default. [Install the
operator](/docs/guides/install/#the-settings) explains the setting and
why the default is not ML-DSA-87.

## Rotation of the CA

The operator replaces the CA at two thirds of its lifetime, and when
the key type in the settings differs from the key type of the CA. The
rotation has no time in which a valid certificate is not trusted:

1. The operator makes a new CA and publishes its bundle beside the old
   one. It still signs from the old CA.
2. It waits for the time in `BUNDLE_PROPAGATION`, so that the kubelets
   write the new bundle into each pod. The kubelet gives no signal when
   it has done that, so the wait is a fixed time. The wait starts when
   the operator's watch first shows the new bundle, because a kubelet
   can write only a bundle that exists.
3. It signs every new certificate from the new CA.
4. It deletes the old CA's bundle after the longest lifetime of a
   certificate, in `CERTIFICATE_LIFETIME`, plus one minute. By then
   every certificate that the old CA signed has expired.

The operator records each step in annotations on the `Secret`, so a
new operator pod continues a rotation where the old pod stopped.

Mosquitto reads its CA file only when it starts. So the operator
replaces a broker's pod each time the set of bundles changes, which is
at step 1 and at step 4 of a rotation. The clients of the broker
disconnect and connect again.

When you delete the `Secret`, the old CA's key is deleted with it, and
no CA signs until the new CA has waited for `BUNDLE_PROPAGATION`. A
broker's new pod could not get its certificate in that time. So the
operator keeps each broker's pod while no CA signs, and replaces it
when the new CA signs. The old pod's certificate stays valid until it
expires.

## A compromised CA

A rotation keeps trusting the old CA until its last certificate
expires, so it does not help when someone could have read the CA's
key. When you set the annotation `mqtt.liken.sh/compromised` on the
`Secret`, the operator makes a new CA and removes every old CA from the
bundles at once. Each pod that has a certificate of an old CA then
fails each connection until it is created again. The operator replaces
each broker's pod, and you delete each client's pod. [Replace a
compromised CA](/docs/guides/troubleshoot/#replace-a-compromised-ca)
gives the commands.

## Renewal of a certificate

The kubelet renews a pod's certificate at two thirds of its lifetime,
and writes the new files into the same volume. Mosquitto reads a new
certificate and key when it gets `SIGHUP`, and not on its own. So
each broker's pod has a second container, `reloader`, which runs a
script in the Mosquitto image's shell. The script watches the
certificate's directory with inotify and sends `SIGHUP` to Mosquitto
each time the kubelet writes a renewed certificate.

A client must also read its certificate again after the kubelet
renews it. [Connect a client](/docs/guides/connect-a-client/#read-the-files-again)
says how.
