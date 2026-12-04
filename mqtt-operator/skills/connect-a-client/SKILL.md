---
name: connect-a-client
description: "Connect a pod to a managed Broker with mutual TLS: bind its ServiceAccount to the mqtt-client ClusterRole, mount a podCertificate volume and a clusterTrustBundle volume, and connect to the address in the Broker's status. Use when a pod, a Deployment, or a program such as Home Assistant must publish or subscribe on an MQTT broker, when a client needs a certificate, a key, or the broker's CA, or when a device cannot present a certificate."
---

This skill is the guide at https://liken.sh/mqtt/docs/guides/connect-a-client/, emitted for agents. Before the first command that reaches a cluster, run `kubectl config current-context` and confirm that it names the cluster the person means. A `liken` command that takes a deployment directory reaches that directory's cluster, whatever the context is.

# Connect a client

This guide connects a pod to a managed `Broker`. At the end, the pod
has a certificate from the signer `mqtt.liken.sh/client`, the CA that
checks the broker's certificate, and the broker's address. You need a
managed `Broker`, as [Declare a broker](https://liken.sh/mqtt/docs/guides/declare-a-broker/)
shows. The examples connect to the `Broker` `bus` in the namespace
`media`, from a pod in the namespace `home` that runs as the
`ServiceAccount` `listener`.

## Allow the ServiceAccount to get a certificate

The operator signs a certificate only for a pod whose `ServiceAccount`
may use the signer. Bind the `ServiceAccount` to the `ClusterRole`
`mqtt-client` with a `RoleBinding` in its namespace:

    kubectl create rolebinding listener-mqtt \
      --namespace home --clusterrole mqtt-client \
      --serviceaccount home:listener

The certificate names the pod's namespace and `ServiceAccount`, so
every pod that runs as `listener` in `home` connects with the same
identity. [Client certificates](https://liken.sh/mqtt/docs/concepts/client-certificates/#the-identity-in-a-certificate)
describes the identity.

## Mount the certificate and the CA

The pod mounts two `projected` volumes. The kubelet writes the pod's
key and certificate into the first, and the CA's certificate into the
second:

```yaml
apiVersion: apps/v1
kind: Deployment
metadata:
  name: listener
  namespace: home
spec:
  replicas: 1
  selector:
    matchLabels:
      app: listener
  template:
    metadata:
      labels:
        app: listener
    spec:
      serviceAccountName: listener
      containers:
        - name: listener
          image: eclipse-mosquitto:2.1.4-alpine
          command:
            - mosquitto_sub
            - -h
            - bus.media.svc
            - -p
            - "8883"
            - --cafile
            - /var/run/mqtt/trust/ca.crt
            - --cert
            - /var/run/mqtt/certificate/tls.crt
            - --key
            - /var/run/mqtt/certificate/tls.key
            - -t
            - "#"
            - -v
          volumeMounts:
            - name: certificate
              mountPath: /var/run/mqtt/certificate
              readOnly: true
            - name: trust
              mountPath: /var/run/mqtt/trust
              readOnly: true
      volumes:
        - name: certificate
          projected:
            sources:
              - podCertificate:
                  signerName: mqtt.liken.sh/client
                  keyType: ECDSAP384
                  maxExpirationSeconds: 604800
                  certificateChainPath: tls.crt
                  keyPath: tls.key
        - name: trust
          projected:
            sources:
              - clusterTrustBundle:
                  signerName: mqtt.liken.sh/client
                  labelSelector:
                    matchLabels:
                      mqtt.liken.sh/client-ca: "true"
                  path: ca.crt
```

A program that reads its key and its certificate from one PEM file can
use `credentialBundlePath: credentials.pem` in place of
`certificateChainPath` and `keyPath`.

`maxExpirationSeconds` is the longest lifetime that the pod asks for.
The operator signs a certificate for the lesser of this value and its
`CERTIFICATE_LIFETIME` setting, which is 168 hours by default.

The `clusterTrustBundle` source needs the label selector. A source
that names a signer and has no selector selects no bundle. The file
contains every CA that the operator publishes, so it stays correct
while the CA rotates.

A program that writes the pods of its clients, such as an operator,
can copy the selection from the `Broker`'s `status.trustBundle` in
place of writing it by hand. For a managed `Broker`, it has the
`signerName` and the `labelSelector` above:

    kubectl -n media get broker bus -o jsonpath='{.status.trustBundle}'

    {"labelSelector":{"matchLabels":{"mqtt.liken.sh/client-ca":"true"}},"signerName":"mqtt.liken.sh/client"}

For an external `Broker` that names a CA in
`spec.external.certificateAuthority`, the operator publishes that CA
in a `ClusterTrustBundle` named `mqtt.liken.sh.<namespace>.<name>`,
and `status.trustBundle` has that `name`. A pod in any namespace can
mount it with a `clusterTrustBundle` source that has the `name`, and
the kubelet keeps it current when the `ConfigMap` changes. An external
`Broker` that names no CA has no `trustBundle`, and its clients check
its certificate against the CAs of their own image.

Mount each volume as a directory. Do not mount a file from it with
`subPath`, because the kubelet does not update a `subPath` mount when
it renews the certificate or when the bundles change.

The pod stays in `ContainerCreating` until the operator signs its
certificate. When the pod waits, see
[Troubleshoot](https://liken.sh/mqtt/docs/guides/troubleshoot/#a-pod-waits-for-its-certificate).

## The broker's address

The client connects to the address in the `Broker`'s status:

    kubectl -n media get broker bus -o jsonpath='{.status.address}'

    mqtts://bus.media.svc:8883

The broker's certificate has the DNS names `bus`, `bus.media`,
`bus.media.svc`, and `bus.media.svc.cluster.local`. So the client can
check the broker's certificate against the host name in the address,
or against any of the other names. `mosquitto_sub` checks the host
name by default.

The broker's default TLS settings accept only TLS 1.3 and the
post-quantum hybrid key exchange groups. OpenSSL 3.5 or newer and Go
1.24 or newer offer the hybrid group `X25519MLKEM768` by default. A
client with no ML-KEM cannot connect until you add a classical group
to the `Broker`, as
[Declare a broker](https://liken.sh/mqtt/docs/guides/declare-a-broker/#the-settings-of-a-managed-broker)
shows.

## Read the files again

The kubelet renews the certificate at two thirds of its lifetime, and
writes the new files into the same volume. During a rotation of the
CA, the kubelet also writes a new `ca.crt`, and later the broker
presents a certificate from the new CA. A client must read the three
files again each time it connects, or it fails to connect after its
certificate expires or after the broker's certificate changes to the
new CA. A connection that is already open stays open.

`mosquitto_sub` reads the files only when it starts, so it is useful
for a test, and not for a client that runs for longer than its
certificate's lifetime. A program that keeps a connection open can
watch the volume's directory with inotify. The kubelet writes new
files by renaming the `..data` link in the directory, so a rename of
`..data` means that the files changed.

## A device that cannot present a certificate

A device that has no certificate, such as a sensor whose firmware has
no TLS, connects to a plaintext listener. Set `spec.plaintextPort` on
the `Broker`, and the device connects to the address in
`status.plaintextAddress`. That listener accepts any client with no
name or password, and any pod that can reach the `Service` can read
and send every topic on the broker.
[Declare a broker](https://liken.sh/mqtt/docs/guides/declare-a-broker/#the-settings-of-a-managed-broker)
describes the risk.
