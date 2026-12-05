---
title: Broker
weight: 10
toc: true
---

<!-- Generated from deploy/brokers-crd.yaml by crdref. Do not edit. -->

# `Broker`

A `Broker` is one MQTT broker. A `Broker` with no `spec.external` is managed: `mqtt-operator` runs Mosquitto for it in the `Broker`'s namespace, with a listener that requires a client certificate from the signer `mqtt.liken.sh/client`. A `Broker` with `spec.external` names a broker that `mqtt-operator` does not run. The name of a `Broker` has at most 63 characters, and the name of a managed `Broker` has no `.`, because it is the name of the broker's `Service`.

## spec

Either the settings of a managed broker, or `external` alone. Every field is optional. A `Broker` with no `spec` is a managed broker with the defaults.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="spec--port"></span>`port` | integer | no | The port of the mutual TLS listener, on the pod and on the `Service`. When it is not set, the port is 8883, the port that IANA registered for MQTT over TLS. |
| <span id="spec--plaintextport"></span>`plaintextPort` | integer | no | The port of a second listener, with no TLS, that accepts any client with no name or password. Set it only for a device that cannot present a certificate, because any pod that can reach the `Service` can then read and send every topic. When it is not set, the broker has no such listener. |
| <span id="spec--tls"></span>`tls` | [object](#spectls) | no | The TLS settings of the mutual TLS listener. The defaults are TLS 1.3 and the post-quantum hybrid key exchange groups, which root plan 96 of the `liken` repository chooses. Lower them only for a client that cannot connect with them. |
| <span id="spec--resources"></span>`resources` | [object](#specresources) | no | The CPU and memory of the Mosquitto container. When it is not set, the container requests 10m of CPU and 16Mi of memory, and is limited to 64Mi of memory. |
| <span id="spec--image"></span>`image` | string | no | The image that both containers of the broker's pod run, `mosquitto` and `reloader`. When it is not set, they run the image in the operator's `MOSQUITTO_IMAGE` setting, so a change of that setting moves every `Broker` that has no `image`. The image must have Mosquitto at `/usr/sbin/mosquitto`, a shell at `/bin/sh`, and the BusyBox programs `inotifyd` and `pidof`, which the reloader's script runs. The `-alpine` tags of `eclipse-mosquitto` have each of them. A change replaces the broker's pod. |
| <span id="spec--priorityclassname"></span>`priorityClassName` | string | no | The `PriorityClass` of the broker's pod. A broker that many clients depend on can run with a higher priority, so that the scheduler does not preempt its pod to make room for a pod of lower priority. The `PriorityClass` must exist, or the API server refuses the pod. When it is not set, the pod has the cluster's default priority. A change replaces the broker's pod. |
| <span id="spec--storage"></span>`storage` | [object](#specstorage) | no | A volume for the broker's retained messages and persistent sessions. Mosquitto saves them to the volume every 60 seconds and when it stops, and reads them when it starts, so they survive a restart of the broker's pod. When it is not set, the broker keeps them in memory, and loses them each time its pod stops. The claim is `data-<name>-0`, and it stays when the `Broker` is deleted or `storage` is removed, until you delete it. `size` and `storageClassName` cannot change. Adding or removing `storage` stops the broker's pod, and starts a new one with or without the volume. |
| <span id="spec--external"></span>`external` | [object](#specexternal) | no | A broker that `mqtt-operator` does not run, such as one that Home Assistant already uses. The operator keeps a connection to it open, and reports the `Reachable` condition. When you later move the broker under the operator, remove `external`, and each client that reads this `Broker` follows it. |

### spec.tls

The TLS settings of the mutual TLS listener. The defaults are TLS 1.3 and the post-quantum hybrid key exchange groups, which root plan 96 of the `liken` repository chooses. Lower them only for a client that cannot connect with them.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="spectls--minimumversion"></span>`minimumVersion` | string | no | The lowest TLS version that the listener accepts. When it is not set, the version is `1.3`. One of: `1.2`, `1.3`. |
| <span id="spectls--keyexchangegroups"></span>`keyExchangeGroups` | []string | no | The key exchange groups that the broker accepts, in OpenSSL's names, in the order the broker prefers them. When it is not set, the groups are `X25519MLKEM768`, `SecP256r1MLKEM768`, and `SecP384r1MLKEM1024`. Each pairs ML-KEM with a classical exchange. Add a classical group, such as `X25519`, for a client with no ML-KEM. |

### spec.resources

The CPU and memory of the Mosquitto container. When it is not set, the container requests 10m of CPU and 16Mi of memory, and is limited to 64Mi of memory.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="specresources--requests"></span>`requests` | map[string]object | no |  |
| <span id="specresources--limits"></span>`limits` | map[string]object | no |  |

### spec.storage

A volume for the broker's retained messages and persistent sessions. Mosquitto saves them to the volume every 60 seconds and when it stops, and reads them when it starts, so they survive a restart of the broker's pod. When it is not set, the broker keeps them in memory, and loses them each time its pod stops. The claim is `data-<name>-0`, and it stays when the `Broker` is deleted or `storage` is removed, until you delete it. `size` and `storageClassName` cannot change. Adding or removing `storage` stops the broker's pod, and starts a new one with or without the volume.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="specstorage--size"></span>`size` | string | yes | The size of the claim, as a Kubernetes quantity, such as `1Gi`. To grow the volume later, expand the claim `data-<name>-0` with `kubectl`, when its `StorageClass` allows expansion. |
| <span id="specstorage--storageclassname"></span>`storageClassName` | string | no | The `StorageClass` of the claim. When it is not set, the claim uses the cluster's default `StorageClass`. |

### spec.external

A broker that `mqtt-operator` does not run, such as one that Home Assistant already uses. The operator keeps a connection to it open, and reports the `Reachable` condition. When you later move the broker under the operator, remove `external`, and each client that reads this `Broker` follows it.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="specexternal--address"></span>`address` | string | yes | The broker's address, as `mqtt://host:port` for a connection with no TLS, or `mqtts://host:port` for TLS. When the port is not given, it is 1883 for `mqtt` and 8883 for `mqtts`. Pattern: `^mqtts?://[^/?#\s]+$`. |
| <span id="specexternal--credentialssecretname"></span>`credentialsSecretName` | string | no | The `Secret` in the `Broker`'s namespace with the credentials the operator connects with. Each key is optional: `username` and `password`, and `tls.crt` and `tls.key` for a client certificate. The `Secret` must have the label `mqtt.liken.sh/broker` with this `Broker`'s name as its value, because the operator can read every `Secret` and a person who may create a `Broker` may not. The operator reads the `Secret` each time it connects. |
| <span id="specexternal--certificateauthority"></span>`certificateAuthority` | [object](#specexternalcertificateauthority) | no | The `ConfigMap` in the `Broker`'s namespace with the CA that signed the broker's certificate. Each certificate in it must be a CA, because the operator publishes them in a `ClusterTrustBundle`. When it is not set, the operator checks the certificate against the CAs of its image. |

#### spec.external.certificateAuthority

The `ConfigMap` in the `Broker`'s namespace with the CA that signed the broker's certificate. Each certificate in it must be a CA, because the operator publishes them in a `ClusterTrustBundle`. When it is not set, the operator checks the certificate against the CAs of its image.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="specexternalcertificateauthority--configmapname"></span>`configMapName` | string | yes | The name of the `ConfigMap`. |
| <span id="specexternalcertificateauthority--key"></span>`key` | string | no | The key of the `ConfigMap` with the CA's certificates in PEM. When it is not set, the key is `ca.crt`. |

## status

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="status--observedgeneration"></span>`observedGeneration` | integer | no | The `metadata.generation` that the operator last acted on. |
| <span id="status--address"></span>`address` | string | no | The address that clients connect to. For a managed `Broker` it is `mqtts://<name>.<namespace>.svc:<port>`, and for an external `Broker` it is `spec.external.address`. A managed `Broker` gets its address when the operator has written every object of the broker, and loses it while `Available` has reason `NameInUse`. An external `Broker` that names a CA has no address until `CertificateAuthorityPublished` is `True`, so its clients wait. |
| <span id="status--plaintextaddress"></span>`plaintextAddress` | string | no | The address of a managed `Broker`'s plaintext listener, as `mqtt://<name>.<namespace>.svc:<port>`, when `spec.plaintextPort` is set. |
| <span id="status--tls"></span>`tls` | [object](#statustls) | no | What the operator's last TLS connection to an external `Broker` negotiated. |
| <span id="status--trustbundle"></span>`trustBundle` | [object](#statustrustbundle) | no | The fields of a `clusterTrustBundle` projection that select the CA of the broker's certificate. Copy them into a client pod's projection, so the kubelet writes the CA into the pod and keeps it current. A managed `Broker` has `signerName` and `labelSelector`, which select the bundles of the signer `mqtt.liken.sh/client`. An external `Broker` that names `spec.external.certificateAuthority` has `name`: `mqtt-operator` publishes that CA in the `ClusterTrustBundle` `mqtt.liken.sh.<namespace>.<name>`, because a pod can mount a `ConfigMap` only from its own namespace. An external `Broker` that names no CA has no `trustBundle`, and its clients check its certificate against the CAs of their own image. |
| <span id="status--conditions"></span>`conditions` | [\[\]object](#statusconditions) | no | `Available` on a managed `Broker`: `True` when the broker's pod is available. `Reachable` on an external `Broker`: `True` while the operator's connection to it is open. `CertificateAuthorityPublished` on an external `Broker` that names a CA: `True` while the `ClusterTrustBundle` of `trustBundle` has the CA. |

### status.tls

What the operator's last TLS connection to an external `Broker` negotiated.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="statustls--version"></span>`version` | string | no | The TLS version, such as `1.3`. |
| <span id="statustls--keyexchangegroup"></span>`keyExchangeGroup` | string | no | The key exchange group, such as `X25519MLKEM768`. |

### status.trustBundle

The fields of a `clusterTrustBundle` projection that select the CA of the broker's certificate. Copy them into a client pod's projection, so the kubelet writes the CA into the pod and keeps it current. A managed `Broker` has `signerName` and `labelSelector`, which select the bundles of the signer `mqtt.liken.sh/client`. An external `Broker` that names `spec.external.certificateAuthority` has `name`: `mqtt-operator` publishes that CA in the `ClusterTrustBundle` `mqtt.liken.sh.<namespace>.<name>`, because a pod can mount a `ConfigMap` only from its own namespace. An external `Broker` that names no CA has no `trustBundle`, and its clients check its certificate against the CAs of their own image.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="statustrustbundle--name"></span>`name` | string | no | The name of the `ClusterTrustBundle`. |
| <span id="statustrustbundle--signername"></span>`signerName` | string | no | The signer whose bundles contain the CA. |
| <span id="statustrustbundle--labelselector"></span>`labelSelector` | [object](#statustrustbundlelabelselector) | no | The label of the signer's bundles that a projection selects. |

#### status.trustBundle.labelSelector

The label of the signer's bundles that a projection selects.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="statustrustbundlelabelselector--matchlabels"></span>`matchLabels` | map[string]string | no |  |

### status.conditions[]

`Available` on a managed `Broker`: `True` when the broker's pod is available. `Reachable` on an external `Broker`: `True` while the operator's connection to it is open. `CertificateAuthorityPublished` on an external `Broker` that names a CA: `True` while the `ClusterTrustBundle` of `trustBundle` has the CA.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="statusconditions--type"></span>`type` | string | yes |  |
| <span id="statusconditions--status"></span>`status` | string | yes | One of: `True`, `False`, `Unknown`. |
| <span id="statusconditions--observedgeneration"></span>`observedGeneration` | integer | no |  |
| <span id="statusconditions--reason"></span>`reason` | string | yes |  |
| <span id="statusconditions--message"></span>`message` | string | yes |  |
| <span id="statusconditions--lasttransitiontime"></span>`lastTransitionTime` | string | yes |  |
