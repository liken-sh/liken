---
name: troubleshoot
description: "Find out why a pod waits for its MQTT client certificate, why a managed Broker is not Available, why an external Broker is not Reachable, or what the CA did, from the conditions and Events that mqtt-operator writes, and start a rotation of the CA. Use when a pod is stuck in ContainerCreating with a podCertificate volume, when a pod has an MQTTCertificateDenied or MQTTCertificateFailed Event, when a Broker shows Available False or Reachable False, when a client cannot connect to a broker, or when the CA must be rotated or replaced."
---

This skill is the guide at https://liken.sh/mqtt/docs/guides/troubleshoot/, emitted for agents. Before the first command that reaches a cluster, run `kubectl config current-context` and confirm that it names the cluster the person means. A `liken` command that takes a deployment directory reaches that directory's cluster, whatever the context is.

# Troubleshoot

Each section starts from what you see, and says where to look and what
to change. The operator writes a condition on each `Broker`, an
`Event` on a client pod whose certificate it refuses, and an `Event` on
the CA's `Secret` for each step of a rotation. Its own log has the
detail of each try:

    kubectl -n liken-system logs deployment/mqtt-operator

## A pod waits for its certificate

A pod with a `podCertificate` volume stays in `ContainerCreating` until
the kubelet has written its certificate. When it waits, look at the
pod's `Event`s:

    kubectl -n <namespace> describe pod <pod>

When the operator refuses the certificate, it posts a `Warning`
`Event` on the pod with the reason `MQTTCertificateDenied` or
`MQTTCertificateFailed`. The message names the request, the reason of
the refusal, and the detail.

A refusal is final. The kubelet does not request the certificate
again, so the pod waits until you delete it. Correct the cause, and
then delete the pod. Its `Deployment` or other controller creates a
new pod, and the kubelet requests a new certificate for it.

The reasons of `MQTTCertificateDenied`:

* **`NotPermitted`**: the pod's `ServiceAccount` may not use the
  signer. This is the most common cause, and it means that the
  `ServiceAccount` has no `RoleBinding` to `mqtt-client`. Create one,
  as [Connect a client](https://liken.sh/mqtt/docs/guides/connect-a-client/#allow-the-serviceaccount-to-get-a-certificate)
  shows.
* **`WrongServiceAccount`**: the pod runs as another `ServiceAccount`
  than the request names.
* **`NoProjection`**: the pod has no `podCertificate` volume for the
  signer `mqtt.liken.sh/client`.
* **`PodGone`**: the pod that the request names does not exist, has
  another UID, or is being deleted.
* **`WrongNode`**: the pod runs on another node than the request
  names. The operator posts no `Event` for this reason, because the
  request came from another node, and the pod's own certificate is not
  affected.

`MQTTCertificateFailed` has the reason `SigningFailed`. The operator
tried to sign the certificate 8 times and failed each time, for
example because it could not read the pod from the API server. Its
message has the last error, and the operator's log has a line for each
try.

The API server keeps each `PodCertificateRequest` for 15 minutes after
it was created, and then deletes it. While it exists, its conditions
show the outcome:

    kubectl -n <namespace> get podcertificaterequests

When the pod has no `Event` from the operator and no request exists,
check that the operator runs and leads, and that the CA exists:

    kubectl -n liken-system get lease mqtt-operator
    kubectl get clustertrustbundles -l mqtt.liken.sh/client-ca=true

## A managed broker is not available

`kubectl get broker` shows the `Available` condition, and
`kubectl describe broker` shows its reason and message. The operator
posts an `Event` on the `Broker` each time the condition changes.

* **`DeploymentAvailable`**: the broker's pod is available.
* **`DeploymentUnavailable`**: the broker's `Deployment` has no
  available pod yet. Look at the pod with
  `kubectl -n <namespace> describe pod -l mqtt.liken.sh/broker=<broker>`.
  The broker's own pod gets a certificate from the signer too, so a
  pod that waits in `ContainerCreating` has the same causes as in
  [A pod waits for its certificate](#a-pod-waits-for-its-certificate).
* **`NameInUse`**: an object with the `Broker`'s name is in the
  namespace, and the operator did not create it. The message names the
  kind. Rename the `Broker`, or delete the object.
* **`SettingRefused`**: a value in `spec.tls` cannot go into
  Mosquitto's configuration. The message names the field and the rule.
* **`WriteRefused`**: the API server refused a write of one of the
  broker's objects. The message has the API server's answer. The
  operator tries the write again.

Mosquitto's log is in the broker's pod:

    kubectl -n <namespace> logs deployment/<broker> -c mosquitto

## An external broker is not reachable

The `Reachable` condition of an external `Broker` shows whether the
operator's connection to it is open. When the connection fails, the
operator connects again after a wait that starts at 1 second and
doubles up to 5 minutes.

* **`Connecting`**, with the status `Unknown`: the operator has not
  finished its first connection to this generation of the `Broker`.
* **`Connected`**: the connection is open. The message has the TLS
  version and the key exchange group.
* **`InvalidAddress`**: `spec.external.address` is not
  `mqtt://host:port` or `mqtts://host:port`.
* **`CredentialsUnavailable`**: the `Secret` in
  `credentialsSecretName` does not exist in the `Broker`'s namespace,
  its label `mqtt.liken.sh/broker` does not name the `Broker`, or its
  `tls.crt` and `tls.key` are not a certificate and its key.
* **`CertificateAuthorityUnavailable`**: the `ConfigMap` in
  `certificateAuthority` does not exist in the `Broker`'s namespace, or
  its key contains no PEM certificate.
* **`Unreachable`**: the operator could not open a TCP connection, the
  broker did not answer the `CONNECT` within 30 seconds, or an open
  connection closed. The message has the network error.
* **`TLSHandshakeRefused`**: the TLS handshake failed. The usual causes
  are a CA that did not sign the broker's certificate, a certificate
  without the host name of the address, and a broker that refuses the
  client certificate.
* **`ConnectionRefused`**: the broker answered the MQTT `CONNECT` with
  a refusal. The message gives the meaning of the `CONNACK` return
  code, such as a wrong username or password, or a client that the
  broker does not authorize.

The operator reads the `Secret` and the `ConfigMap` each time it
connects. So after you correct one of them, the next connection uses
it, within about 5 minutes. An edit to the `Broker`'s spec makes the
operator connect again at once.

## A client cannot connect to a managed broker

When the pod has its certificate and still cannot connect, read
Mosquitto's log, as
[A managed broker is not available](#a-managed-broker-is-not-available)
shows. The log names each client by the common name of its
certificate, `system:serviceaccount:<namespace>:<serviceaccount>`.

A client with no ML-KEM fails the TLS handshake, because the broker's
default key exchange groups are all post-quantum hybrids. Add a
classical group, such as `X25519`, to `spec.tls.keyExchangeGroups` of
the `Broker`, as
[Declare a broker](https://liken.sh/mqtt/docs/guides/declare-a-broker/#the-settings-of-a-managed-broker)
shows.

A client that has run for longer than its certificate's lifetime can
fail because it still presents the expired certificate. It must read
its files again, as
[Connect a client](https://liken.sh/mqtt/docs/guides/connect-a-client/#read-the-files-again)
says.

## The broker does not use its renewed certificate

In each broker's pod, the `reloader` container sends `SIGHUP` to
Mosquitto when the kubelet writes a renewed certificate, and Mosquitto
then reads the new certificate and key. The reloader writes a line for
each signal it sends:

    kubectl -n <namespace> logs deployment/<broker> -c reloader

A line such as `sent SIGHUP to mosquitto (pid 7) because the kubelet
wrote a renewed certificate` shows a reload. A line that starts with
`found no mosquitto process to signal` means that Mosquitto was not
running when the certificate changed.

## The CA

The operator posts an `Event` on the `Secret` `mqtt-client-ca` in
`liken-system` for each step of the CA:

    kubectl -n liken-system get events \
      --field-selector involvedObject.kind=Secret,involvedObject.name=mqtt-client-ca

* **`CAMinted`**: the operator made the first CA.
* **`CARotationStarted`**: the operator published a new CA beside the
  old one, and waits for `BUNDLE_PROPAGATION` before it signs from it.
* **`CAIssuingFromNew`**: the operator signs from the new CA. The
  message gives the time when the old CAs leave the bundles.
* **`CARetired`**: the operator removed the old CAs from the bundles,
  because each certificate they signed has expired.

The API server deletes an `Event` an hour after it was posted. The
`Secret`'s annotations `mqtt.liken.sh/ca-step`,
`mqtt.liken.sh/ca-published-at`, and `mqtt.liken.sh/ca-retire-at`
show the step of a rotation at any time.

Each managed broker's pod is replaced when a rotation starts and when
it ends, because Mosquitto reads its CA file only at start.
[Client certificates](https://liken.sh/mqtt/docs/concepts/client-certificates/#rotation-of-the-ca)
describes each step.

When the `Secret` contains a CA that the operator cannot read, the
operator signs nothing and writes a line to its log that names the
`Secret`. Correct the `Secret` or delete it.

### Start a rotation

The operator rotates the CA on its own at two thirds of
`CA_LIFETIME`. To rotate it at another time, do one of these:

* Change `CA_KEY_TYPE` in the operator's `Deployment`. The operator
  starts a rotation to a CA of the new type.
* Delete the `Secret` `mqtt-client-ca`. The operator makes a new CA,
  and keeps the old CAs in the bundles until every certificate they
  signed has expired. So a deleted `Secret` does not stop the
  certificates that the old CA signed: they stay valid until they
  expire.
