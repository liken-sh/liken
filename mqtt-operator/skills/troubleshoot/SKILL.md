---
name: troubleshoot
description: "Find out why a pod waits for its MQTT client certificate, why a managed Broker is not Available, why an external Broker is not Reachable or has no address, why a Bridge is not Connected, or what the CA did, from the conditions and Events that mqtt-operator writes, start a rotation of the CA, and replace a compromised CA. Use when a pod is stuck in ContainerCreating with a podCertificate volume, when a pod has an MQTTCertificateDenied or MQTTCertificateFailed Event, when a Broker shows Available False, Reachable False, or CertificateAuthorityPublished False, when a Bridge shows Connected False or Unknown or copies no messages, when a client cannot connect to a broker, when the CA must be rotated or replaced, or when its key is compromised or the CA's Secret has a CACompromiseRestartPods Event."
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

The kubelet posts its own `Warning` `Event` on the pod too, with the
reason `Denied` or `Failed`. Its message starts with the reason of the
refusal, followed by `%!(EXTRA string=` and the kubelet's text, as in
`NotPermitted%!(EXTRA string=PodCertificateRequest media/... was
denied, ...)`. The kubelet passes the reason to a format function as
the format, in `pkg/kubelet/podcertificate/podcertificatemanager.go`
of Kubernetes, so the text is garbled. The operator's `Event` has the
same reason and detail.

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

* **`StatefulSetAvailable`**: the broker's pod is available.
* **`StatefulSetUnavailable`**: the broker's `StatefulSet` has no
  available pod yet. Look at the pod with
  `kubectl -n <namespace> describe pod <broker>-0`.
  The broker's own pod gets a certificate from the signer too, so a
  pod that waits in `ContainerCreating` has the same causes as in
  [A pod waits for its certificate](#a-pod-waits-for-its-certificate).
  When the `reloader` container restarts again and again, read its
  log with `--previous`. An image in `spec.image` or
  `MOSQUITTO_IMAGE` without BusyBox's `inotifyd` stops the reloader
  at each start, with the line `inotifyd did not watch`. Use an `-alpine` tag of
  `eclipse-mosquitto`. A pod of a `Broker` with `spec.storage` that
  stays `Pending` waits for its claim:
  `kubectl -n <namespace> describe pvc data-<broker>-0` says why. The
  usual cause is a cluster with no default `StorageClass` and a
  `Broker` with no `storageClassName`.
* **`PreviousPodStopping`**: the operator deleted the object of the
  broker's old pod, and creates the `StatefulSet` when that pod has
  stopped, so that two brokers never run at once. The message names
  the object. It is the `Deployment` of an earlier release of the
  operator, once after the upgrade, or the `StatefulSet` after you
  added or removed `spec.storage`. A pod that does not stop, such as a
  pod on a node that is down, holds the `Broker` in this reason, as
  [A broker whose node is down](#a-broker-whose-node-is-down) says.
* **`NameInUse`**: an object with the `Broker`'s name is in the
  namespace, and the operator did not create it. The message names the
  kind, and the `Broker` has no `status.address` until the object is
  gone. Rename the `Broker`, or delete the object.
* **`SettingRefused`**: a value in `spec.tls` or `spec.storage` cannot
  go into the broker's configuration. The message names the field and
  the rule.
* **`WriteRefused`**: the API server refused a write of one of the
  broker's objects. The message has the API server's answer. The
  operator tries the write again.

Mosquitto's log is in the broker's pod:

    kubectl -n <namespace> logs statefulset/<broker> -c mosquitto

## A broker whose node is down

When the node of a broker's pod stops answering, the pod stays on that
node, and after about 5 minutes Kubernetes marks it for deletion. The
pod is gone from the API server only when the node's kubelet confirms
that it stopped, so a node that is off or cut off from the network
keeps it. The `StatefulSet` does not start a new pod until the old one
is gone, so the broker stays down. This keeps two brokers from running
at once when the node is only cut off from the network and its broker
still runs.

When you know that the node is off, or that its broker no longer runs,
delete the pod with no wait, and the `StatefulSet` starts a new one on
another node:

    kubectl -n <namespace> delete pod <broker>-0 --force --grace-period=0

When the node is off for good, you can instead add the taint
`node.kubernetes.io/out-of-service` with the effect `NoExecute` to it,
and Kubernetes deletes its pods:

    kubectl taint nodes <node> node.kubernetes.io/out-of-service=nodeshutdown:NoExecute

Kubernetes acts on the taint only with that effect. A `Broker` with `spec.storage` starts on another node only when
its volume can be attached there. A volume on the node's own disk
cannot, and the broker waits for the node.

## An external broker is not reachable

The `Reachable` condition of an external `Broker` shows whether the
operator's connection to it is open. When the connection fails, the
operator connects again after a wait that starts at 1 second and
doubles up to 5 minutes while the broker refuses it. A connection that
stayed open for a second starts the wait from 1 second again.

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
  connection closed. The message has the network error. A message
  that ends in `i/o timeout` after `dial tcp` means that nothing
  answered the TCP connect within 5 seconds: the address is wrong, a
  firewall drops the packets, or the broker's machine is down.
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

## An external broker has no address

An external `Broker` that names a CA in `certificateAuthority` has no
`status.address` until the operator has published the CA in the
`ClusterTrustBundle` `mqtt.liken.sh.<namespace>.<name>`. Its clients
wait until then. The `CertificateAuthorityPublished` condition says
why, and the operator posts an `Event` each time the condition
changes:

* **`Published`**: the bundle has the CA, and the `Broker` has its
  address.
* **`Publishing`**, with the status `Unknown`: the operator has not
  read the `ConfigMap` yet.
* **`CertificateAuthorityUnavailable`**: the `ConfigMap` does not exist
  in the `Broker`'s namespace, or its key contains no PEM certificate.
  A bundle that the operator published earlier stays, with its last
  CA, and the condition stays `Published` while it does.
* **`NotACertificateAuthority`**: a certificate in the `ConfigMap` is
  not a CA, and the API server accepts only CAs in a
  `ClusterTrustBundle`. The message gives the certificate's subject.
  The usual cause is a broker's self-signed certificate. Put the CA
  that signed the broker's certificate in the `ConfigMap`. The
  operator writes no bundle. A CA that is in the `ConfigMap` twice is
  not a fault, and the bundle has it once.
* **`NameTooLong`**: the bundle's name is longer than the 253
  characters that the API server accepts. Rename the `Broker` or its
  namespace.
* **`NameInUse`**: a `ClusterTrustBundle` of that name exists, and the
  operator did not create it. Delete it, or rename the `Broker`. The
  operator tries again after a wait.
* **`WriteRefused`**: the API server refused the write of the bundle.
  The message has the API server's answer.

## A bridge is not connected

`kubectl get bridge` shows the `Connected` condition, and
`kubectl describe bridge` shows its reason and message. The operator
posts an `Event` on the `Bridge` each time the condition changes.

The operator reads the state of each bridge from Mosquitto in the
local broker's pod. Mosquitto publishes `0` when an attempt to connect
starts, `1` when the connection opens, and `0` when it closes. The
operator keeps a connection to each managed `Broker` that runs a
bridge, to receive these messages. The `Bridge`'s `status.connection`
is the name of the bridge's connection in Mosquitto, and the state is
on the topic `$SYS/broker/bridges/<connection>/state`. Each change to
the bridge's settings gives it a new name.

* **`Connected`**: Mosquitto reports the bridge's connection open.
* **`Connecting`**, with the status `Unknown`: Mosquitto has not
  reported the connection open since the bridge's current settings
  were written. A new or changed bridge waits for Mosquitto's
  reconnection backoff before it connects, so this lasts some seconds.
  When it lasts longer, each attempt fails, and Mosquitto's log has
  the error of each one.
* **`Disconnected`**: Mosquitto reports the connection closed after
  it was open. Mosquitto does not publish the reason, so read its log,
  as below. A remote broker can stop answering and leave the
  connection open, such as when its node loses power. The bridge sends
  it a `PINGREQ` after 20 seconds with no packet, and closes the
  connection when no answer comes in 20 more seconds. So the condition
  changes 20 to 40 seconds after the remote broker's last packet.
* **`StateUnavailable`**, with the status `Unknown`: the operator's
  own connection to the local broker is closed, so it cannot read the
  state. The message has the error. The bridge can still copy
  messages. Check that the local `Broker` is `Available`. The operator
  tries again after a wait that grows to 5 minutes while the broker
  refuses it, and at once when the local `Broker`'s `StatefulSet` has
  an available pod again. When the broker's pod is replaced, a dial
  can go to the old pod's address before kube-proxy removes it, and
  nothing answers. The operator gives up on that dial after 5 seconds
  and dials again, then completes the TLS handshake and reads the
  state, so `StateUnavailable` can last several seconds after the new
  pod is available.
* **`LocalNotManaged`**: `spec.local.brokerName` names a `Broker`
  that does not exist or that is external.
* **`RemoteUnavailable`**: the remote `Broker` does not exist, or it has
  no address.
* **`RemoteNotAllowed`**: the remote `Broker` is external and is in
  another namespace than the `Bridge`. Declare the external `Broker`
  in the `Bridge`'s namespace.
* **`RemoteIsLocal`**: the remote `Broker` is the local `Broker`, or an
  external `Broker` at the local `Broker`'s address. Mosquitto would
  copy each message back to the broker that it came from, without end.
* **`Loop`**: another `Bridge` between the same two managed `Broker`s
  copies the other way, and a topic of each one overlaps, so the two
  would copy each message back and forth without end. The message
  names the other `Bridge` and the topics. The operator keeps the
  `Bridge` that was created first. Change the topics of either one so
  that no topic is copied both ways.
* **`CredentialsUnavailable`**: the remote `Broker`'s credentials
  `Secret` does not exist, its label `mqtt.liken.sh/broker` does not
  name the remote `Broker`, or its `username` or `password` has a line
  break or a space at either end.
* **`CertificateAuthorityUnavailable`**: the remote `Broker`'s CA
  `ConfigMap` or its key does not exist, or the key contains no PEM
  certificate.
* **`SettingRefused`**: a value of the `Bridge` cannot go into
  Mosquitto's configuration, a topic that copies `In` or `Both` has
  a local topic under `$SYS`, or the `Bridge`'s name has more than 246
  characters. The resource definition refuses each of these, so this
  reason shows only for an object that was written past its
  validation. The message names the field.

For each reason from `LocalNotManaged` to `SettingRefused`, the
operator removes the bridge from Mosquitto's configuration until you
correct the cause.

Mosquitto's log in the local broker's pod has a line for each
connection that the bridge tries, and the error of each one that
fails:

    kubectl -n <namespace> logs statefulset/<local broker> -c mosquitto

A bridge to an external `mqtts://` broker uses the TLS settings of
the local `Broker`, because Mosquitto's OpenSSL reads one
`openssl.cnf` for every TLS connection in the pod. When the remote
broker's OpenSSL has no ML-KEM, the handshake fails, and the log shows
a TLS error. Add a classical group, such as `X25519`, to
`spec.tls.keyExchangeGroups` of the local `Broker`, as
[Declare a broker](https://liken.sh/mqtt/docs/guides/declare-a-broker/#the-settings-of-a-managed-broker)
shows. The local broker's listener then accepts that group too.

When a remote broker refuses the bridge's login, the log shows the
refusal. Check the credentials `Secret`, and check that the remote
broker's access rules allow the client identifier in the `Bridge`'s
`status.clientID`.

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

## The broker does not use its renewed certificate or its new bridges

In each broker's pod, the `reloader` container sends `SIGHUP` to
Mosquitto when the kubelet writes a renewed certificate or a changed
`Secret` of bridges, and Mosquitto then reads the new certificate, the
new key, and the changed bridges. The reloader writes a line for each
signal it sends:

    kubectl -n <namespace> logs statefulset/<broker> -c reloader

A line such as `sent SIGHUP to mosquitto (pid 7) because the kubelet
wrote a new version of /mosquitto/certificate` shows a reload. The
directory `/mosquitto/bridges` contains the `Secret`, and Mosquitto
reads a copy of its `bridges.conf` in `/mosquitto/loaded`, which the
reloader replaces before each `SIGHUP`. The reloader also sends one
`SIGHUP` each time its container starts, because the kubelet can
write a file while no reloader watches. A line that starts with
`found no mosquitto process within 5 seconds` means that Mosquitto
was not running when the files changed, and Mosquitto reads the new
files when the kubelet starts it. A line that starts with
`inotifyd stopped watching` means that the reloader exited, and the
kubelet starts its container again. The line `stopped watching
/mosquitto/certificate and /mosquitto/bridges, because the container
received SIGTERM` shows that the kubelet stopped the container, such
as when the pod is deleted. The reloader then exits 0, as Mosquitto
does, so a deleted broker's pod does not end in the phase `Failed`.

A line such as `stopped mosquitto (pid 7), and the kubelet starts it
again, because the kubelet wrote a new version of /mosquitto/bridges,
and a SIGHUP would end 2 bridges` shows a restart in place of a
reload, and the `RESTARTS` column of the broker's pod counts it.
[Change a bridge](https://liken.sh/mqtt/docs/guides/bridge-two-brokers/#change-a-bridge)
says which changes restart Mosquitto. The reloader also stops
Mosquitto when Mosquitto does not handle `SIGHUP` within 5 seconds of
a change, and its line says so.

When Mosquitto stops again less than 10 minutes after the kubelet
started it, the kubelet waits before it starts Mosquitto, from 10
seconds up to 5 minutes. The broker's pod then shows
`CrashLoopBackOff`, and `kubectl describe pod` shows `BackOff`
`Event`s. The broker has no clients until the wait ends.

A broker's pod that started with a `Secret` of bridges from an
earlier release of the operator has no `bridges.conf` at first.
Mosquitto's container then writes `found no
/mosquitto/bridges/bridges.conf, so Mosquitto starts with no bridge`,
and the reloader loads the bridges when the kubelet writes the
operator's new `Secret`.

## The CA

The operator posts an `Event` on the `Secret` `mqtt-client-ca` in
`liken-system` for each step of the CA:

    kubectl -n liken-system get events \
      --field-selector involvedObject.kind=Secret,involvedObject.name=mqtt-client-ca

* **`CAMinted`**: the operator made the first CA.
* **`CARotationStarted`**: the operator published a new CA beside the
  old one. It waits for `BUNDLE_PROPAGATION` before it signs from the
  new CA, and the wait starts when the operator's watch first shows
  the new CA's `ClusterTrustBundle`.
* **`CAIssuingFromNew`**: the operator signs from the new CA. The
  message gives the time when the old CAs leave the bundles.
* **`CARetired`**: the operator removed the old CAs from the bundles,
  because each certificate they signed has expired.
* **`CACompromiseHandled`**: a `Warning`. The operator replaced every
  CA after you marked the CA compromised, as
  [Replace a compromised CA](#replace-a-compromised-ca) describes.
* **`CACompromiseRestartPods`**: a `Warning`. The message gives the
  time when the operator replaced the CA. Each pod that projects the
  signer and was created before that time still has a certificate of
  the compromised CA, and you delete each one.

The API server deletes an `Event` an hour after it was posted. The
`Secret`'s annotations show the CA's state at any time:

* **`mqtt.liken.sh/ca-step`**: the step of a rotation, `Steady`,
  `Publishing`, or `Retiring`.
* **`mqtt.liken.sh/ca-published-at`**: when the operator made the new
  CA and started to publish it.
* **`mqtt.liken.sh/ca-bundle-seen-at`**: when the operator's watch
  first showed the new CA's bundle. The operator signs
  from the new CA `BUNDLE_PROPAGATION` after this time.
* **`mqtt.liken.sh/ca-retire-at`**: when the old CAs leave the
  bundles.
* **`mqtt.liken.sh/ca-compromise-minted`** and
  **`mqtt.liken.sh/ca-compromise-started`**: the serial of the CA that
  replaced a compromised CA, and when the replacement started. The
  operator removes both when it has handled the compromise.

Each managed broker's pod is replaced when a rotation starts and when
it ends, because Mosquitto reads its CA file only at start. After you
delete the `Secret`, the pod is replaced when the new CA signs, after
`BUNDLE_PROPAGATION`, because no CA can sign the new pod's certificate
before then.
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
  expire. The old CA's key is gone, so no pod gets a new certificate
  until the new CA signs, after `BUNDLE_PROPAGATION`. A pod that
  starts in that time waits in `ContainerCreating`.

### Replace a compromised CA

When someone could have read the key in the `Secret` `mqtt-client-ca`,
they can sign a certificate for any `ServiceAccount`, and a rotation
does not help, because it keeps trusting the old CA until its
certificates expire. Mark the CA compromised instead:

    kubectl -n liken-system annotate secret mqtt-client-ca mqtt.liken.sh/compromised=true

The operator makes a new CA, signs from it at once, and removes every
old CA from the bundles at once. Then it removes the annotation and
posts `CACompromiseHandled` and `CACompromiseRestartPods` on the
`Secret`. From then on, every broker and every client refuses each
certificate of an old CA.

A pod keeps its certificate until the kubelet renews it at two thirds
of its lifetime, so each pod that started before the new CA fails each
connection until it is created again. The operator replaces each
managed broker's pod itself, because the pod's template names the
bundles. It does not delete a client's pod, because a client can be
any pod in the cluster, and the operator's `ClusterRole` does not
allow it. Delete each pod that projects the signer and was created
before the time in the message of `CACompromiseRestartPods`, such as
`2026-12-05T14:00:00Z`:

    kubectl get pods -A -o json | jq -r --arg before 2026-12-05T14:00:00Z '
      .items[]
      | select(.metadata.creationTimestamp < $before)
      | select(any(.spec.volumes[]?.projected.sources[]?; .podCertificate.signerName == "mqtt.liken.sh/client"))
      | "\(.metadata.namespace) \(.metadata.name)"' |
    while read -r namespace name; do
      kubectl -n "$namespace" delete pod "$name"
    done

Each pod's controller creates it again, and the kubelet requests a
certificate from the new CA. A pod that no controller manages is not
created again, so create it yourself.
