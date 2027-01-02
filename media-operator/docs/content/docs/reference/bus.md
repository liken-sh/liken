---
title: The media bus
weight: 60
toc: true
---

# The media bus

The resources declare what should exist. The programs that play media
send each other status reports, commands, button presses, and state
through one MQTT broker. The media operator, its playback pods, each
`Remote`'s pod, and each idle pod connect to it, and the
[library operator](https://liken.sh/library/) publishes its own topics
on the same broker.

This page gives the rules that every topic follows and lists every
topic of the media operator, with its writers, its readers, and its
payload. Each resource page gives the payloads of its own topics.

## The broker

The broker is a `Broker` of
[mqtt-operator](https://liken.sh/mqtt/), named in the operator's
`MEDIA_BROKER` setting as `<namespace>/<name>`. The base declares the
managed `Broker` `bus` in `liken-system`, in `deploy/broker.yaml`, and
mqtt-operator runs Mosquitto for it. It is a separate `Deployment` from
the operator, so a button press still reaches `mpv` while the operator
restarts.

The operator reads the `Broker`'s `status.address`, such as
`mqtts://bus.liken-system.svc:8883`, and passes it to each pod that it
creates in `MEDIA_BUS_ADDRESS`. For an `mqtts://` address, each pod runs
as the `ServiceAccount` `media-client` of its namespace, which the
operator creates with a `RoleBinding` to the `ClusterRole`
`mqtt-client`. The kubelet writes the pod's key and its certificate
from the signer `mqtt.liken.sh/client` into one file,
`/var/run/mqtt/certificate/credentialbundle.pem`, so a client that
reads the file during a renewal gets a key and the certificate issued
for it. The kubelet writes the CA that the `Broker`'s
`status.trustBundle` selects into `/var/run/mqtt/trust/ca.crt`. A pod
whose `Broker` is external and names no CA gets no trust volume, and
its clients check the broker against the CAs of their image. A client
in a pod with a trust volume trusts only the CA in it. The clients
accept TLS 1.2 and 1.3, and Go's TLS and the screens' rustls both
offer the hybrid key exchange `X25519MLKEM768` first.

While the `Broker` does not exist or has no address, the operator's own
client connects to nothing, and the operator creates no pod that
connects to the bus. The `BusReady` condition of each `Play`, `Player`,
and `Remote` is then `False` with the reason `BrokerUnavailable`. A pod
that already runs keeps running. When the address or the trust changes,
the operator connects to the new address, and replaces each `Remote`'s
pod and each idle pod. A playback pod keeps the old values until its run
ends.

One broker serves every namespace, so each client's MQTT client
identifier contains the namespace and the name of the object that its
pod serves, joined with slashes. No Kubernetes name contains a slash,
so two objects of one name in two namespaces never share an
identifier. The broker's log shows these identifiers:

| Client | Identifier |
| --- | --- |
| The operator | `operator/<namespace>/media-operator` |
| A `Remote`'s pod | `remote/<namespace>/<remote>` |
| A playback pod's `command` container | `play/<namespace>/<play>` |
| An idle pod | `idle-screen/<namespace>/<player>-idle` |

The operator's identifier names its `Deployment` and not its pod, so
every copy of the operator connects under one identifier, and the
Lease decides which copy holds the session. When two clients connect
with one identifier, the broker closes the older session and publishes
its will, and the two clients take the session from each other again
and again. A program of your own that
connects to the bus uses an identifier of the same form, with a role
of its own.

Every client sends a keepalive of 30 seconds, and closes its
connection and connects again when the broker stops answering. The
operator's client sends a `PINGREQ` when it has written nothing, or read
nothing, for 15 seconds, and gives up when the broker sends no packet for 45
seconds, one and a half times the keepalive. The clients of a screen, of
a playback pod, and of a `Remote`'s pod are in Rust. They send a
`PINGREQ` every 30 seconds, and give up when the `PINGRESP` has not
arrived by the next one. So a client
finds a broker on a node that lost power within a minute, and not when
TCP gives up after about 15 minutes. After a failed attempt, a client
waits a random time between half of its backoff and all of it before
the next one. The backoff starts at 1 second and doubles up to 30
seconds, and the random part spreads out the clients that lost the
broker at the same moment.

The operator's client gives up on a TCP connect after 5 seconds, and on
a TLS handshake after 30 seconds. The clients in Rust have one limit for
the connect, the handshake, and the broker's `CONNACK` together. It is 3
seconds for the first attempt after a session, 5 seconds for the second,
and 10 seconds for each later one. A broker pod that is alive answers
the connect in milliseconds. When the broker's pod is replaced, a dial
can go to the old pod's address before kube-proxy removes it, and no
answer comes. The limit ends that dial, and the next dial goes to the
new pod. The longer limits are for a slow machine or a slow link.

The operator's client writes a line to the pod's log when it connects,
and when an attempt or a session fails:

    bus: connected to mqtts://bus.liken-system.svc:8883 as "operator/liken-system/media-operator"
    bus: connecting to mqtts://bus.liken-system.svc:8883, and the client tries again until it connects: waiting for the CONNACK: remote error: tls: unknown certificate authority

A client logs a failure only when its cause differs from the last
failure that it logged, so a broker that refuses each attempt for the
same cause writes one line, and not one at each retry. With TLS 1.3,
a broker that refuses the client's certificate sends its alert after
the handshake, so the line says `waiting for the CONNACK` and the
alert, such as `tls: unknown certificate authority` or
`tls: certificate required`.

The clients in a playback pod's `command` container and in a `Remote`'s
pod write the same line when they connect, and lines of their own when an
attempt or a session fails:

    bus: the client cannot connect to the broker, and tries again: Network timeout
    bus: the connection to the broker ended, and the client connects again: Network timeout
    bus: the client connected to the broker again
    bus: connected to mqtts://bus.liken-system.svc:8883 as "play/media/nosferatu"

A screen's client, from the `media-screen` crate, writes a line when an
attempt fails for a reason other than the last one logged, when a
session ends, and when it connects again after a failure:

    media-screen: the client cannot connect to the broker, and tries again: Network timeout
    media-screen: the connection to the broker ended, and the client connects again: Network timeout
    media-screen: the client connected to the broker again

The managed broker accepts only a client with a certificate from the
signer. Your own program connects in one of two ways:

- **With a certificate.** A pod in the cluster mounts a certificate
  from the signer, as mqtt-operator's guide
  [Connect a client](https://liken.sh/mqtt/docs/guides/connect-a-client/)
  shows.
- **Through a `Bridge`.** A program such as Home Assistant that
  connects to its own broker reads and sends the media topics through
  a `Bridge` of mqtt-operator, which copies topics between that broker
  and the `Broker` of the bus.

The broker has no storage volume, so a broker restart loses the
retained messages. When each program reconnects, it publishes the
retained state that it owns again, and the next status report of each
running `Play` restores the rest. When the operator's write queue is
full, its client drops the publish. On its next pass, the operator
publishes again each `Player` status, key table, and clear that it
dropped. A screen's client keeps the last `panel` request while it has
no session, and sends it at the next one. It never sends a `focus/cycle`
request later, because the press is too old by then.

## The topic base

Every topic starts with a base. The media operator's base is
`liken/media` by default, and the library operator's is `liken/library`.
Each operator passes its base to every pod that it creates, so when you
set another base, all the topics move under it. The pages in this
reference write topics without the base.

## Retained state and events

State topics are retained and event topics are not. The broker keeps
the current value of a state topic and sends it to each new subscriber.
An event topic carries button presses, commands, and requests to move
the focus, and the broker keeps none of them.

An empty retained payload clears a topic. The writer of a retained topic
publishes one when the object that the topic describes is gone. A reader
treats an empty payload as "no value", not as a message. The media
operator ignores an empty payload on a status, availability, panel, or
volume topic, because it publishes those clears itself and the run or
`Player` is already gone.

The operator clears the topics of a `Play` through the finalizer
`media.liken.sh/bus-topics`, so the `Play` stays in the API server until
the operator's client has queued the clears of its `status` and
`availability` topics. Each pass also clears the topics of every run
that has no `Play`, in case a clear never reached the broker.

## The topic names the object

Read the namespace and name from the topic. The [status report of a
`Play`](/docs/reference/plays/#status-1) also carries the UIDs of the
`Play` and its pod, the playback attempt, and a version for the observed
position. When the `Player` returns to idle, its retained status carries
the version in `clock` for the screen client.

## Availability

Retained state stays on the broker after the pod that wrote it is gone,
so a reader must also learn whether the writer is still running. The
playback pod and the `Remote`'s pod each register their `availability`
topic as their MQTT Last Will, with the payload `offline`, and publish
`online` to it after they connect. Both messages are retained. When a
pod dies without disconnecting cleanly, the broker publishes the Last
Will, so a reader does not take the dead pod's state for live state. A
reader of a `Play`'s or a `Remote`'s state also reads its
`availability` topic.

The playback pod adds a space and its pod UID after the word, and puts
the same UID in each status report. The new pod of a run has the same
name as the old pod, and the broker can publish the old pod's Last Will
after the new pod is online. A reader uses the UID to tell the two pods
apart.

## The trees

Each operator publishes its topics under its own base.

| Tree | Owner | What it carries | Page |
|---|---|---|---|
| `liken/media` | the media operator | runs, `Player`s, and controllers, listed in the table below | this page |
| `liken/library` | the library operator | library reports, catalog availability, and play requests | [The library bus](https://liken.sh/library/docs/reference/bus/) |

No device operator connects to the bus. By default, the media operator
writes volume requests to each allocated
[`Sink`](https://liken.sh/audio/docs/reference/sinks/) and reads
back its level. With external control, a
[`PlayerControl`](/docs/reference/playercontrols/) carries volume,
power and input requests to a provider. The provider reports the
level there. The media operator publishes `available: false` on the
volume topic when external control is unavailable.

## The media tree

These are all the topics under `liken/media`. The Writer column
includes the program that clears the topic. The Payload column links to
the resource page that gives the payload.

| Pattern | Writer | Readers | Retained | Payload |
|---|---|---|---|---|
| `plays/{namespace}/{name}/commands` | any program | the playback pod | no | [one named command](/docs/reference/plays/#commands) |
| `plays/{namespace}/{name}/status` | the playback pod, and the operator to clear it | the operator | yes | [the run's status report](/docs/reference/plays/#status-1) |
| `plays/{namespace}/{name}/availability` | the playback pod and its Last Will, and the operator to clear it | the operator | yes | [`online` or `offline`, and the pod's UID](/docs/reference/plays/#availability) |
| `players/{namespace}/{name}/status` | the operator | the idle pod, or a delegate's client | yes | [the `Player`'s name, activity, `Play`, and parts](/docs/reference/players/#status-1) |
| `players/{namespace}/{name}/volume` | the operator | the playback pod, the idle pod or a delegate's client, and the operator | yes | [the level, the muted flag, and which program draws the indicator](/docs/reference/players/#volume) |
| `players/{namespace}/{name}/volume/commands` | any program that is not a remote | the operator | no | [a request for a volume step or a mute](/docs/reference/players/#volumecommands) |
| `players/{namespace}/{name}/panel` | the idle pod, or a delegate's client, and the operator to clear it | the operator | yes | [whether the panel should be on or off](/docs/reference/players/#panel) |
| `players/{namespace}/{name}/power` | the operator | the idle pod, or a delegate's client | no | [a command to wake or sleep the screen](/docs/reference/players/#power) |
| `players/{namespace}/{name}/commands` | the playback pod, and any program that requests the home page | the idle pod or a delegate's client, and the operator | no | [a request for the next `Play`, or for the home page](/docs/reference/players/#commands) |
| `remotes/{namespace}/{name}/events` | the `Remote`'s pod | the playback pod, the idle pod or a delegate's client, and the operator | no | [one key event](/docs/reference/remotes/#events) |
| `remotes/{namespace}/{name}/keys` | the operator | the `Remote`'s pod | yes | [the compiled key table](/docs/reference/remotes/#keys) |
| `remotes/{namespace}/{name}/codes` | the `Remote`'s pod | the operator | yes | [the set of codes the controller declares](/docs/reference/remotes/#codes) |
| `remotes/{namespace}/{name}/availability` | the `Remote`'s pod and its Last Will | the operator | yes | [`online` or `offline`](/docs/reference/remotes/#availability) |
| `remotes/{namespace}/{name}/focus` | the operator | the playback pod, the idle pod or a delegate's client, and the operator | yes | [the name of a `Player`, or empty](/docs/reference/remotes/#focus-and-focuscycle) |
| `remotes/{namespace}/{name}/focus/cycle` | the program that has the `Remote`'s focus | the operator | no | [empty](/docs/reference/remotes/#focus-and-focuscycle) |

The playback pod publishes two requests on the `players` commands
topic. It publishes `play-next` when a person accepts the up-next offer
on the scrubber, and the client that created the `Play` creates the next
`Play`. It publishes `home` when a person presses home during a film,
just before the `Play` ends, and the program that draws the idle
screen treats it as a press of the home key. Any other program can
publish `home` there too. The operator then asks an external provider
to show the `Player`, as it does for a remote's home key.

In this table, "the playback pod" means its command sidecar, which is
the only container of the pod that connects to the bus. "The idle pod"
is the idle screen client that the media operator ships. A delegate's
client, under
[another controller](/docs/guides/handing-the-idle-screen-to-another-controller/),
reads and writes the same `players` and `remotes` topics from
`status.idle.bus`.

## What the operator reads

The operator subscribes to these topic filters.

| Filter | What the operator does with it |
|---|---|
| `plays/+/+/status` | copies each report from the run's current pod into the `Play`'s status |
| `plays/+/+/availability` | accepts a retained report only while the run's current pod is online |
| `remotes/+/+/focus` | after a restart, reads back the focus marks it published, and publishes only a mark that a restarted broker lost |
| `remotes/+/+/focus/cycle` | moves the mark to the next bound `Player` |
| `remotes/+/+/events` | Sets the focused player's `spec.power` for a power key or a press that wakes the player. Other presses ask an external provider to select the input if needed. Home always asks to show the player. Volume keys also change the volume. |
| `remotes/+/+/availability` | accepts the declared codes only while the `Remote`'s pod is online |
| `remotes/+/+/codes` | subtracts the declared codes from the key table and reports the result in `status.unbound` |
| `players/+/+/panel` | overrides the screen's `Display` to match the requested panel state |
| `players/+/+/volume` | reads back the levels it published, so after a restart it does not publish a level that the broker already has |
| `players/+/+/volume/commands` | changes the volume, the same as a volume key |
| `players/+/+/commands` | asks the external provider to show the `Player` when a `home` request names no `Remote` |

Most key presses never pass through the operator. A key event goes from
the `Remote`'s pod directly to the playback pod or the idle client, and
only the program that has the `Remote`'s focus acts on it. So a
controller keeps working while the operator is down. The volume keys,
the power keys, and the input requests are the exceptions, because the
operator acts on them through the `Player`, the `PlayerControl`, or the
`Sink`. They do nothing while no operator replica is the leader.
