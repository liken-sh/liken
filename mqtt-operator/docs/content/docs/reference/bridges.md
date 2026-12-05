---
title: Bridge
weight: 20
toc: true
---

<!-- Generated from deploy/bridges-crd.yaml by crdref. Do not edit. -->

# `Bridge`

A `Bridge` connects a managed `Broker`, the local end, to a second `Broker`, the remote end, and copies the topics that it names between them. Mosquitto's own bridge does the copying, in the pod of the local end. The words "local" and "remote" are Mosquitto's. The name of a `Bridge` has at most 246 characters.

## spec

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="spec--local"></span>`local` | [object](#speclocal) | yes | The `Broker` that runs the bridge. |
| <span id="spec--remote"></span>`remote` | [object](#specremote) | yes | The `Broker` that the bridge connects to. It can be managed or external. |
| <span id="spec--topics"></span>`topics` | [\[\]object](#spectopics) | yes | The topics that the bridge copies. Each entry becomes one `topic` line of Mosquitto's bridge. The local topic is `localPrefix` followed by `pattern`, and the remote topic is `remotePrefix` followed by `pattern`. |

### spec.local

The `Broker` that runs the bridge.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="speclocal--brokername"></span>`brokerName` | string | yes | The name of a managed `Broker` in the `Bridge`'s namespace. |

### spec.remote

The `Broker` that the bridge connects to. It can be managed or external.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="specremote--brokername"></span>`brokerName` | string | yes | The name of the `Broker`. |
| <span id="specremote--namespace"></span>`namespace` | string | no | The namespace of the `Broker`. When it is not set, it is the `Bridge`'s namespace. A managed `Broker` can be in any namespace, because any pod with a client certificate can connect to it. An external `Broker` must be in the `Bridge`'s namespace, because the bridge sends the `Broker`'s credentials to its address, and a person who can create a `Bridge` in one namespace must not use the credentials of another. |

### spec.topics[]

The topics that the bridge copies. Each entry becomes one `topic` line of Mosquitto's bridge. The local topic is `localPrefix` followed by `pattern`, and the remote topic is `remotePrefix` followed by `pattern`.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="spectopics--pattern"></span>`pattern` | string | yes | An MQTT topic filter, such as `players/+/+/status`. A `+` or a `#` is a whole level, and a `#` is the last level. |
| <span id="spectopics--direction"></span>`direction` | string | no | `Out` copies each message from the local end to the remote end, `In` copies from the remote end to the local end, and `Both` copies each way. When it is not set, the direction is `Out`. A topic that copies `In` or `Both` cannot have a local topic under `$SYS`, because the operator reads the state of each bridge from there. One of: `Out`, `In`, `Both`. Default: `Out`. |
| <span id="spectopics--qos"></span>`qos` | integer | no | The highest QoS that the bridge uses for the topic: 0, 1, or 2. When it is not set, the QoS is 0. Default: `0`. |
| <span id="spectopics--localprefix"></span>`localPrefix` | string | no | Text that Mosquitto adds before the pattern on the local end, such as `liken/media/`. When it is not set, the local topic is the pattern. Default: ``. |
| <span id="spectopics--remoteprefix"></span>`remotePrefix` | string | no | Text that Mosquitto adds before the pattern on the remote end. When it is not set, the remote topic is the pattern. Default: ``. |

## status

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="status--observedgeneration"></span>`observedGeneration` | integer | no | The `metadata.generation` that the operator last acted on. |
| <span id="status--clientid"></span>`clientID` | string | no | The client identifier that the bridge sends to the remote end, as `<namespace>.<name>.<first 8 characters of the UID>`. It does not change for the life of the `Bridge`, so an external broker's access rules can name it. |
| <span id="status--connection"></span>`connection` | string | no | The name of the bridge's connection in the configuration of Mosquitto in the local end's pod. Mosquitto publishes the connection's state on `$SYS/broker/bridges/<connection>/state`, and logs each attempt to connect with this name. A change to the bridge's settings gives it a new name, one that the local end has not run before. |
| <span id="status--conditions"></span>`conditions` | [\[\]object](#statusconditions) | no | `Connected`: `True` while Mosquitto in the local end's pod reports the bridge's connection open. |

### status.conditions[]

`Connected`: `True` while Mosquitto in the local end's pod reports the bridge's connection open.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="statusconditions--type"></span>`type` | string | yes |  |
| <span id="statusconditions--status"></span>`status` | string | yes | One of: `True`, `False`, `Unknown`. |
| <span id="statusconditions--observedgeneration"></span>`observedGeneration` | integer | no |  |
| <span id="statusconditions--reason"></span>`reason` | string | yes |  |
| <span id="statusconditions--message"></span>`message` | string | yes |  |
| <span id="statusconditions--lasttransitiontime"></span>`lastTransitionTime` | string | yes |  |
