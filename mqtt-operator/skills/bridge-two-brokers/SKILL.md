---
name: bridge-two-brokers
description: "Declare a Bridge that copies MQTT topics between a managed Broker and a second Broker, managed or external, in each direction, with a prefix on each end. Use when Home Assistant or another program on one broker must read or send the topics of another broker, when moving liken's media clients off a shared broker while Home Assistant keeps its view, or when two domains of a cluster must exchange some topics."
---

This skill is the guide at https://liken.sh/mqtt/docs/guides/bridge-two-brokers/, emitted for agents. Before the first command that reaches a cluster, run `kubectl config current-context` and confirm that it names the cluster the person means. A `liken` command that takes a deployment directory reaches that directory's cluster, whatever the context is.

# Bridge two brokers

This guide declares a `Bridge`, which copies the topics that you name
from one `Broker` to another. At the end, a message that a client
publishes on one broker arrives on the other, and `kubectl get bridge`
shows whether the bridge is connected.

You need:

* The operator installed, as [Install the operator](https://liken.sh/mqtt/docs/guides/install/)
  shows.
* A managed `Broker`, the local end. Mosquitto's own bridge does the
  copying, and it runs in the pod of the local end, so the local end
  is always a broker that the operator runs.
* A second `Broker`, the remote end, managed or external.
  [Declare a broker](https://liken.sh/mqtt/docs/guides/declare-a-broker/) shows both kinds.

The words "local" and "remote" are Mosquitto's. `Out` copies from the
local end to the remote end, and `In` copies from the remote end to the
local end.

## Bridge to an external broker

This `Bridge` copies the status of each Player from the managed
`Broker` `bus` to the broker that Home Assistant uses, and copies
Home Assistant's commands back. The external `Broker` `house`
describes Home Assistant's broker. It must be in the `Bridge`'s
namespace, because the bridge sends its credentials to its address.

```yaml
apiVersion: mqtt.liken.sh/v1alpha1
kind: Bridge
metadata:
  name: home-assistant
  namespace: media
spec:
  local:
    brokerName: bus
  remote:
    brokerName: house
  topics:
    - pattern: players/+/+/status
      direction: Out
      localPrefix: liken/media/
      remotePrefix: liken/media/
    - pattern: plays/+/+/commands
      direction: In
      localPrefix: liken/media/
      remotePrefix: liken/media/
```

Each entry of `topics` is one topic filter. Mosquitto adds
`localPrefix` before the pattern on the local end and `remotePrefix`
on the remote end, so the first entry copies
`liken/media/players/+/+/status` from `bus` to the same topic on
`house`. A prefix can differ between the ends, to put the copied
topics under another name on the other broker. `qos` is the highest
QoS that the bridge uses for the topic, and it is 0 by default.

Apply it, and watch it connect:

    kubectl -n media get bridge home-assistant

    NAME             LOCAL   REMOTE   CONNECTED   AGE
    home-assistant   bus     house    True        40s

A new bridge waits for Mosquitto's reconnection backoff before it
connects, so `Connected` can stay `Unknown` for some seconds.

The bridge connects with the settings of the external `Broker`:

* It sends the `username` and `password` of the `Secret` in
  `credentialsSecretName`, which must have the label
  `mqtt.liken.sh/broker` with the remote `Broker`'s name. A
  certificate in the `Secret`'s `tls.crt` and `tls.key` is for the
  operator's own connection only, and the bridge does not use it.
* For an `mqtts://` address, it checks the broker's certificate
  against the CA in `certificateAuthority`, or against the CAs of the
  Mosquitto image when the `Broker` names no CA.
* For an `mqtts://` address, it presents the local broker's own
  certificate, which names the local `Broker`'s `ServiceAccount`,
  `system:serviceaccount:media:bus`.

The credentials belong to the namespace, not to one `Bridge`. Any
`Bridge` in the namespace of an external `Broker` sends that `Broker`'s
credentials, and the operator does not check whether the person who
created the `Bridge` may read the `Secret`. So a person who may create
a `Bridge` in a namespace can use the credentials of each external
`Broker` there, for any topic that those credentials allow on the
remote broker. Grant `create` on `bridges` only to people who may use
those credentials, or put the external `Broker` in a namespace of its
own. The remote broker's access rules can also limit the topics of
each client identifier.

The bridge sends the client identifier in the `Bridge`'s
`status.clientID`, such as `media.home-assistant.1f2e3d4c`. It does
not change for the life of the `Bridge`, so the access rules of the
remote broker can name it:

    kubectl -n media get bridge home-assistant -o jsonpath='{.status.clientID}'

## Bridge two managed brokers

A managed remote end can be in another namespace. Set
`remote.namespace`:

```yaml
apiVersion: mqtt.liken.sh/v1alpha1
kind: Bridge
metadata:
  name: observatory-weather
  namespace: media
spec:
  local:
    brokerName: bus
  remote:
    brokerName: bus
    namespace: observatory
  topics:
    - pattern: weather/#
      direction: In
```

The bridge connects with the local broker's certificate, which the
remote broker accepts as it accepts any client with a certificate from
the signer. So a `Bridge` gets no access to the remote broker that a
pod with a certificate does not already have.

## Keep bridges from copying a message back

A bridge copies each message that matches its topics, also a message
that another bridge copied. So when bridges form a cycle, and the same
topic is copied along each step of it, each message goes round the
cycle without end, and the brokers fill with copies.

The operator refuses two kinds of cycle. A `Bridge` whose remote end
is its local end gets `Connected` `False` with the reason
`RemoteIsLocal`. When two `Bridge`s between the same two managed
`Broker`s copy overlapping topics in both directions, the one that was
created later gets the reason `Loop`, and the operator keeps the other.
A single `Bridge` with a `Both` topic does not loop, because MQTT 5
keeps the bridge's own copies from coming back to it.

The operator does not find a longer cycle, such as `bus` to `lights`,
`lights` to `garage`, and `garage` back to `bus`, or a cycle through an
external broker whose own bridges the operator cannot read. Avoiding
those is yours to do: copy each topic in one direction along a chain,
or give it a different prefix on each step, so that no step matches
what an earlier step wrote.

## Change a bridge

Edit the `Bridge`. The operator writes the new settings, and the
`reloader` container in the local broker's pod tells Mosquitto to read
them. Mosquitto replaces only the changed bridge, and the broker's
clients and its other bridges stay connected. The bridge copies no
message from the moment Mosquitto stops the old connection until the
new connection opens, which takes some seconds.

A change to the remote `Broker`, its credentials `Secret`, or its CA
`ConfigMap` changes the bridge the same way.

Mosquitto 2.1.4 skips one bridge when it reads its bridges again and
two or more of them end. The skipped bridge keeps its old settings,
and a later change to it stops Mosquitto. So when one change ends two
or more bridges, the reloader stops Mosquitto, and the kubelet starts
its container again with the new settings. Every client of the
broker disconnects while Mosquitto restarts. A broker with no
`spec.storage` also loses its retained messages until each client
connects again and publishes them.

The kubelet starts Mosquitto again at once after the first restart.
When Mosquitto stops again less than 10 minutes after the kubelet
started it, the kubelet waits before it starts Mosquitto: 10 seconds
the first time, and twice as long after each later stop, up to 5
minutes. During that wait, the broker's pod shows `CrashLoopBackOff`,
the kubelet posts a `BackOff` `Event` on the pod, and the broker has
no clients. So several restarts close together can stop the broker
for minutes.

A bridge ends when its settings change and when you delete its
`Bridge`, so these changes restart Mosquitto:

* a change to a credentials `Secret`, a CA `ConfigMap`, or the
  address of a remote `Broker` that two or more `Bridge`s use;
* a change to two or more `Bridge`s of one local `Broker` close
  together in time, because the kubelet writes the changed `Secret`
  into the pod only at its next sync of the pod, and one write can
  contain both changes;
* a new release of the operator that changes the settings that it
  writes for every `Bridge`.

To change several bridges with no restart, change one `Bridge` at a
time, and wait for its `Connected` condition before the next one.

## The topics of `liken`'s media

A cluster can move `liken`'s media clients off a broker that it also
runs for Home Assistant, onto a managed `Broker`, and keep Home
Assistant's view of the media with a `Bridge`. The topics that the
`liken` manuals document for an outside program are:

| Direction | Topic, under `liken/media/` | Reference |
| --- | --- | --- |
| `Out` | `players/+/+/status` | `media-operator` `players.md` |
| `Out` | `players/+/+/volume` | `media-operator` `players.md` |
| `Out` | `plays/+/+/status` | `media-operator` `plays.md` |
| `Out` | `plays/+/+/availability` | `media-operator` `plays.md` |
| `Out` | `remotes/+/+/availability` | `media-operator` `remotes.md` |
| `In` | `plays/+/+/commands` | `media-operator` `plays.md` |
| `In` | `players/+/+/commands` | `media-operator` `players.md` |
| `In` | `players/+/+/volume/commands` | `media-operator` `players.md` |
| `In` | `players/+/+/play`, under `liken/library/` | `library-operator` `bus.md` |

Give each row its own entry in `topics`, with `liken/media/` or
`liken/library/` as both prefixes. The other topics of the media bus,
such as a `Remote`'s keys, are between `liken`'s own pods, and a
`Bridge` that does not name them keeps them on the managed broker.

## Remove a bridge

Delete the `Bridge`. The operator removes its settings, and Mosquitto
closes its connection to the remote end.

    kubectl -n media delete bridge home-assistant

When a bridge does not connect, see
[Troubleshoot](https://liken.sh/mqtt/docs/guides/troubleshoot/#a-bridge-is-not-connected).
The [reference](https://liken.sh/mqtt/docs/reference/bridges/) lists every field.
