# 02, Bridges

Proposed on 2026-12-04. Built on 2026-12-04. The drill on the `lab`
fleet has not run. A run of `eclipse-mosquitto:2.1.4-alpine` in Docker
checked the configuration that the operator writes, and "As built"
below records what it showed and where the design changed.

On 2026-12-04 the reloader became a script in the Mosquitto image,
and plan 01 records why. The sections below describe the reloader
in the operator's image, as it was built for this plan.

On 2026-12-04 [plan 04](04-bridge-reloads-that-end-several-bridges.md)
moved every `Bridge` of a `Broker` into one key, `bridges.conf`, of
the `Secret`, and Mosquitto now reads a copy of that file. When one
change would end two or more bridges, the reloader restarts Mosquitto
in place of a SIGHUP, because Mosquitto 2.1.4 skips one of them. The
sections below describe one file `<bridge>.conf` for each `Bridge`,
read through `include_dir /mosquitto/bridges`, as it was built for
this plan. The drill of plan 04 also showed that a renamed bridge's
old state topic keeps its retained `1` in Mosquitto 2.1.4, and not
the `0` that "The state topic names the connection" below records.

On 2026-12-04 [plan 05](../05-bridge-state-across-reloads-and-restarts.md)
ended each new connection name with a digest of the `Secret`'s
`resourceVersion` too, so that no name comes back with the retained
`1` of an earlier connection. It also reads a `0` before the first
`1` as `Connecting`.

[Plan 01](01-brokers-and-client-certificates.md) builds the
`Broker` kind and its client certificates. This plan builds the
`Bridge` kind. [Plan 03](03-liken-s-clients-on-a-broker.md) connects
`liken`'s own clients to a `Broker`, and it needs this plan first,
because a cluster that moves media onto a managed `Broker` keeps its
outside consumers, such as Home Assistant, through a `Bridge`.

## The problem

Each domain has its own `Broker`, so the messages of one domain do not
reach a client of another broker. Home Assistant accepts one MQTT
integration, so it reads one broker, and that broker is usually one
that the cluster's owner already runs for Home Assistant and
Zigbee2MQTT. Today a cluster that wants Home Assistant to see its
Players points `media-operator` at that broker, and every media client
then connects in plaintext with no name.

Mosquitto has a bridge of its own: a broker opens a client connection
to a second broker and copies the topics that its configuration
names, in each direction. `liken` uses it, and does not write a bridge
of its own.

## The `Bridge` kind

A `Bridge` in `mqtt.liken.sh/v1alpha1` is namespaced. It connects a
managed `Broker`, the local end, to a second `Broker`, the remote end,
which can be managed or external. Mosquitto runs the bridge inside the
local end's pod, so the local end is always a managed `Broker`, and
the `Bridge` is in the local end's namespace. The words "local" and
"remote" are Mosquitto's, and they match the prefixes of its `topic`
line.

```yaml
apiVersion: mqtt.liken.sh/v1alpha1
kind: Bridge
metadata:
  name: home-assistant
  namespace: liken-system
spec:
  local:
    brokerName: bus
  remote:
    brokerName: home-assistant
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

- **`spec.local.brokerName`**: a managed `Broker` in the `Bridge`'s
  namespace.
- **`spec.remote.brokerName`** and **`spec.remote.namespace`**: the
  other `Broker`. The namespace is the `Bridge`'s namespace by
  default. A managed remote end can be in another namespace, because
  any pod with a client certificate can already connect to a managed
  broker, and a bridge gets no access that a client does not have. An
  external remote end must be in the `Bridge`'s namespace, because the
  bridge sends the external `Broker`'s credentials to its address, and
  a person who can create a `Bridge` in one namespace must not be able
  to use the credentials of another namespace.
- **`spec.topics`**: at least one entry. Each entry becomes one
  Mosquitto `topic` line, `topic <pattern> <direction> <qos>
  <localPrefix> <remotePrefix>`.
  - **`pattern`**: an MQTT topic filter, required. Mosquitto adds each
    prefix to the pattern, so the local topic is `localPrefix` +
    `pattern` and the remote topic is `remotePrefix` + `pattern`.
  - **`direction`**: `Out` copies from the local end to the remote
    end, `In` copies from the remote end to the local end, and `Both`
    copies each way. `Out` is the default.
  - **`qos`**: 0, 1, or 2, and 0 by default. It is the highest QoS
    that the bridge uses for the topic.
  - **`localPrefix`** and **`remotePrefix`**: empty by default.
  - CEL rules refuse a space, a control character, a `"`, a `#` that
    is not the last level, and a `+` or `#` that is not a whole level
    in a pattern, and a space, a control character, a `"`, a `+`, or a
    `#` in a prefix, because each value is written into a
    configuration file.

The status has `observedGeneration`, `clientID`, and the condition
`Connected`. `clientID` is the client identifier that the bridge sends
to the remote end, `<namespace>.<name>.<first 8 characters of the
Bridge's UID>`. The identifier is stable for the life of the `Bridge`,
so an external broker's access rules can name it, and the UID keeps
two clusters with the same namespace and name from taking each other's
session on one broker. Printer columns show the local end, the remote
end, and `Connected`.

### The `Connected` condition

| Status | Reason | When |
|---|---|---|
| `True` | `Connected` | Mosquitto reports the bridge's connection open. |
| `False` | `Disconnected` | Mosquitto reports the connection closed. |
| `Unknown` | `Connecting` | Mosquitto has reported nothing yet for this configuration. |
| `Unknown` | `StateUnavailable` | The operator's connection to the local end is closed. |
| `False` | `LocalNotManaged` | The local `Broker` is external or does not exist. |
| `False` | `RemoteUnavailable` | The remote `Broker` does not exist, or its status has no address. |
| `False` | `RemoteNotAllowed` | The remote `Broker` is external and in another namespace. |
| `False` | `RemoteIsLocal` | The remote `Broker` is the local `Broker`, or is at its address. |
| `False` | `Loop` | An older `Bridge` between the same two managed `Broker`s copies an overlapping topic the other way. |
| `False` | `CredentialsUnavailable` | The external remote's credentials `Secret` is missing, or its label `mqtt.liken.sh/broker` does not name the remote `Broker`. |
| `False` | `CertificateAuthorityUnavailable` | The external remote's CA `ConfigMap` or key is missing. |
| `False` | `SettingRefused` | A value of the `Bridge` cannot go into Mosquitto's configuration, for an object that bypassed the CRD's validation. |

Each transition posts one `Event` through `kubernetes/events`.
Mosquitto does not publish the reason that a connection attempt
failed, so the message of `Connecting` and `Disconnected` tells the
reader to read the log of the local end's `mosquitto` container.

Mosquitto publishes the state of each bridge as a retained message on
the bridge's `notification_topic`: `1` when the connection opens and
`0` when it closes. The operator sets that topic to
`$SYS/broker/bridges/<connection name>/state`, so the topic names
the configuration that the message is about. The topic of the last
configuration keeps its last retained state, which is `1` in
Mosquitto 2.1.4, and the operator ignores it. The operator keeps one MQTT connection
to each managed `Broker` that has at least one `Bridge`, and
subscribes to `$SYS/broker/bridges/+/state`. The message is
retained, so the subscription delivers the current state first, and
then each change. The operator does not read the state on a timer.
The connection uses the keep alive and the reconnection backoff of
the connection to an external `Broker` in plan 01.

The operator presents a client certificate on that connection. It
signs the certificate for itself in memory from the CA, for its own
identity `system:serviceaccount:liken-system:mqtt-operator`, because
a `podCertificate` volume in the operator's own pod would wait for a
signature that only the running operator can make.

## How the operator configures a bridge

The operator writes every `Bridge` of a local `Broker` into one
`Secret`, `<broker>-bridges`, in the `Broker`'s namespace, owned by
the `Broker`. It contains one file `<bridge>.conf` for each `Bridge`,
and one file `<bridge>-ca.crt` for each external remote end that
names a CA. It is a `Secret` and not a `ConfigMap`, because Mosquitto
reads the remote end's password from the bridge's configuration file.

The broker's pod mounts the `Secret` as a directory at
`/mosquitto/bridges`, and `mosquitto.conf` has the line `include_dir
/mosquitto/bridges`. The digest of the `Secret` is not in the
annotation `mqtt.liken.sh/configuration` of the pod template, so a
change to a `Bridge` does not replace the broker's pod. The kubelet
writes a changed `Secret` into the volume by renaming the volume's
`..data` link. The reloader watches this directory as well as the
certificate's directory, and sends Mosquitto a SIGHUP after each
rename.

Each `<bridge>.conf` contains:

- `connection <bridge>-<digest>`, where the digest is a short hash of
  the rest of the file, with the password replaced by the UID and
  `resourceVersion` of its `Secret`. The reason is in "Reloads" below.
- `notification_topic $SYS/broker/bridges/<connection name>/state`.
- `address <host>:<port>` from the remote `Broker`'s `status.address`.
- `remote_clientid <clientID>`, so the remote broker sees an
  identifier that does not depend on the pod's name.
- `local_clientid local.<clientID>.<random>`, the identifier of the
  bridge's client on the local broker. "As built" says why.
- `bridge_protocol_version mqttv50`. In MQTT 5 the bridge subscribes
  with "no local" and "retain as published", so a message does not
  come back on a `Both` topic, and a retained message stays retained
  on the other end.
- `notifications_local_only true`, so the bridge does not publish its
  state message on the remote end.
- For an `mqtts://` remote end: `bridge_certfile` and `bridge_keyfile`,
  the broker pod's own certificate and key, and `bridge_cafile`. The
  certificate from plan 01 has the client usage, so the bridge's
  identity is the local `Broker`'s `ServiceAccount`. For a managed
  remote end, the CA file is the signer's bundle that the pod already
  mounts. For an external remote end, it is `<bridge>-ca.crt`, copied
  from the external `Broker`'s `certificateAuthority`. An external
  remote end that names no CA gets `bridge_tls_use_os_certs true`,
  because Mosquitto uses TLS on a bridge only when the bridge names
  its CAs.
- For an external remote end with `credentialsSecretName`:
  `remote_username` and `remote_password` from that `Secret`, under the
  label rule of plan 01.
- One `topic` line for each entry of `spec.topics`.

The operator watches each `Bridge`, the `Broker`s at both ends, and the
`Secret`s and `ConfigMap`s that an external remote end names, so a
change to any of them writes the `Secret` again.

### Reloads

Mosquitto 2.1.4 applies bridges on SIGHUP. The "Configuring Bridges"
section of `mosquitto.conf(5)` says "Reloaded on reload signal", and
`bridge__reload()` in `src/bridge.c` runs from the reload handler in
`src/signals.c`. On each reload, Mosquitto:

- stops each bridge whose `connection` name is no longer in the
  configuration,
- starts each bridge whose name is new,
- leaves each bridge whose name it already runs connected. With the
  default `bridge_reload_type lazy`, Mosquitto applies the new
  settings of that bridge only when its connection closes and opens
  again (`reload_if_needed()` in `src/bridge.c`). With `immediate`, it
  closes and opens the connection on every reload, also when nothing
  changed.

The listeners and their clients stay connected through a reload. A
run of two `eclipse-mosquitto:2.1.4-alpine` brokers on 2026-12-04
showed each behavior: a changed `topic` line under the same name was
not applied while the bridge stayed connected; a new name stopped the
old bridge and started the new one; `immediate` reconnected the bridge
on a SIGHUP with no change; and adding a second bridge did not
disconnect the first.

The reloader sends a SIGHUP after each renewal of the broker's
certificate, so `immediate` would reconnect every bridge at each
renewal. So the operator keeps the default `lazy`, and puts the digest
of the bridge's settings in its `connection` name. A changed `Bridge`
gets a new name, and Mosquitto replaces only that bridge. An unchanged
bridge stays connected, and its next reconnection reads the renewed
certificate, because Mosquitto creates the bridge's TLS context again
when it reconnects after a reload. A TLS connection that is open does
not check the certificate again, so a bridge that stays connected
past the expiry of its certificate keeps working.

A new bridge waits for Mosquitto's reconnection backoff before it
connects. In the run above, the wait was 5 to 8 seconds, so a changed
`Bridge` copies no message for that time.

### TLS to an external remote end

Mosquitto's OpenSSL reads the `openssl.cnf` of plan 01 for every TLS
connection in the process, the bridge's too. So a bridge to an
`mqtts://` broker uses the local `Broker`'s `spec.tls.keyExchangeGroups`
and `spec.tls.minimumVersion`. A remote broker whose OpenSSL has no
ML-KEM refuses the handshake, until the owner adds a classical group
to the local `Broker`, which also lets the local listener accept that
group. The troubleshooting guide says so.

## Moving media off a shared broker

A cluster can point media at a broker that it runs for Home
Assistant. In plan 03 that broker is an external `Broker`, and the
media clients connect to it in plaintext. The owner moves media onto
the managed `Broker` `bus` that `media-operator`'s base declares, and
keeps Home Assistant's view with a `Bridge`:

1. Declare the shared broker as an external `Broker` in the namespace
   of `bus`, with a credentials `Secret` if it requires a password.
2. Declare a `Bridge` with `local.brokerName: bus` and
   `remote.brokerName` naming that `Broker`, with the topics that the
   outside consumers read and send.
3. Set `media-operator` and `library-operator` to the `Broker` `bus`,
   as plan 03 describes. Their clients move to the managed broker, and
   the bridge copies the named topics.

The topics that the manuals document for an outside program are:

| Direction | Topic, under `liken/media/` | Reference |
|---|---|---|
| `Out` | `players/+/+/status` | `media-operator` `players.md` |
| `Out` | `players/+/+/volume` | `media-operator` `players.md` |
| `Out` | `plays/+/+/status` | `media-operator` `plays.md` |
| `Out` | `plays/+/+/availability` | `media-operator` `plays.md` |
| `Out` | `remotes/+/+/availability` | `media-operator` `remotes.md` |
| `In` | `plays/+/+/commands` | `media-operator` `plays.md` |
| `In` | `players/+/+/commands` | `media-operator` `players.md` |
| `In` | `players/+/+/volume/commands` | `media-operator` `players.md` |
| `In` | `players/+/+/play`, under `liken/library/` | `library-operator` `bus.md` |

The other topics in the reference pages of the bus, such as a
`Remote`'s keys and a panel request, are between `liken`'s own pods,
and an outside program has no reason to read them. A `Bridge` that
names only the topics above keeps them on the managed broker.

## Decisions

- **Home Assistant discovery is not in this plan.** Home Assistant's
  MQTT discovery has no `media_player` platform. The MQTT integration's
  page lists the platforms that discovery supports, such as `sensor`,
  `switch`, `select`, and `button`, and `media_player` is not one of
  them. A Player can appear in Home Assistant as a set of those
  entities, or through a custom integration. Each is a design for
  `media-operator`, and the `Bridge` carries the topics of either.
- **There is no adoption of a running Mosquitto.** A client names a
  `Broker`, so the owner moves clients to a new managed `Broker` by a
  change of that name, as the steps above show. A broker that Home
  Assistant and Zigbee2MQTT use has password files and plaintext
  devices that a managed `Broker` does not configure, so it stays an
  external `Broker`, and a `Bridge` connects it.
- **A `Bridge` is a kind, not a field of a `Broker`.** It is a relation
  between two brokers, and a list of `Bridge`s shows which domains
  exchange messages.
- **The protocol version is not a field.** MQTT 5 gives "no local" and
  "retain as published". Mosquitto 2.0 and newer support MQTT 5, and a
  field can be added when a broker needs 3.1.1.
- **The bridge's identity is the local broker's `ServiceAccount`.** A
  second `podCertificate` volume in the same pod gets the same
  identity, because the signer takes the identity from the pod.

## How the work will be proved

The tests run in synctest bubbles against `kubernetes/apiservertest`,
with fake brokers on `net.Pipe`, as in plan 01. They cover the
rendered `<bridge>.conf` for a managed and an external remote end, a
new digest when a topic changes and the same digest when nothing
changes, each reason of `Connected`, a state message on a fake broker
that moves the condition, the refusal of an external remote end in
another namespace, a credentials `Secret` without the label, and a
pod template whose annotation does not change when a `Bridge` changes.
The reloader's test adds a second watched directory. A test fails
when the namespace check of an external remote end is removed.

On the `lab` fleet, a drill declares two managed `Broker`s and a
`Bridge`, publishes on each side with `mosquitto_pub`, edits the
`Bridge`, and watches `Connected` and the copied messages.

## The manual

- Bridge two brokers, in the cluster or outside it, with the topic
  table of "Moving media off a shared broker".
- Troubleshoot a bridge: `Connected`, the `mosquitto` container's log,
  and the key exchange groups of an external remote end.
- The reference page of `Bridge`, from the CRD's descriptions.

## As built

The design above is built as written, with the changes below. Each
one was found while building, and the text above is corrected where
it stated the old design.

### `per_listener_settings` is gone

Plan 01's `mosquitto.conf` set `per_listener_settings true`, so that
`allow_anonymous` applied to each listener on its own. With that
setting, Mosquitto 2.1.4 does not deliver a bridge's state message to
a local subscriber, on the default topic or on a custom
`notification_topic`, and `local_username` does not change it. The
bridge still copies messages. With the setting off, the state message
arrives, retained. So the operator writes a global `allow_anonymous`,
which is `true` only when `spec.plaintextPort` is set. The mutual TLS
listener has `require_certificate true` and
`use_identity_as_username true`, so a client with no certificate
fails the TLS handshake on that listener in either case. The Docker
run showed both: a client with a certificate was named by its common
name, and a client without one was refused in the handshake.

### The state topic names the connection

Plan 02 put the state on `$SYS/broker/connection/<clientID>/state`.
The client identifier does not change when the `Bridge` changes, so a
retained `1` from the last configuration would say that the new one is
connected. The operator sets `notification_topic` to the topic of the
connection name, which contains the digest. After a reload in the
Docker run, the old topic showed `0` and the new topic showed `1`.

### The state is under `$SYS/broker/bridges/`

The operator first set the state topic to
`$SYS/broker/connection/<connection name>/state`. An adversarial
review found that any client of the local broker could publish a
retained `1` there and make a `Bridge` read `Connected`. Mosquitto
2.1.4 refuses a client's publish to every topic under `$SYS` except
`$SYS/broker/connection/+/state`, which it leaves open for the state
of a bridge from another broker (`acl__check_dollar` in
`src/plugin_acl_check.c`). The rule applies to an anonymous client of
a plaintext listener too, and it needs no ACL file. So the state topic
is now `$SYS/broker/bridges/<connection name>/state`.

Mosquitto also checks the publisher of a retained message again before
it delivers the message to a new subscriber, while
`check_retain_source` is `true`, its default. The publisher of a
bridge's state is the bridge's local client, and the check applies the
`$SYS` rule to it, so the retained state under `$SYS/broker/bridges/`
reached no subscriber. `mosquitto.conf` sets `check_retain_source
false`. The check protects against a publisher whose ACL changed after
it published, and a managed broker has no ACL.

A run of one `eclipse-mosquitto:2.1.4-alpine` container on 2026-12-04,
with a bridge from one listener to another, showed each fact. A
client's retained `1` on `$SYS/broker/connection/fake/state` was
stored and delivered. A client's publish under
`$SYS/broker/bridges/` got the reason code 135, "not authorized", and
nothing was stored. The bridge's state under `$SYS/broker/bridges/`
reached a subscriber that was connected when it was published, and
reached a new subscriber only with `check_retain_source false`.

A topic of a `Bridge` that copies `In` or `Both` writes on the local
end as the bridge, and Mosquitto checks no ACL for a bridge. So the
CRD and the operator refuse such a topic when its local topic is under
`$SYS`.

### The digest covers no password

The digest of the connection name first covered the whole file, with
`remote_password`. The name is public: it is in the topic of the
bridge's state, which each client of the local broker can read, and in
the message of `Connected`. So a person who read it could test guesses
of the password offline, one SHA-256 for each guess. The digest now
covers the UID and `resourceVersion` of the credentials `Secret` in
place of the password. A new password is a write of the `Secret`, so
it still gives the bridge a new name, and Mosquitto applies it at the
next reload.

### Client identifiers that no client knows

When a client connects with the identifier of a client that is
connected, Mosquitto 2.1.4 disconnects the first one
(`connect__on_authorised` in `src/handle_connect.c` checks no
username). An adversarial review found that a client of the local
broker could disconnect a bridge by connecting as
`local.<status.clientID>`, Mosquitto's default identifier of the
bridge's local client, and the operator's state connection by
connecting as `mqtt-operator`. The run of 2026-12-04 showed the first:
the bridge's state went to `0` and the bridge connected again after
its backoff.

Mosquitto has no setting that ties an identifier to a certificate. An
ACL, in an `acl_file` or a pattern with `%c`, decides which topics a
client may use, not which identifier. `use_username_as_clientid` would
give every pod of one `ServiceAccount` the same identifier, so the
pods would disconnect each other. So the identifiers are ones that no
client can know. The operator's state connection is
`mqtt-operator-<128 random bits>`, new for each elected copy. Each
bridge has `local_clientid local.<clientID>.<128 random bits>`. The
operator makes the random part when the `Bridge`'s file has none, and
reads it back from the `Secret` `<broker>-bridges` after that, so it
stays the same for the life of the `Bridge`. The digest of the
connection name does not cover it. A client can still take the
identifier of any other client whose identifier it knows, such as a
`liken` pod's, and the manual says so.

### TLS to an external remote end with no CA

The plan did not cover an `mqtts://` external `Broker` that names no
CA. Mosquitto uses TLS on a bridge only when it has `bridge_cafile`,
`bridge_capath`, or `bridge_tls_use_os_certs`. The operator writes
`bridge_tls_use_os_certs true`, so the bridge checks the remote
broker against the CAs of the Mosquitto image, as the operator's own
connection checks it against the CAs of its image.

### Bridges that loop

The plan did not cover a cycle. A bridge copies each message that
matches its topics, also one that another bridge copied, and Mosquitto
marks no message as copied. An adversarial review declared a `Bridge`
whose remote end was its own local `Broker`, and one message became
about 193,000 copies in 2.5 seconds. A second run of one
`eclipse-mosquitto:2.1.4-alpine` container on 2026-12-04, with a
bridge from one of its listeners to the other, delivered 275,431
copies of one message to one subscriber in about 2.5 seconds. So `Connected` has two more
reasons. `RemoteIsLocal` refuses a `Bridge` whose remote end is the
local `Broker`, or an external `Broker` at the local `Broker`'s
address. `Loop` refuses the later of two `Bridge`s between the same
two managed `Broker`s when a topic that one copies from A to B
overlaps, on both brokers, a topic that the other copies from B to A.
The earlier `Bridge` is the one with the older `creationTimestamp`,
then the first by namespace and name, so each pass refuses the same
one. The check compares the topic filters with their prefixes, so it
can refuse a pair whose prefixes would map a topic somewhere that the
other does not copy. A single `Bridge` with a `Both` topic does not
loop, because MQTT 5's no local option keeps the bridge's own copies
from coming back. The operator does not look for a cycle of three or
more `Broker`s, or one through an external broker, whose own bridges
it cannot read, and the Bridge guide tells the owner to avoid them.

### `SettingRefused`

`Connected` has the reason `SettingRefused` for a value that cannot
go into the configuration. The CRD refuses each such value, so the
reason shows only for an object that bypassed its validation.

### The watches

The operator watches each CA `ConfigMap` that an external `Broker`
names, by its name, with `informer.WatchOne`, and starts and stops
those watches as the `Broker`s change. A `ConfigMap` has no label to
select it by, and a watch of every `ConfigMap` in the cluster would
hold all of them in memory. It watches the `Secret`s with the label
`mqtt.liken.sh/broker`, which selects each credentials `Secret` that
the operator may use and each `Secret` `<broker>-bridges`. Until the
watch of a `ConfigMap` has read it, the operator does not write the
local `Broker`'s `Secret`, because a write without that bridge would
stop it.

### The `Secret` of bridges

Each managed `Broker` has the `Secret` `<broker>-bridges`, also when
no `Bridge` names it, because the pod mounts it, and a pod with a
missing `Secret` volume does not start.

### Tests

The tests cover each item of "How the work will be proved", in
`bridgeconfig_test.go`, `bridgereasons_test.go`,
`bridgestate_test.go`, `bridgecrd_test.go`, `bridgetopic_test.go`,
and `reload_test.go`. The fake local broker in `bridgestate_test.go`
serves TLS with a certificate from the operator's CA, requires a
client certificate, and sends retained state messages before or after
the `SUBACK`. A mutation of each behavior made a named test fail.
