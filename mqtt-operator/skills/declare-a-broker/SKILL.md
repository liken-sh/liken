---
name: declare-a-broker
description: "Declare a Broker: a managed Mosquitto broker with mutual TLS that mqtt-operator runs in a namespace, or an external broker that the operator connects to and reports on. Use when a namespace or a domain needs its own MQTT broker, when a device needs a plaintext listener, when changing a broker's port, TLS version, key exchange groups, memory, Mosquitto image, or priority class, when a broker's retained messages must survive a restart and need a volume, when describing an existing broker such as the one Home Assistant uses, or when moving an external broker under the operator."
---

This skill is the guide at https://liken.sh/mqtt/docs/guides/declare-a-broker/, emitted for agents. Before the first command that reaches a cluster, run `kubectl config current-context` and confirm that it names the cluster the person means. A `liken` command that takes a deployment directory reaches that directory's cluster, whatever the context is.

# Declare a broker

This guide declares a `Broker`, either one that `mqtt-operator` runs
or one that you already run. At the end, `kubectl get broker` shows
its address, which clients connect to. You need the operator
installed, as [Install the operator](https://liken.sh/mqtt/docs/guides/install/) shows.
[The `Broker`](https://liken.sh/mqtt/docs/concepts/the-broker/) explains the two kinds.

## A managed broker

A `Broker` with an empty spec, or with no `spec` at all, runs
Mosquitto with the defaults: one mutual TLS listener on port 8883, TLS
1.3, and the post-quantum hybrid key exchange groups.

```yaml
apiVersion: mqtt.liken.sh/v1alpha1
kind: Broker
metadata:
  name: bus
  namespace: media
spec: {}
```

Apply it, and watch it become available:

    kubectl -n media get broker bus

    NAME   ADDRESS                       AVAILABLE   REACHABLE   AGE
    bus    mqtts://bus.media.svc:8883    True                    40s

The operator creates these objects in the `Broker`'s namespace, each
named after the `Broker` and owned by it. So the name of a managed
`Broker` can contain only lowercase letters, digits, and `-`, with at
most 63 characters, because the name of a `Service` has these limits.
The resource definition refuses another name.

* a `ServiceAccount`, which the broker's pod runs as;
* a `RoleBinding` of that `ServiceAccount` to the `ClusterRole`
  `mqtt-client`, so the broker's pod gets its own certificate;
* a `ConfigMap` with Mosquitto's configuration;
* a `Service`;
* a `StatefulSet` with one replica, whose pod is `<name>-0`.

When an object of one of these kinds and with the `Broker`'s name is
already in the namespace, and the operator did not create it, the
operator does not change it, and it creates none of the `Broker`'s
other objects. `Available` is then `False` with the reason
`NameInUse`, and its message names the object. The `Broker` has no
`status.address` then, so no client dials the other object. Rename
the `Broker`, or delete the object.

### The settings of a managed broker

Each field is optional:

```yaml
spec:
  port: 8883
  plaintextPort: 1883
  tls:
    minimumVersion: "1.3"
    keyExchangeGroups: [X25519MLKEM768, SecP256r1MLKEM768, SecP384r1MLKEM1024]
  resources:
    requests:
      cpu: 10m
      memory: 16Mi
    limits:
      memory: 64Mi
  image: eclipse-mosquitto:2.1.4-alpine
  priorityClassName: infrastructure
  storage:
    size: 1Gi
    storageClassName: fast
```

* **`port`** is the port of the mutual TLS listener, on the pod and on
  the `Service`. The default is 8883.
* **`plaintextPort`** adds a second listener with no TLS, for a device
  that cannot present a certificate. That listener accepts any client
  with no name or password. Any pod that can reach the `Service` can
  then read and send every topic on the broker, including the topics
  of the clients that connect with a certificate. Set it only when a
  device needs it, and limit who can reach the port with a
  `NetworkPolicy`. A client of the plaintext listener can also connect
  with the client identifier of another client, such as a `liken`
  pod's, and Mosquitto then disconnects that client. Mosquitto refuses
  its publish under `$SYS`, so it cannot change what the operator
  reads of a bridge's state. `status.plaintextAddress` shows its
  address. It must differ from `port`.
* **`tls.minimumVersion`** is `1.3` by default. Set `1.2` only for a
  client that cannot connect with TLS 1.3.
* **`tls.keyExchangeGroups`** are the key exchange groups that the
  broker accepts, in OpenSSL's names, in the order that the broker
  prefers them. The default is `X25519MLKEM768`, `SecP256r1MLKEM768`,
  and `SecP384r1MLKEM1024`. A client with no ML-KEM cannot connect with
  only these groups. For such a client, add a classical group, such as
  `X25519`, after the hybrid groups.
* **`resources`** are the CPU and memory of the Mosquitto container.
  The default requests 10m of CPU and 16Mi of memory, and limits memory
  to 64Mi. There is no CPU limit by default, because a throttled
  broker delays every message.
* **`image`** is the image of both containers of the broker's pod,
  `mosquitto` and `reloader`. With no `image`, the pod runs the
  operator's `MOSQUITTO_IMAGE` setting, and a change of that setting
  moves every `Broker` that has no `image`. Set `image` to keep one
  broker on a Mosquitto release, or to try a new release on one
  broker first. The `reloader` container runs a script in the image's
  shell, so the image must have Mosquitto at `/usr/sbin/mosquitto`, a
  shell at `/bin/sh`, and the BusyBox programs `inotifyd` and `pidof`.
  The `-alpine` tags of `eclipse-mosquitto` have each of them. In an
  image without `inotifyd`, the reloader exits at each start, and
  `Available` stays `False` with the reason `StatefulSetUnavailable`.
* **`priorityClassName`** is the `PriorityClass` of the broker's pod.
  A broker that many clients depend on can run with a higher priority,
  so that the scheduler does not preempt its pod to make room for a pod
  of lower priority. The `PriorityClass` must exist, or the API server
  refuses the pod and the broker does not start.
* **`storage`** gives the broker a volume for its retained messages,
  as [Keep retained messages on a volume](#keep-retained-messages-on-a-volume)
  shows.

A change to a setting replaces the broker's pod. The clients
disconnect and connect again. A broker with no `storage` loses its
retained messages.

### Keep retained messages on a volume

With no `storage`, the broker keeps its retained messages and the
persistent sessions of its clients in memory, and loses them each time
its pod stops. With `storage`, Mosquitto saves them to a volume every
60 seconds and when it stops, and reads them again when it starts:

```yaml
spec:
  storage:
    size: 1Gi
```

`size` is required. `storageClassName` names the `StorageClass` of
the volume, and with none, the cluster's default `StorageClass`
provides it. The broker's `StatefulSet` creates the
`PersistentVolumeClaim` `data-<name>-0`, and the pod mounts it at
`/mosquitto/data`. A cluster with no default `StorageClass` needs
`storageClassName`, or the claim and the pod stay `Pending`.

Mosquitto saves when the kubelet stops it, when a setting replaces the
pod, and when the `reloader` restarts it. So only an end without a
clean stop, such as an out-of-memory kill or the loss of the node,
loses the changes of the last minute. Mosquitto also keeps the session
of a client that connected with a persistent session. It deletes a
session that has not been connected for 7 days, so that the session of
a removed bridge does not stay on the volume.

You cannot change `size` or `storageClassName`, because a
`StatefulSet` never changes the claim it created. To grow the volume,
expand the claim, when its `StorageClass` allows expansion:

    kubectl -n media patch pvc data-bus-0 \
      -p '{"spec":{"resources":{"requests":{"storage":"2Gi"}}}}'

You can add `storage` to a `Broker` that has none, and remove it. The
operator then deletes the broker's `StatefulSet`, waits until its pod
has stopped, and creates the `StatefulSet` again, so the broker is
down until the new pod is ready. `Available` is `False` with the reason
`PreviousPodStopping` until the old pod has stopped.

The claim stays when you remove `storage` and when you delete the
`Broker`, so a `Broker` that you create again with the same name finds
its retained messages. When you add `storage` again, the broker mounts
the same claim, with its size and its messages, whatever `size` says.
To start with an empty volume, or to free the space, delete the claim:

    kubectl -n media delete pvc data-bus-0

To move a broker that you ran yourself under the operator, with its
retained messages, create the claim `data-<name>-0` before you create
the `Broker`, and copy the old broker's `mosquitto.db` into it. The
`StatefulSet` mounts a claim that already has its name.

### Reach a broker from outside the cluster

The operator's `Service` for a broker has a cluster address only.
When devices outside the cluster connect, such as a sensor on the
network that publishes to the plaintext port, create a `Service` of
your own that selects the broker's pod by its label
`mqtt.liken.sh/broker`, and give it the type, the address, and the
annotations that your network needs:

```yaml
apiVersion: v1
kind: Service
metadata:
  name: house-mqtt
  namespace: home
spec:
  type: LoadBalancer
  selector:
    mqtt.liken.sh/broker: house
  ports:
    - name: mqtt
      port: 1883
      targetPort: mqtt
```

Every pod of a broker has the label `mqtt.liken.sh/broker` with the
`Broker`'s name as its value. The container ports are named `mqtts`
and `mqtt`, the second only when `plaintextPort` is set. The operator
does not change or delete a `Service` that it did not create. When
the namespace has a `NetworkPolicy` that denies ingress, allow the
port from the addresses that connect.

## An external broker

An external `Broker` describes a broker that the operator does not
run, such as the one that Home Assistant already uses:

```yaml
apiVersion: mqtt.liken.sh/v1alpha1
kind: Broker
metadata:
  name: house
  namespace: home
spec:
  external:
    address: mqtts://mqtt.example.org:8883
    credentialsSecretName: house-mqtt
    certificateAuthority:
      configMapName: house-mqtt-ca
      key: ca.crt
```

* **`address`** is `mqtt://host:port` for a connection with no TLS, or
  `mqtts://host:port` for TLS. With no port, the port is 1883 for
  `mqtt` and 8883 for `mqtts`.
* **`credentialsSecretName`** names a `Secret` in the `Broker`'s
  namespace. Each key is optional: `username` and `password`, and
  `tls.crt` and `tls.key` for a client certificate. The `Secret` must
  have the label `mqtt.liken.sh/broker` with the `Broker`'s name as
  its value, or the operator does not use it and reports
  `CredentialsUnavailable`. The operator can read every `Secret`, so
  the label shows that a person who may write the `Secret` chose to
  send it to this broker. Leave the field out for a broker that
  accepts a client with no credentials.
* **`certificateAuthority`** names a `ConfigMap` in the `Broker`'s
  namespace with the CA that signed the broker's certificate, in PEM.
  The key is `ca.crt` unless `key` names another. With no
  `certificateAuthority`, the operator checks the broker's certificate
  against the CAs of its image. Each certificate in the key must be a
  CA, because the operator publishes them in a `ClusterTrustBundle`,
  and the API server accepts only CAs there. A broker's self-signed
  certificate is not a CA unless it was made with the basic constraint
  `CA:TRUE`.

Create the `Secret` and the `ConfigMap` in the same namespace:

    kubectl -n home create secret generic house-mqtt \
      --from-literal=username=liken --from-literal=password=<password>
    kubectl -n home label secret house-mqtt mqtt.liken.sh/broker=house
    kubectl -n home create configmap house-mqtt-ca --from-file=ca.crt=./ca.crt

The operator connects to the broker as an MQTT 3.1.1 client and keeps
the connection open, with an MQTT keep alive of 60 seconds. It offers
TLS 1.2 or newer and Go's default key exchange groups, which put the
post-quantum hybrid first. When the connection fails, the operator
connects again after a wait that starts at 1 second and doubles up to
5 minutes while the broker refuses it. A connection that stayed open
for a second starts the wait from 1 second again. The operator gives
up on a TCP connect after 5 seconds, and on the TLS handshake and the
`CONNACK` after 30 seconds. A broker that is alive answers the connect
in milliseconds, and an address where nothing answers, such as a
machine that lost power, does not hold the operator for longer than
the limit. It reads the `Secret` and the `ConfigMap` each time it
connects, so a changed `Secret` applies at the next connection.

The connection's client identifier is
`mqtt-operator/<namespace>/<name>/<first 8 characters of the UID>`,
such as `mqtt-operator/home/house/1f2e3d4c`. The broker's log names
the connection by it, and the broker's access rules can name it. Each
external `Broker` has its own identifier. So two `Broker`s that
describe one broker, in one cluster or in two, do not close each
other's connection.

`Reachable` is `True` while the connection is open. With `-o wide`,
the `TLS` column shows the key exchange group that the connection
negotiated:

    kubectl -n home get broker house -o wide

    NAME    ADDRESS                         AVAILABLE   REACHABLE   TLS              AGE
    house   mqtts://mqtt.example.org:8883               True        X25519MLKEM768   2m

`status.tls.version` has the TLS version. When `Reachable` is not
`True`, its reason and message say why.
[Troubleshoot](https://liken.sh/mqtt/docs/guides/troubleshoot/#an-external-broker-is-not-reachable)
lists each reason.

## Move an external broker under the operator

To let the operator run a broker that you described as external, edit
the same `Broker`: remove `spec.external`, and add the settings of a
managed broker if you need any. The resource definition refuses a
`Broker` that has `spec.external` together with `port`,
`plaintextPort`, `tls`, `resources`, `image`, `priorityClassName`, or
`storage`, so remove
`spec.external` in the same edit. It also refuses the edit when the `Broker`'s name has a
`.`, which an external `Broker` can have and a managed one cannot.
Declare a new `Broker` with a name that a managed broker can have.

    kubectl -n home patch broker house --type json \
      -p '[{"op": "remove", "path": "/spec/external"}]'

The operator closes its connection to the external broker, creates the
objects of a managed broker, and changes `status.address` to the
managed broker's address. It removes the `Reachable` condition and
`status.tls`, and the `Available` condition then shows whether the
broker's pod is available. A client must then connect with a
certificate from the signer, as
[Connect a client](https://liken.sh/mqtt/docs/guides/connect-a-client/) shows, unless you
set `plaintextPort`.

A managed `Broker` that you make external again loses its objects: the
operator deletes each object that it created for the `Broker`. The
claim of its `storage` stays, until you delete it.
