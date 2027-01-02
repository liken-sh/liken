---
title: The library bus
weight: 50
toc: true
---

# The library bus

No pod this operator creates holds an API credential. Every fact a
scanner records about a library, every choice a person makes on a
screen, and every position the progress store records reaches the
operator over the bus. The bus is the `Broker` that `LIBRARY_BROKER`
names, `liken-system/bus` by default, and this page is the contract of
this operator's tree on it: every topic, who writes it, who reads it,
and the shape of each payload. A media browser of another make that
publishes a play request gets the same service the project's browser
gets.

## Connecting

Each pod that the operator creates and that connects to the broker
finds the `Broker`'s `status.address` in `LIBRARY_BUS_ADDRESS`, or in
`MEDIA_BUS_ADDRESS` for the media browser. The value is an `mqtt://` or
`mqtts://` URL, and a client refuses any other value. For an
`mqtts://` address, the pod also has these files, and your program can
read the same ones in a pod of its own:

* `/var/run/mqtt/certificate/credentialbundle.pem`, the client's key
  and certificate, which the kubelet requests from the signer
  `mqtt.liken.sh/client` and renews. The file is the `podCertificate`
  projection's credential bundle: a `PRIVATE KEY` block, then the
  `CERTIFICATE` blocks of the chain. Read the file again at each
  connection, because a renewal replaces it with a new key. The key
  and the certificate are in one file so that one read gets a key and
  the certificate issued for it.
* `/var/run/mqtt/trust/ca.crt`, the CA of the broker's certificate,
  from the `ClusterTrustBundle` that the `Broker`'s
  `status.trustBundle` selects. A `Broker` with no trust bundle gives
  the pod no `/var/run/mqtt/trust` directory, and the client checks the
  broker against the CAs of its image. When the directory exists, the
  client trusts only the CA in it, and a `ca.crt` that it cannot read
  fails the connection.

The pod runs as the `ServiceAccount` `library-client`, which may use
the signer through a `RoleBinding` to `mqtt-operator`'s `ClusterRole`
`mqtt-client`. The operator creates both in the namespace. The
operator's own client presents the same certificate from its own
`Deployment`, and reads the broker's CA through the API server.

The operator and each of its pods except the media browser connect
with the same Go client. A client that keeps its connection open
dials again when the connection ends. After a failed attempt it waits a second, and the wait
doubles after each failure up to 30 seconds. A random part shortens
each wait by up to half, so the clients of a cluster do not all dial
at the same moment after the broker restarts.

Each attempt has a limit. A client in Rust, such as the media browser,
has one limit for the TCP connect, the TLS handshake, and the `CONNACK`
together: 3 seconds for the first attempt after a session, 5 seconds for
the second, and 10 seconds for each later one. The longer limits are for
a slow machine or a slow link. In a client in Go, such as the operator,
a TCP connect that nothing answers ends after 5 seconds, and an attempt
that reaches the broker and gets no `CONNACK` ends after about a minute
at most.

A broker pod that is alive answers the connect in milliseconds. When the
broker's pod is replaced, a dial can go to the old pod's address before
kube-proxy removes it, and no answer comes. The limit ends that dial,
and the next dial goes to the new pod. When the operator loses its Lease
or shuts down while its client waits for a `CONNACK`, the client closes
the connection at once.

A client sends a `PINGREQ` on a connection that is quiet, and it closes
the connection and dials again when the broker does not answer. So a
client notices a broker whose node lost power within about a minute.

When a client cannot connect, its container writes a line with the
reason. It writes another line when the reason changes, and one when
it connects again, but no line for a retry with the same reason:

    library.liken.sh: the MQTT client "report/media/media" cannot connect to the broker, and tries again: reading the CONNACK: remote error: tls: unknown certificate authority
    library.liken.sh: the MQTT client "report/media/media" connected to the broker again

Under TLS 1.3, a broker sends its refusal of a client certificate after
the handshake, so the reason is the read of the `CONNACK`.

The media browser's client, from the `media-screen` crate, writes its
lines by the same rule, and writes one when a session ends:

    media-screen: the client cannot connect to the broker, and tries again: Network timeout
    media-screen: the connection to the broker ended, and the client connects again: Network timeout
    media-screen: the client connected to the broker again

One broker serves every namespace, so each client's MQTT client
identifier contains its role, the namespace, and the name of the
object that it serves, joined with slashes. No Kubernetes name
contains a slash, so two objects of one name in two namespaces never
share an identifier. The broker's log shows these identifiers:

| Client | Identifier |
| --- | --- |
| The operator | `operator/<namespace>/library-operator`, and `operator/<namespace>/library-operator-sweep` for the session that clears work lists |
| The reporter of the namespace's catalog | `report/<namespace>/<catalog>`, and `report/<namespace>/<catalog>-retained` for the session that reads a retained report |
| The progress recorder | `progress/<namespace>/<catalog>` |
| The Jellyfin pod | `jellyfin/<namespace>/<catalog>` |
| The Jellyfin backfill `Job` | `jellyfin-backfill/<namespace>/<catalog>` |
| A library `Job`'s close container | `close/<namespace>/<job>-<fact>` |
| A fact worker's pod | `worker/<namespace>/<job>-<fact>-<index>` |
| The end-titles `Job`s | `titles-fit/<namespace>/<job>` and `titles-place/<namespace>/<job>` |
| The media browser | `media-browser/<namespace>/<pod>`, with the namespace from `POD_NAMESPACE`, which the screen pod sets from the downward API |

The operator's identifier names its `Deployment` and not its pod, so
every copy of the operator connects under one identifier, and the
Lease decides which copy holds the session. When two clients connect
with one identifier, the broker closes the older session and publishes
its will, and the two clients take the session from each other again
and again. A program of your own that connects to the bus uses an
identifier of the same form, with a role of its own.

Of the copies of the stores, only the first connects: the first copy of
the catalog runs the reporter, and the first copy of the progress store
runs the recorder. When the address changes, the operator replaces the
pods that connect and run for a long time, which are those two copies,
the screens, and the Jellyfin pod, so they connect to the new address.
A `Job` keeps the address it started with until it ends.

While the `Broker` does not exist or has no address, the operator
creates no pod that connects. The pods that run keep running. When the
first copy of a store is missing, or the kubelet ended it, the operator
starts it without its reporter or its recorder, so the namespace keeps
a copy of each store. When the `Broker` has an address again, the
operator replaces that copy with the whole copy.

## The topic base

Every topic extends one base, `liken/library` by default. The
operator reads the base from `LIBRARY_TOPIC_BASE` and passes it to
every pod it creates, so the whole tree moves together when a cluster
chooses another base. `media-operator`'s tree extends `liken/media`,
so the two operators' trees stay disjoint on the same broker. This page
writes topics without the base.

The rules that shape the tree are `media-operator`'s, and
[The media bus](https://liken.sh/media/docs/reference/bus/) states
them: state is retained and events are not, the topic names the object
and the payload does not, and a writer that leaves retained state
behind names an `availability` topic as its MQTT Last Will. This tree
follows the same three rules, with one exception:
[who is watching](#who-is-watching) names no Last Will, because that
answer is meant to outlive the process that wrote it.

## The topics

| Topic | Writer | Readers | Retained | Payload |
|---|---|---|---|---|
| `libraries/{namespace}/{name}/status` | the reporter | the operator | yes | [the library report](#the-library-report) |
| `catalogs/{namespace}/availability` | the reporter | the operator | yes | `online` or `offline` |
| `catalogs/{namespace}/totals` | the reporter | the media browser | yes | [the totals of a store](#the-totals-of-a-store) |
| `libraries/{namespace}/{name}/refresh` | the operator | the reporter | yes | [the refresh times](#the-refresh-times) |
| `libraries/{namespace}/{name}/missing/{fact}/{job}/{index}` | a library `Job`'s close container | one pod of the fact's worker `Job` | yes | [a work list](#a-work-list) |
| `libraries/{namespace}/{name}/missing/{fact}/{job}/count` | a library `Job`'s close container | the operator | yes | [a work list](#a-work-list) |
| `players/{namespace}/{player}/play` | the media browser, or any client | the operator | no | [the play request](#the-play-request) |
| `players/{namespace}/{player}/audience` | the media browser | the media browser, and any client that wants to know who is in the room | yes | [who is watching](#who-is-watching) |
| `plays/{namespace}/{play}/audience` | the operator | the progress role, the jellyfin role | yes | [the audience](#the-audience) |
| `plays/{namespace}/{play}/final` | the operator | the progress role, the jellyfin role | yes | [the final status](#the-final-status) |
| `plays/{namespace}/{play}/recorded` | the progress role | the operator, the jellyfin role | yes | [the recorded mark](#the-recorded-mark) |
| `plays/{namespace}/{name}/outside` | the jellyfin role | the progress role | no | [an outside play](#an-outside-play) |
| `plays/{namespace}/{name}/mark` | the media browser | the progress role, the jellyfin role | yes | [a mark](#a-mark) |
| `plays/{namespace}/{name}/sent` | the jellyfin role | the jellyfin role | yes | [a sent mark](#a-sent-mark) |
| `recommendations/{namespace}/{recommendation}` | the media browser | the progress role | yes | [a recommendation](#a-recommendation) |
| `people/{person}/forget` | the operator | every namespace's progress role | yes | [the forget request](#the-forget-request) |
| `people/{person}/forgotten/{namespace}` | the progress role | the operator | yes | [the forgotten answer](#the-forgotten-answer) |
| `progress/{namespace}/availability` | the progress role | the jellyfin role | yes | `online` or `offline` |
| `progress/{namespace}/totals` | the progress role | the media browser | yes | [the totals of a store](#the-totals-of-a-store) |
| `progress/{namespace}/store` | the progress role | the operator | yes | [the store of the progress role](#the-store-of-the-progress-role) |

The writers are the roles of this operator's pods. The reporter is the pod
`<catalog>-reporter`. The progress role is the pod `<catalog>-recorder`.
The jellyfin role is the pod the operator runs when the namespace's `Catalog` names a
server in [`spec.jellyfin`](/docs/reference/catalogs/#specjellyfin).
The operator itself holds the one API credential.

Every retained topic is cleared with an empty payload when the object
it names is gone, which is how MQTT drops a retained message, so a
client that connects later reads nothing for a `Library`, a `Play`, or
a `Person` that no longer exists. The operator clears the library,
play, and people topics, and each work list once its worker has
finished. The progress role clears its own `forgotten`
answer when it reads an empty `forget`. The media browser clears its
own audience topic when the answer on it lapses. The progress role
clears each mark once it has recorded it and the retention has run.
It keeps the mark until its row is
[durable](/docs/guides/catalog/#copies), because until then the retained
message can be the mark's only other copy. It clears a recommendation as
soon as its row is durable. The jellyfin role clears its record of a
sent mark with the mark. The totals of a store and the two
`availability` topics belong to a namespace. Nothing clears them when its
`Catalog` goes, and the next `Catalog` of the namespace replaces them.

A broker that runs with persistence off and restarts holds no retained
message, and a publish that the operator makes while it is disconnected
is dropped. So the operator publishes each of its retained topics again
after every connect to the broker, the first one included: the pass that
the connect starts publishes the `refresh`, `audience`, `final`, and
`forget` topics with the payload it last published on each, so a
`forget` request keeps the time of the first ask. The operator's client
drops a publish when its write queue is full, for example while the
broker falls behind on a burst of many topics. The operator publishes a
dropped topic again on its next pass, which runs within ten seconds.

The media browser keeps a mark and a recommendation until the broker
confirms them. It keeps a play request only while the loading screen of
that choice stands.

A message that a sender publishes once is not dropped on a full queue.
The publish waits for room: an outside play of the Jellyfin backfill
and of the jellyfin role's reconcile waits up to 30 seconds, the
clear of a topic whose object goes waits up to 5 seconds, and each
answer of the progress role, its `recorded` mark and its `forgotten`
answer, waits up to 10 seconds. The operator
clears the topics of a `Person` and of a `Library` before it releases
the object's finalizer, so a `Person` or a `Library` that is deleting
stays until the broker takes the clears. It clears the topics of a
`Play` after the release, and clears them again on a later pass while
the `recorded` mark of a `Play` that is gone still stands.

## The library report

`libraries/{namespace}/{name}/status`

The reporter publishes one report per `Library`, retained, and
rebuilds it whenever the catalog's runs table changes and while any
other table keeps changing. A reporter that starts waits, for at most ten
minutes, for the durable rows of the other nodes before its first report.
It does the same before a report that names a run that has just finished,
because its own copy can lack rows of that run. The operator folds each report into
that `Library`'s status, so the fields are the ones
[the `Library` status](/docs/reference/libraries/#status) carries. The
close container of a `Library`'s `Job` writes the `enrich` run as the
`Job`'s last catalog write, after all other rows of the `Job` are durable.
So an `enrich` run with a finish is also the proof that the rows of that
`Job` are durable.

| Field | Type | Meaning |
|---|---|---|
| `database` | string | The `Database` that the report is about. The operator ignores a report without this field, or with the name of another `Database`. |
| `titles` | integer | How many titles the catalog holds for this library. |
| `unidentified` | integer | How many folders the last walk could not identify. |
| `lastWalk` | RFC 3339 time | When the scan run last finished. The catalog keeps one run for each worker, so while a walk runs, this is the zero time, `0001-01-01T00:00:00Z`, and the `Library`'s `status.lastWalk` keeps the finish of the walk before. |
| `lastChange` | RFC 3339 time | When the counts last moved. A report that counts the same rows as the one before carries the same time. A reporter that has just started takes `lastWalk`. |
| `items` | integer | The item rows the catalog holds for this library after the last walk pruned. |
| `files` | integer | The file rows the catalog holds for this library after the last walk pruned. |
| `walking` | boolean | True while a walk runs, which is a scan run whose start is later than its finish. |
| `removedLastSweep` | integer | How many rows the last full sweep removed. |
| `runs` | list | One entry per worker that has run against this library, sorted by worker. Absent until a worker has run. |
| `gaps` | map of integers | One count per fact of the rows that fact has left to fill, counted with the `Library`'s [refresh times](#the-refresh-times). Absent when no fact has a gap. |
| `oldestAttempts` | map of RFC 3339 times | The oldest attempt this library holds for each fact. The operator reads it against `spec.refresh`. Absent when no fact has an attempt. |
| `oldestMisses` | map of RFC 3339 times | The oldest attempt this library holds for each fact whose result is not `found`. The operator reads it against `spec.retry`. Absent when every attempt found its answer. |
| `waiting` | integer | How many titles the identity fact left as candidates for a person to choose from. |
| `unresolved` | integer | How many titles no provider could name. |
| `fights` | integer | How many titles a fact left because another writer holds the elements it writes. |
| `titlesMarked` | object | `videos`, how many videos of the library have a reading from the `titles` fact and a provider's mark of the start of their end titles, and `groups`, how many films and series those videos are of. Absent where both are zero. |
| `titlesReadings` | object | `readings`, how many main videos of the library have a reading from the `titles` fact, `newestReading`, when the newest of them landed, and `placements`, how many placements of their end titles the catalog holds. The operator starts the placing `Job` on these counts. Absent where all are zero. |

Each entry of `runs` carries `worker`, `job`, `started`, and
`finished`, plus `unidentified`, `removed`, and `failure` where the
run has them. `failure` is one sentence on why the run failed, and it
is empty for a run that finished its work.

    {
      "database": "media-catalog",
      "titles": 128,
      "unidentified": 9,
      "lastWalk": "2026-08-29T21:04:11Z",
      "lastChange": "2026-08-29T21:04:11Z",
      "items": 128,
      "files": 560,
      "walking": false,
      "removedLastSweep": 3,
      "runs": [
        {"worker": "enrich", "job": "movies-walk-dlcg1z2yyzgw",
         "started": "2026-08-29T21:03:01Z", "finished": "2026-08-29T21:09:42Z"},
        {"worker": "scan", "job": "movies-walk-dlcg1z2yyzgw",
         "started": "2026-08-29T21:03:02Z", "finished": "2026-08-29T21:04:11Z",
         "unidentified": 9, "removed": 3}
      ],
      "gaps": {"art": 4, "identity": 2},
      "oldestAttempts": {"identity": "2026-08-01T03:15:00Z"},
      "waiting": 1,
      "unresolved": 1,
      "fights": 0
    }

## The fit of a titles model

`libraries/{namespace}/{name}/titles-fit`

What the last fit of one library's titles model left. The fit `Job` of
the `Library` publishes it retained when it ends, and the operator
writes it into `status.titlesModels` and the `EndTitlesModel`
condition. The operator clears the topic when the `Library` is
deleted.

| Field | Type | Meaning |
|---|---|---|
| `kind` | string | The titles the model places: `end-titles`. |
| `result` | string | `fitted` for a model that the library now places with, `rejected` for a model under the floor, and `failed` for a fit that wrote none. |
| `reason` | string | Why the fit was rejected or failed. Absent for `fitted`. |
| `job` | string | The `Job` that ran the fit. |
| `at` | RFC 3339 time | When the fit ended. |
| `marked` | object | `videos`, the videos with a reading and a provider's mark that the fit found, and `groups`, their films and series. |
| `videos` | integer | The videos the model was fitted on. |
| `leftOut` | integer | The marks the fit left out as wrong. |
| `heldOut` | integer | The videos the model was scored on, which it was not fitted on. |
| `within3`, `within10`, `within30` | number | The share of the scored videos placed within that many seconds of their marks, from 0 to 1. |
| `median` | number | The median distance from a placement to its mark, in seconds. |

## The placing of the end titles

`libraries/{namespace}/{name}/titles-place`

What the last placing of one library's end titles did. The placing
`Job` of the `Library` publishes it retained when it ends, after its rows
are durable, and the operator writes it into
`placed` in `status.titlesModels`. The operator clears the topic when
the `Library` is deleted.

| Field | Type | Meaning |
|---|---|---|
| `kind` | string | The titles the run placed: `end-titles`. |
| `job` | string | The `Job` that ran the placing. |
| `at` | RFC 3339 time | When the run ended. |
| `result` | string | `placed` for a run that wrote its placements, and `failed` for a run that could not place. |
| `reason` | string | Why the run failed, in the tool's own words. Absent for `placed`. |
| `model` | RFC 3339 time | When the model the run placed with was fitted. |
| `readings` | integer | The videos with a reading that the run found in the catalog. |
| `newestReading` | RFC 3339 time | When the newest of those readings landed. |
| `placements` | integer | The placements the catalog holds after the run. |
| `sure` | integer | The placements with a confidence of 0.6 or more. |
| `none` | integer | The readings that hold no end titles. |
| `missing` | integer | The readings the catalog names and the volume does not hold. |

## The refresh times

`libraries/{namespace}/{name}/refresh`

The reporter counts each gap with the `Library`'s
[`spec.refresh`](/docs/reference/libraries/#spec--refresh) and
[`spec.retry`](/docs/reference/libraries/#spec--retry), so a title a
refresh or a retry reopened is in `gaps`. The reporter holds no API
credential and cannot read the `Library`, so the operator publishes the
refresh and retry times of each fact the `Library` names, retained,
whenever the times change and after each connect to the broker. The reporter subscribes to the refresh topics
of its own namespace and publishes the report again when one changes, so
an edit of `spec.refresh` or `spec.retry` reaches `gaps` with no restart of
the reporter. The payload is the value a `Job`'s containers read from
`LIBRARY_REFRESH`: an object whose `refresh` and `retry` keys each hold one
RFC 3339 time per fact, and a key is absent where its field names no fact.
The walk is not a fact, and it is not in the payload. A `Library` that
names no refresh or retry time publishes an empty object.

    {"refresh": {"credits": "2026-09-30T00:00:00Z"}, "retry": {"trickplay": "2026-10-29T00:00:00Z"}}

A report that the reporter built before the times reached it counts with
none. The operator reads `oldestAttempts` against `spec.refresh`, and
`oldestMisses` against `spec.retry`, so a fact with a refresh or a retry
that has work left starts its work from such a report too.

## A work list

`libraries/{namespace}/{name}/missing/{fact}/{job}/{index}` and
`libraries/{namespace}/{name}/missing/{fact}/{job}/count`

The videos a heavy fact still needs, for the fact's worker `Job`. The
close container of the library `Job` named `{job}` reads the gap of
each heavy fact the `Library` turns on, `trickplay`, `appearances`, or
`titles`,
from its copy of the catalog. It publishes each video as one retained
message, numbered from 0 in the order of the video's path, and then the
count, retained:

    {"path": "Harbour Lights/Season 01/Harbour Lights - S01E02.mkv", "size": 1468006400, "durationMs": 2710000}

The path is relative to the `Library`'s root. The size is the one the
walk read, and the worker compares it with the file before it opens
it. The length tells the trickplay worker how many thumbnails cover the
video. The count is a decimal number, `3`. The broker reads one
connection's messages in order, so a count on the broker proves that
every video before it is there too. The close container reads its own
count back before it writes its enrich run, and an empty gap publishes
nothing. One list holds at most 10,000 videos.

The operator subscribes to every count. When the `Job` named `{job}`
has finished, it starts the fact's worker as an Indexed `Job` with one
completion per video, and each pod reads the message at its own
index. The operator clears every topic of a list when that worker has
finished, when a newer list of the same fact replaces a list no
worker took, and when the `Library` is gone. The broker keeps retained
messages in memory, so a broker restart drops every list, and the
next library `Job` lists the videos again.

## The reporter's availability

`catalogs/{namespace}/availability`

`online` while the reporter runs. The reporter names
this topic as its MQTT Last Will with `offline` as the payload,
publishes `online` once its copy has caught up, and publishes `offline` as
it stops. Both are retained. A pod the kubelet killed reads `offline`,
and every `Library` of the namespace reads the phase `Offline` with
it. The reports the reporter left behind stand: the counts describe
the catalog, and they hold until the next report replaces them.

One reporter serves every `Library` of its namespace, so there is one
availability topic per namespace and none per `Library`.

## The store of the progress role

`progress/{namespace}/store`

    {"database": "media-progress", "waitsForImport": false}

The progress role publishes this once its copy has caught up.
`waitsForImport` is true while the claim of
[a release with Corrosion](/docs/guides/upgrade-from-corrosion/#progressnotimported)
exists and the `Database` has no play. The role then takes no message and is
not `online`, and the broker keeps the retained ones. The operator sets
`Ready` of the `Catalog` to `False` with the reason `ProgressNotImported`.

## The totals of a store

`catalogs/{namespace}/totals` and `progress/{namespace}/totals`

How many rows each table of a store has in the copy of the pod that
publishes them. The reporter publishes the totals of the catalog, and the progress role
publishes those of the progress store. A screen's copy holds the same
tables, so the media browser counts its own rows against these and knows
how much of the store has arrived. The browser draws
[a mark](/docs/guides/browser/#when-the-catalog-is-still-arriving) for the
catalog and [metrics](/docs/reference/metrics/) for both stores.

    {"tables": {"credits": 5120, "episodes": 640, "movies": 80}}

`tables` has every table of the store's schema, a table with no rows
included. The two sides can be of two releases, so a reader compares the
tables that it has too and ignores the rest.

The writer counts when a table changes, at most once in ten seconds, and
publishes only a count that differs from the last one. It publishes the
last count again after each connect to the broker, so a change while the
broker is away arrives with the connect. It publishes nothing in
these cases, and the last totals stay:

- The copy of the pod has not caught up with the durable copies since the
  pod started. A copy that is filling itself would name too few rows.
- The reporter has not yet reported every `Library` of the namespace since
  it started.
- The copy has no rows. Every screen would otherwise read that nothing is
  missing.

The operator names the two topics on the browser container as
`LIBRARY_CATALOG_TOTALS_TOPIC` and `LIBRARY_PROGRESS_TOTALS_TOPIC`. A
browser that has no totals draws no mark.

## The play request

`players/{namespace}/{player}/play`

A play request is what a person chose on a screen. The browser holds
the catalog and no API credential, and the operator holds the
credential and no catalog, so the browser resolves the list of files
and publishes it here, and the operator joins each path to the
`Library`'s claim and creates the
[`Play`](https://liken.sh/media/docs/reference/plays/). The request is
an event and is not retained: a broker that held the last one would
replay it to the operator on every reconnect.

A browser that has no session with the broker keeps the request while
the loading screen of that choice stands, and sends it once when a
session starts. It forgets the request when the person presses back or
chooses something else, or when the screen goes to sleep. Each of these
has a line in the browser's log.

The operator names the topic on the browser container as
`LIBRARY_PLAY_TOPIC`. The `Player` comes from the topic and never from
the payload, so a request cannot name a `Player` other than the one
whose topic carried it. The operator creates a `Play` only for a
`Player` whose idle screen it holds, and only from a `Library` in that
`Player`'s namespace. A request that fails a check is reported in the
operator's log and dropped, because the screen has no way to answer.

| Field | Type | Required | Meaning |
|---|---|---|---|
| `library` | string | yes | The `Library` the items come from, as `namespace/name`. The namespace must be the `Player`'s own. |
| `slug` | string | no | The catalog's slug for the item the person chose: the movie, or the chosen episode. The operator folds it into the `Play`'s name, so `kubectl get plays` reads as titles. A request with no slug names the `Play` after the `Player` alone. |
| `items` | list | yes | The files to play, in order. At least one. |
| `items[].path` | string | yes | The path of the item's main file, relative to the library root, exactly as the catalog stores it. An empty path, an absolute path, or one that climbs above the root is refused. |
| `items[].presentation` | object | no | How the item should look, in the `Play`'s own `spec.items[].presentation` field names: `type`, `hint`, `title`, `series`, `season`, `episode`, `episodeTitle`, `year`, `date`, `art`, `logo`, `trickplay`, `role`, `appearances`, `contributors`, `marks`, `subtitles`, `audio`, and `video`. `role` says what the item is to the work it presents: `trailer`, or empty for the work itself. `logo` is the title's logo file, a film's own or an episode's series', which the player's header draws in place of the title. The browser leaves it out for a title that has no logo file, and the header then draws the title as text. `appearances` is the path of the spans file that the appearances fact wrote for the item's file, and `contributors` is the path of the library's `.contributors` directory, which the spans file names each portrait under. `marks` is a list of spans of the item's file, each with a `kind`, a `start` and an `end` in seconds from the start of the file, and a `source`, the provider block the span came from. An absent `start` is the start of the file, and an absent `end` is the end of the file. The operator carries `marks` unread, and the display merges the candidates. `subtitles` is a list of the subtitle tracks of the item's file: each embedded subtitle stream by its `stream` index in the container, which mpv calls `ff-index`, and then each text subtitle file beside the video that mpv loads with `--sub-auto=exact`, by the `file` name without its folder. Each entry has one of `stream` and `file`, and an `events` count where the probe read one. An absent `events` is an unknown count, which differs from 0. An image track, a PGS or VobSub stream, that the probe measured also has an `image` object with three integers in rows of the track's own canvas: `canvasHeight`, the height of the canvas; `lineHeight`, the height of one line of its text; and `inkBottom`, the row just below the last line of a usual bottom cue. The display uses them to draw the track on the same row and at the same size as every other subtitle. The browser sends `image` only when the catalog has all three numbers, so an absent `image` is a track that is not measured, and an external file never has one. The operator carries `subtitles` unread, and `file` is not joined to the claim. `audio` is a list of the audio streams of the item's file, each by its `stream` index in the container, which mpv calls `ff-index`, with ffprobe's `codec`, `profile`, `channels`, and `layout`. The browser leaves out a value that ffprobe did not report, and it sends no `audio` for a file that the probe has not read. mpv reports the profile and the layout only of the audio track that it decodes, so the display names the format of every other audio track from this list. The operator carries `audio` unread. `video` is a list of the video streams of the item's file, each by its `stream` index in the container, which mpv calls `ff-index`, with the `width` and `height` of its frame and, where the probe measured one, an `activeArea` object with four integers in pixels of the frame: `left` and `top`, its first column and row, and `width` and `height`, its size. The active area is the rectangle of the frame that contains picture, so a film stored with its letterbox bars in the frame has an area smaller than the frame. The display adds the black rows below the area to the lower bar that mpv reports. The browser sends `activeArea` only when the catalog has all four numbers, and it sends no `video` for a file that the probe has not read. The operator carries `video` unread. `art`, `logo`, `trickplay`, `appearances`, and `contributors` are paths relative to the library root, and the operator joins them to the claim the way it joins `path`. |
| `people` | list of strings | no | Who is watching, as `Person` names. Each becomes an owner reference on the `Play`. A name the cluster does not hold is reported and dropped, and the `Play` still plays. |
| `aliases` | map of strings | no | The work's ids by provider, such as `{"tmdb": "1000001", "imdb": "tt0000001"}`. They become the `Play`'s `library.liken.sh/alias.{provider}` annotations, and they are the identity the progress store keys on. |
| `season` | integer | no | The season number of an episode. It becomes the `library.liken.sh/season` annotation. |
| `episode` | integer | no | The episode number of an episode. It becomes the `library.liken.sh/episode` annotation. |
| `start` | string | no | Where the first item begins, as a decimal count of seconds from the start of its file. It reaches the `Play`'s `spec.start` unchanged, because the player parses it and the operator does not. Omit it to start at the beginning. A request for a later episode of a file of several episodes carries the second where that episode starts in the file, plus where the people stopped in the episode for a resume. |
| `next` | object | no | The work that follows this one, which the player offers on its scrubber. It carries the three lines of the offer card, `reason`, `title`, and `detail`, spelled the way the continue-watching row spells them, except that `detail` leaves out an episode's number, which `title` carries, and the runtime, which the player draws from `remaining_seconds`; `art`, a path relative to the root of `next.library`; `remaining_seconds`, how long a play of the next work runs from where it starts, which is the duration of its file in the catalog less the position where these `people` stopped in it before, and which is left out where the catalog holds no duration. For a next work that is a later episode of a file of several episodes, the duration counts from that episode's start to the end of the file, because its `Play` runs that far; `library`, the `namespace/name` of the next work's own `Library`, which may differ from `library` above; and `request`, an object the operator copies onto the `Play` unread. The operator joins `art` to the claim of `next.library` the way it joins an item's art, and the player publishes `request` back on the `Player`'s commands topic when a person takes the offer. The operator copies `remaining_seconds` onto the `Play` as `remainingSeconds`, and the player's card adds it to the wall clock to draw the time the next work would end. |

The project's browser publishes one item, the film or the chosen
episode, leaves out every empty field, sends `start` only for a
resume, and sends `next` only where the page the person started from
names a natural successor: the next episode of a series, the next film
of a set, or the next member of a franchise. A series continues
through `next` and not through the item list, so every episode is its
own `Play` and its own row of progress. The one exception is a file of
several episodes, which is one `Play` and one row of progress from the
chosen episode to the end of the file. Its `next` names the work after
the file's last episode, and the browser reads each episode's progress
from the one row.

    {
      "library": "den/movies",
      "slug": "a-quiet-harbor-2014",
      "items": [
        {
          "path": "A Quiet Harbor (2014)/A Quiet Harbor (2014).mkv",
          "presentation": {
            "type": "video",
            "hint": "movie",
            "title": "A Quiet Harbor",
            "year": 2014,
            "art": "A Quiet Harbor (2014)/poster.jpg",
            "logo": "A Quiet Harbor (2014)/clearlogo.png",
            "trickplay": "A Quiet Harbor (2014)/A Quiet Harbor (2014).trickplay"
          }
        }
      ],
      "people": ["ada", "grace"],
      "aliases": {"tmdb": "1000001", "imdb": "tt0000001"},
      "start": "600"
    }

The `Play` the operator creates from that request carries one item
whose URI is `claim://`, the `Library`'s namespace, `/`, the
`Library`'s claim, `/`, and the library root joined to the path. The
root is an absolute path, so the URI has two slashes after the claim.
For a `Library` in the namespace `den` on the claim `movies` with the
root `/`, that is
`claim://den/movies//A Quiet Harbor (2014)/A Quiet Harbor (2014).mkv`.
The two people become owner references, the two aliases become
annotations, and `600` becomes `spec.start`.

## Who is watching

`players/{namespace}/{player}/audience`

The room on one screen, as the browser asked a person for it. The
browser is both the writer and the reader: it publishes the answer
retained, and it reads the broker's catch-up back when it starts. A
screen pod that restarts inside the idle window draws the room it had
and asks nobody. The operator names the topic on the browser container
as `LIBRARY_AUDIENCE_TOPIC`, and reads none of it.

| Field | Type | Meaning |
|---|---|---|
| `people` | list of objects | Who is watching, in the order the answer named them. Each entry carries `name`, the `Person` every record keys on, and `displayName`, the name the screen draws. An empty list is the answer "nobody", which is an answer and not the absence of one. |
| `at` | integer | The Unix time of the last press, in whole seconds. |

    {"people": [{"name": "person-a", "displayName": "Person A"}], "at": 1757350000}

The browser writes the message when a person answers the picker, and
at most once a minute while a person presses keys. The stamp is what
ages, and a second either way changes nothing a reader can act on. The
browser republishes what it holds whenever its bus session starts,
under the stamp the message already carries, because a reconnect is
not a press. When the answer lapses, three hours after the last press,
the browser publishes the empty payload, which drops the retained
message. The browser sends the empty payload again until the broker
acknowledges it, so an answer that lapses during an outage is cleared
after it.

The browser acts on a retained delivery alone, which is the broker's
catch-up on the subscription. A live delivery is the echo of its own
write and changes nothing. It takes the answer where `at` is inside
the idle window, and it asks again where the stamp is older. A name
the cluster's `Person` list does not hold is dropped.

This topic names no availability topic as its Last Will, and that is
deliberate. The answer describes the room, not the browser, so it must
outlive the browser's process. A pod the kubelet restarts reads the
room back.

## The audience

`plays/{namespace}/{play}/audience`

What the operator holds about a `Play` that the progress role cannot
read for itself. The operator publishes it retained as soon as the
`Play` exists, and again whenever it changes, so a progress role that
starts late reads it back from the broker. A `Play` written by
hand with the same annotations and owner references gets the same
audience.

| Field | Type | Meaning |
|---|---|---|
| `player` | string | The `Player` the `Play` runs on. |
| `library` | string | The `Library` the items came from, by name, or absent for a `Play` this operator did not create. |
| `people` | list of strings | The `Person` names on the `Play`'s owner references, or absent for a `Play` nobody claimed. |
| `aliases` | map of strings | The work's ids by provider, from the `Play`'s alias annotations. |
| `season`, `episode` | integers | The numbers of an episode, absent for a work that has none. |
| `credits` | list of objects | Every `credits` mark of the `Play`'s first item, from its presentation: `start` and `end` in seconds, each absent where the mark runs from the start or to the end of the file. Absent where the item has none. The jellyfin role reads it for the watched rule. |

    {
      "player": "den",
      "library": "movies",
      "people": ["ada", "grace"],
      "aliases": {"tmdb": "1000001", "imdb": "tt0000001"},
      "credits": [{"start": 6204.5, "end": 6600}, {"start": 6210}]
    }

## How positions are ordered

The player gives each observation a `positionVersion`. The browser
does the same for each mark. A version is a string of 56 lowercase
hexadecimal digits. The first 16 give the physical part of a hybrid
logical clock in Unix milliseconds. The next 8 give the logical
counter. The last 32 break ties between sources. Compare whole strings
in byte order. The greatest version wins, even when the viewer rewinds.

The browser observes the version on the returning screen before it
issues a mark. Its next play request carries its clock in the optional
`clock` field. The operator passes that value to the player in the
`media.liken.sh/clock` annotation on the `Play`. Forwarding a position,
reconnecting or closing a row preserves its version. Two independent
screens can agree on an order even when their clocks differ, although
the order of actions neither screen saw can depend on that difference.

The audience and final carry `playUID`, `attempt` and `pod` when the
player supports them. The first and last are the UIDs of the `Play`
and its playback pod. The attempt number advances on replacement.
The recorder waits for the operator to identify the pod before it
accepts that attempt's reports. Earlier players can still report
without versions. For those reports the recorder has only delivery
time, in whole seconds.

## The final status

`plays/{namespace}/{play}/final`

The operator retains the last status when the `Play` finishes, fails
permanently or is being deleted. A pod failure during a retry wait
leaves a versioned run open. The final carries the position in
`H:MM:SS` and its original `positionVersion` when available. It can close
a row whose saved position is already newer than the API checkpoint.

    {"phase": "Finished", "item": 1, "position": "1:52:10", "duration": "1:52:10"}

## The recorded mark

`plays/{namespace}/{play}/recorded`

What the progress role wrote last for one `Play`, retained. The
operator holds a finalizer on every `Play` and releases it only when
`ended` is true, so a `Play` is never deleted before its last position
is in the store. `at` is the time of the write, RFC 3339 in UTC.

The recorded mark carries the position the store accepted. For a
versioned Play it includes `positionVersion`, `duration`, `playUID` and
`attempt`. The operator checks the identity and attempt before release.
The recorded version must also cover the final observation or a newer one.
A later observation from that attempt can correct the position without
reopening the row. The jellyfin role reads this mark for versioned
playback.

    {"item": 1, "position": "1:52:10", "ended": true, "at": "2026-08-29T23:01:14Z"}

## An outside play

`plays/{namespace}/{name}/outside`

One play that ran outside the cluster, on a Jellyfin server. The
jellyfin role publishes it from the webhook Jellyfin posts to, from the
reconcile it runs each time the progress role comes online, and from a
backfill of the server's history. The progress role records it
beside the cluster's own `Play`s. It is the one message in the tree
that is not retained: a progress role that was down for one post
catches the next, and a stop repeats the final position.

The `{name}` segment is not a `Play`. It is `jellyfin-{userId}-{itemId}`,
so one person's progress in one item is one row that moves, and a
rewatch moves it again.

The two ids are Jellyfin Guids, in the spelling its API writes: 32
hexadecimal digits with no dashes. The webhook, the reconcile, and the
backfill all write that spelling, so the three name one row.

| Field | Type | Meaning |
|---|---|---|
| `player` | string | `jellyfin`, in the column that names a `Player`. |
| `people` | list of strings | The people who watched, as `Person` names. |
| `aliases` | map of strings | The work's ids by provider. An episode carries the series' ids. |
| `season`, `episode` | integers | The numbers of an episode, and 0 for a work that has neither. |
| `position`, `duration` | integers | The position and the length, in seconds. |
| `ended` | boolean | True on a stop, which marks the row ended. |
| `at` | integer | The Unix time of the event in seconds. |
| `positionVersion` | string | The [version](#how-positions-are-ordered) of the observation. Older clients omit it. |

A work Jellyfin reports as played carries a `position` at the end of
the work, whatever resume point Jellyfin holds. A mark a person set by
hand has no position of its own.

    {
      "player": "jellyfin",
      "people": ["ada"],
      "aliases": {"tmdb": "1000001", "imdb": "tt0000001"},
      "season": 0,
      "episode": 0,
      "position": 1450,
      "duration": 6730,
      "ended": false,
      "at": 1756508474
    }

## A mark

`plays/{namespace}/{name}/mark`

One mark a person set on one title at the media browser: watched, or
cleared. It applies to everyone at the screen. The progress role
records it as one row of the store, beside the cluster's own `Play`s.
The jellyfin role reads the same message to send the mark to Jellyfin.
A mark can also name a list of a series' episodes, which
[Pick up here](/docs/guides/browser/#6-marking-a-title-watched-or-clearing-it)
publishes: see [a list of episodes](#a-list-of-episodes).

The mark is retained, because the person pressed once and nothing
repeats the press. The browser publishes it at QoS 1, and sends it again
until the broker acknowledges it, so a mark that a person sets during an
outage of the broker arrives after it. A browser that restarts during
the outage loses the mark. A progress role that is down when the person
presses reads the mark when it subscribes again. The progress role
clears the topic 24 hours after `at`, once it has recorded the mark.
A mark it reads after those 24 hours, it records and clears at once.
A payload that is not a mark, it clears at once and records nothing.
Every reader receives a retained mark again on each subscription
within the 24 hours, so a reader must treat a second delivery as the
same mark.

Each press has its own topic. The browser names it
`mark-{player}-{positionVersion}`, so two presses in one second have
different names. Older clients use `mark-{player}-{at}`. Replaying the
same press leaves its original version in place.

The browser takes the branch of the tree from `LIBRARY_PLAYS_TOPIC`,
`{base}/plays/{namespace}`, which the operator sets on the browser
container, and the `Player`'s name from `MEDIA_PLAYER_NAME`.

| Field | Type | Meaning |
|---|---|---|
| `mark` | string | `watched` or `cleared`. |
| `player` | string | The `Player` whose screen the person pressed on, in the column that names a `Player`. |
| `people` | list of strings | The people at the screen, as `Person` names. Empty where nobody answered who is watching. |
| `aliases` | map of strings | The work's ids by provider, as a play request names them. An episode carries the series' ids. |
| `season`, `episode` | integers | The numbers of an episode, and 0 for a work that has neither. |
| `position` | integer | The duration for `watched`, and 0 for `cleared`, in seconds. |
| `duration` | integer | The length of the work in seconds: the duration of the audience's play of the work where one exists, and the catalog's running time where none does. For an episode of a file of several episodes, the `position` and the `duration` are the episode's own and not the file's, and the jellyfin role converts them to seconds of the file. |
| `at` | integer | The Unix time of the press in seconds. |
| `positionVersion` | string | The [version](#how-positions-are-ordered) of the press, shared by all episodes it marks. Older clients omit it. |

The row is ended at `at`, with the phase `Finished`, because no `Play`
runs behind it.

A mark that names one work carries no `episodes` field.

    {
      "mark": "watched",
      "player": "living-room",
      "people": ["ada"],
      "aliases": {"tvdb": "1000002"},
      "season": 2,
      "episode": 5,
      "position": 2760,
      "duration": 2760,
      "at": 1759140000
    }

### A list of episodes

Pick up here marks every earlier episode of a series watched and clears
every later episode the people at the screen started, in one press. The
browser publishes one mark for the whole press, on the same topic and
retained the same way, and the mark lists the episodes in `episodes`.
The series' aliases, the people, the `Player`, and `at` are stated once.
The mark carries no `season`, `episode`, `position`, or `duration` of
its own: each entry of the list states its own.

| Field | Type | Meaning |
|---|---|---|
| `episodes` | list of objects | The episodes the mark covers, in series order. Each entry has `mark`, `season`, `episode`, `position`, and `duration`, with the meaning each field has on a mark of one work. |

An entry's `mark` is `watched` or `cleared`, and an entry with no
`mark` takes the message's. The browser states `mark` on every entry,
and states `watched` on the message. A message whose `mark`, or whose
entry's `mark`, is neither of the two is no mark: the progress role
clears it and records nothing.

The progress role writes one row for each entry. A watched row is named
`{name}-s{season}e{episode}` with each number in four digits, as in
`mark-living-room-1759140000-s0001e0004`. A cleared row is named
`{name}-cleared-s{season}e{episode}`, as in
`mark-living-room-1759140000-cleared-s0003e0002`. Every row is recorded
at `at`. The browser orders rows of one press by name.
The four digits make the watched names sort in series order, and every
cleared name sorts before every watched name, so the browser reads the
last watched episode of the list as the newest, and never a later
episode the press cleared. A cleared row stands at position 0, and a
thread that stood on it would offer nothing. The role writes each
row only when the store holds no row of that name recorded at `at` or
later, so a list delivered again writes only the rows that are missing.
It clears the topic once, as it clears a mark of one work.

The jellyfin role writes each entry to each person at the screen, with
the entry's own mark, and publishes one [sent mark](#a-sent-mark) for
the whole list once every entry has landed. An entry Jellyfin does not
hold is done with no write.

The whole list takes one version. Playback started by that press
follows it even when both fall within the same second.

    {
      "mark": "watched",
      "player": "living-room",
      "people": ["ada"],
      "aliases": {"tvdb": "1000002"},
      "episodes": [
        {"mark": "watched", "season": 1, "episode": 4, "position": 2760, "duration": 2760},
        {"mark": "watched", "season": 2, "episode": 1, "position": 2700, "duration": 2700},
        {"mark": "cleared", "season": 3, "episode": 2, "position": 0, "duration": 2760}
      ],
      "at": 1759140000
    }

## A sent mark

`plays/{namespace}/{name}/sent`

The jellyfin role's record that it sent one mark to Jellyfin, under the
mark's own name. The role publishes it retained once the mark's write
lands for every person Jellyfin holds, and sends no mark whose record it
reads. A jellyfin role that restarts within the mark's 24 hours reads
both back, so it does not send the mark again over a toggle a person
made in Jellyfin since. Jellyfin clears an item's last played date on an
unplayed toggle, so the date cannot stop a second send alone. The role
publishes each record it holds again after every connect to the broker,
because a broker that restarts with persistence off holds no record. A
record that the role's client drops on a full write queue goes out again
on the role's next ten-second pass.

The role clears the record when the progress role clears the mark. A
record it reads more than 24 hours after `at`, it clears at once,
because the mark's clear may have arrived while the role was down.

| Field | Type | Meaning |
|---|---|---|
| `at` | integer | The `at` of the mark, the Unix time of the press. |

    {"at": 1759140000}

## A recommendation

`recommendations/{namespace}/{recommendation}`

One press on the Recommend mark of a title at the media browser. The
people at the screen recommend the title to people who are not there, or
take a recommendation back. The progress role writes it to the progress
store, where every media browser of the namespace reads it.

The message is retained, so a progress role that is down when the person
presses reads it when it subscribes again. The role clears the topic once
it has recorded the press. A payload that names nothing to record, it
clears at once.

Each press has its own topic. The browser names it
`recommend-{player}-{positionVersion}` or
`withdraw-{player}-{positionVersion}`. It takes the branch of the tree
from `LIBRARY_RECOMMENDATIONS_TOPIC`, `{base}/recommendations/{namespace}`,
which the operator sets on the browser container.

The browser keeps a press until it reads the rows in its own copy of the
store, and publishes it again when a new session with the broker starts.
A press can therefore arrive twice, and a withdraw can arrive before the
press it takes back. Both orders end in the same rows.

| Field | Type | Meaning |
|---|---|---|
| `act` | string | `recommend` or `withdraw`. |
| `player` | string | The `Player` whose screen the person pressed on. |
| `at` | integer | The Unix time of the press in seconds. |
| `kind` | string | `movie` or `series`, on a `recommend`. |
| `from` | list of strings | The people at the screen, as `Person` names, on a `recommend`. |
| `to` | list of strings | The people they recommend the title to, as `Person` names, on a `recommend`. |
| `aliases` | map of strings | The work's ids by provider, on a `recommend`. |
| `rows` | list of objects | The recommendations to take back, on a `withdraw`. Each entry has the name of the press that made it in `recommendation`, and the two `Person` names in `recommender` and `recipient`. |

The role records one row for each person in `from` with each person in
`to`, and none for a person with themselves.

    {
      "act": "recommend",
      "kind": "movie",
      "player": "living-room",
      "from": ["ada"],
      "to": ["bo"],
      "aliases": {"tmdb": "1000001"},
      "at": 1766500000
    }

    {
      "act": "withdraw",
      "player": "living-room",
      "rows": [
        {"recommendation": "recommend-living-room-1766500000", "recommender": "ada", "recipient": "bo"}
      ],
      "at": 1766500100
    }

## The forget request

`people/{person}/forget`

The operator's request that one person's rows go, to every namespace's
progress role at once. Those are the rows that put the person on a play,
and every recommendation they made or were given. A `Person` is cluster-scoped, so the topic has
no namespace. The operator holds a finalizer on every `Person`, and
when the `Person` is deleted it publishes this request retained with
the time it asked, so a store that starts later reads an ask it has
not answered. An empty payload is the clear, and every role clears its
own answer when it reads one.

    {"at": "2026-08-29T21:34:02Z"}

## The forgotten answer

`people/{person}/forgotten/{namespace}`

One namespace's answer that the person's rows are gone from its store,
retained, with the time of the sweep. Once every namespace that stands
a store has answered, the operator clears the request and every answer,
and then releases the `Person`. The clears go first, because a request
that stayed on the broker would delete the progress of a later `Person`
with the same name. While the operator has no connection to the broker,
or the broker does not take the clears, the `Person` stays.

    {"at": "2026-08-29T21:34:05Z"}

## The progress role's availability

`progress/{namespace}/availability`

`online` while the namespace's progress role runs. The role names this
topic as its MQTT Last Will with `offline` as the payload, on the same
terms as the reporter's. The operator does not read it: it reads the
role's recorded marks, and a mark that stops moving is the signal it
acts on. The topic is also on the bus for a client that folds the
store's marks and needs to know whether their writer is gone.

The jellyfin role reads it. Each `online` starts one reconcile, a read
of every Jellyfin user's played and resumable items published as
outside plays, because an outside play is not retained and a progress
role that was down lost every post Jellyfin made meanwhile.

## What this operator reads from the media tree

The progress role and the jellyfin role read two topics of
`media-operator`'s tree for every `Play` in their namespace, under
`liken/media` by default and under `LIBRARY_MEDIA_TOPIC_BASE` when that
operator's base moves: `plays/{namespace}/{play}/status`, the playback
pod's report with the position, and `plays/{namespace}/{play}/availability`,
its Last Will. The progress role joins the position with the audience
above into the rows it records. This operator writes nothing on the
media tree.

The media browser reads the `Player`'s own topics from the same tree,
which `media-operator` names in the `Player`'s `status.idle.bus`, and
[Put the media browser on a screen](/docs/guides/browser/#3-how-presses-reach-it)
describes what the browser does with each.
