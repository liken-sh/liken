# The broker is not ready to share

Open problem. The bus is a `Broker` of mqtt-operator, which
`MEDIA_BROKER` names, and `deploy/broker.yaml` declares as `bus` in
`liken-system`. The operator passes the `Broker`'s `status.address` to
every pod it creates, with the topic base from `MEDIA_TOPIC_BASE`,
which defaults to `liken/media` (`media-operator/busbroker.go`,
`wire.go`). Since mqtt-operator plan 03, each client of a managed
`Broker` presents a certificate from the signer `mqtt.liken.sh/client`,
and a `Broker` can name an external broker, or reach one through a
`Bridge`. What a shared broker still needs is a topic base for each
cluster and access rules for each topic.

## Who connects

Root
[plan 77](../../../plans/completed/77-the-media-bus-stops-at-media-operator.md)
made the bus part of the media domain. `media-operator`, the pods it
starts (the remote readers, the playback sidecars, and the idle
screen clients), and library-operator's screens connect to it.
`library-operator` connects too, with its catalog pods, its fact
workers, its Jellyfin pod, and its backfill. The `library-operator`
`Deployment` names the `Broker` in `LIBRARY_BROKER`
(`library-operator/deploy/operator.yaml`). The operator reads
`status.address` and refuses to start if the `Deployment` sets
`LIBRARY_BUS_ADDRESS` (`operatorprocess.go`). The library topics
default to `liken/library` on the same broker. No device operator
connects. `equipment-operator` lost its MQTT client, and the
volume, power, input, and screen asks reach the `Receiver` and the
`Television` as status fields that `media-operator` writes. So the
set of clients that a credential or an ACL must cover is smaller than
it was, and every one of them is a media or a library component.

## Why a home wants a shared broker

Many homes already run a broker. Home Assistant's MQTT integration
needs one, and so does zigbee2mqtt, so a house with either already runs
Mosquitto or EMQX before `liken` is installed. For that house, the
operator should use the existing broker and not add another. The media
entities the operator could publish belong on the broker Home
Assistant already reads, which is the prerequisite of
[the player is not a Home Assistant
entity](the-player-is-not-a-home-assistant-entity.md).

## The work, in order

1. **Credentials.** Built by mqtt-operator plan 03. A client of a
   managed `Broker` presents a pod certificate, whose name is
   `system:serviceaccount:<namespace>:<serviceaccount>`. For an external
   `Broker`, the client presents the same certificate when the address
   starts with `mqtts://`. An `mqtt://` address uses plain MQTT
   (`busaddress.go`). A broker that needs a password is reached
   through a `Bridge`.
2. **An external broker in place of the in-cluster `bus`.** Built by
   mqtt-operator plan 03. A `Broker` with `spec.external` names a
   broker that mqtt-operator does not run, and `MEDIA_BROKER` can name
   that `Broker`.
3. **A topic base with the cluster's name.** Two `liken` clusters that
   publish under the same base both write a `Play` named `film` in
   namespace `default` to `liken/media/plays/default/film/status`, and
   each operator reads the other's reports as its own. A shared broker
   needs a base such as `liken/<cluster>/media`, so each cluster owns a
   subtree. `MEDIA_TOPIC_BASE` already accepts that base. Undecided:
   whether the operator reads the name from the `Cluster` resource or
   leaves the whole base to whoever sets it. The default stays
   `liken/media`, because a cluster name baked into every topic would
   move every topic, and every Home Assistant discovery config, on the
   day the name is added.
4. **Per-topic access control.** Any client that connects can publish
   to any topic and subscribe to any topic. Nothing checks that a
   remote reader publishes only its own events, that a command on a
   `Play`'s commands topic came from a bound remote, or that the key
   table on a `Remote`'s `keys` topic came from the operator. The
   playback pod decodes media from the network, which makes it the
   least trusted process in the system, and for that reason it holds
   no Kubernetes API credential. It is still on the bus, so a
   compromised playback pod can command any other `Play`, publish a
   false key table, or forge a remote's events. A fix uses broker ACLs
   with one credential for each role:
   * a remote reader publishes only its own events topic, and reads
     only its own `keys` topic;
   * a command sidecar reads its own `Play`'s commands topic and
     publishes only its own status;
   * the operator publishes the key tables and the focus marks, and
     reads status.

For a single home cluster on its own in-cluster broker, none of this
is needed: every workload is one the owner installed, and one cluster
has one publisher per topic. The work starts when a cluster shares a
broker with another system or another cluster, or runs a workload its
owner does not trust, whichever comes first.
