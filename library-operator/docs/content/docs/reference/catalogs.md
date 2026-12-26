---
title: Catalogs
weight: 20
toc: true
---

<!-- Generated from deploy/catalogs-crd.yaml by crdref. Do not edit. -->

# `Catalog`

A `Catalog` is a namespace's shared catalog, which every `Library` in the
namespace writes into. Declare one `Catalog` in a namespace.
`library-operator` makes two `Database`s of
[sqlite-operator](https://liken.sh/sqlite/) for it, in the same namespace:

| `Database` | Holds | When the `Catalog` is deleted |
|---|---|---|
| `<catalog>-catalog` | The titles, the files, and their details. A walk of each `Library` makes them again. | Kubernetes deletes it. |
| `<catalog>-progress` | The watch history, which nothing can make again. | It stays. Delete it yourself if you want the history gone. |

When a `Database` of that name exists, `library-operator` takes it over
with its rows. It never deletes a `Database`. It also runs two pods for
the `Catalog`: the reporter, which publishes what the catalog holds, and
the recorder, which writes the watch history.

A `Catalog` name is at most 32 characters, because `library-operator` builds the names
of the objects it creates from it, and Kubernetes limits some of those
names to 63 characters.

This `Catalog` keeps both `Database`s on two nodes:

    apiVersion: library.liken.sh/v1alpha1
    kind: Catalog
    metadata:
      name: media
      namespace: media
    spec:
      storage:
        copies: 2
      progress:
        copies: 2

A namespace has exactly one `Catalog`. A `Library` in a namespace with no
`Catalog` waits until one exists, and more than one `Catalog` marks every
`Catalog` in the namespace `Blocked` and creates nothing.

| Annotation | Value | Effect |
|---|---|---|
| `library.liken.sh/media-read-only` | any but `false` | No `Job` of the namespace writes to a media volume. A walk still reads the media and writes the catalog. |

The namespace's shared catalog. Declare one Catalog in a namespace, and every Library in it writes into that catalog.

## spec

Where the catalog and the watch history are kept, and what the screens of the namespace show.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="spec--storage"></span>`storage` | [object](#specstorage) | no | The nodes that keep the catalog. The operator makes the `Database` `<catalog>-catalog`, or takes over the one that exists, and Kubernetes deletes it with the `Catalog`. Every node that runs a `Job` or a screen gets a copy too, while the pod runs. |
| <span id="spec--progress"></span>`progress` | [object](#specprogress) | no | The nodes that keep the watch history: who watched what, and how far. The operator makes the `Database` `<catalog>-progress`, or takes over the one that exists. Nothing can make its rows again, so it has no owner and stays when you delete the `Catalog`. Delete the `Database` yourself when you want the history gone. |
| <span id="spec--screens"></span>`screens` | [object](#specscreens) | no | The settings every screen pod in the namespace takes. |
| <span id="spec--jellyfin"></span>`jellyfin` | [object](#specjellyfin) | no | The Jellyfin server this namespace keeps playback progress with, in both directions. A Catalog that names one makes the operator run a pod and a Service named after the Catalog with the suffix -jellyfin, which mounts the progress `Database`. The pod records what Jellyfin reports there, and writes what a screen played back to Jellyfin. Omitted, the operator runs neither and deletes the previous pair. |
| <span id="spec--seasons"></span>`seasons` | [\[\]object](#specseasons) | no | The themes of the year that every screen in the namespace offers on its home page, each between two dates. The operator decides which titles belong to a theme when it scans a Library, and a screen shows a strip of them only between the dates. The list replaces the default, so name every season you want. An empty list, `[]`, turns the strips off. The dates are days in the household's time zone, which the media.liken.sh `MediaPreferences` sets. A change replaces the screen pods. |
| <span id="spec--subgenres"></span>`subgenres` | [\[\]object](#specsubgenres) | no | The subgenres that the home page shows, such as Heists or Time travel. There is no default: a `Catalog` that names no subgenre shows none. Start from the list in https://liken.sh/library/examples/subgenres.yaml, and read https://liken.sh/library/docs/guides/seasons-and-subgenres/ to choose and change the entries. A film or a series is in a subgenre when it has one of the `keywords`, when its pictures fit `picture`, or when it is a film no longer than `maxMinutes`. The next scan of each `Library` applies a change, and it opens no video and asks no provider. A strip needs at least 4 films or series, and the subgenres that have them take turns on the home page, four each day. A row of the home page has every subgenre with at least one film or series, every day. |

### spec.storage

The nodes that keep the catalog. The operator makes the `Database` `<catalog>-catalog`, or takes over the one that exists, and Kubernetes deletes it with the `Catalog`. Every node that runs a `Job` or a screen gets a copy too, while the pod runs.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="specstorage--copies"></span>`copies` | integer | no | Number of nodes that keep a copy of the catalog for good. Omitted, a `Database` that exists keeps its own count, and a new one has 1. With one copy, a lost disk takes the catalog with it, and a walk of each `Library` makes it again. |
| <span id="specstorage--nodeselector"></span>`nodeSelector` | [object](#specstoragenodeselector) | no | Nodes that keep it, as in `spec.durable.nodeSelector` of a `Database`. An empty selector matches all nodes. Omitted, a `Database` that exists keeps its own selector, and a new one selects the nodes with the label `node-role.kubernetes.io/control-plane`. |
| <span id="specstorage--tolerations"></span>`tolerations` | [\[\]object](#specstoragetolerations) | no | Taints of those nodes that the copies tolerate, as in `spec.tolerations` of a pod. Omitted, a `Database` that exists keeps its own, and a new one without a `nodeSelector` here tolerates the taint `node-role.kubernetes.io/control-plane`. |

#### spec.storage.nodeSelector

Nodes that keep it, as in `spec.durable.nodeSelector` of a `Database`. An empty selector matches all nodes. Omitted, a `Database` that exists keeps its own selector, and a new one selects the nodes with the label `node-role.kubernetes.io/control-plane`.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="specstoragenodeselector--matchlabels"></span>`matchLabels` | map[string]string | no | Each key must have the given value on the node. Omit for no equality tests. |
| <span id="specstoragenodeselector--matchexpressions"></span>`matchExpressions` | [\[\]object](#specstoragenodeselectormatchexpressions) | no | All requirements must match in addition to `matchLabels`. Defaults to none. |

#### spec.storage.nodeSelector.matchExpressions[]

All requirements must match in addition to `matchLabels`. Defaults to none.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="specstoragenodeselectormatchexpressions--key"></span>`key` | string | yes | Node label to test, including its optional prefix. |
| <span id="specstoragenodeselectormatchexpressions--operator"></span>`operator` | string | yes | Whether the label value belongs to a set or the label exists. One of: `In`, `NotIn`, `Exists`, `DoesNotExist`. |
| <span id="specstoragenodeselectormatchexpressions--values"></span>`values` | []string | no | Label values for `In` or `NotIn`. Omit for existence tests. |

#### spec.storage.tolerations[]

Taints of those nodes that the copies tolerate, as in `spec.tolerations` of a pod. Omitted, a `Database` that exists keeps its own, and a new one without a `nodeSelector` here tolerates the taint `node-role.kubernetes.io/control-plane`.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="specstoragetolerations--key"></span>`key` | string | no | Key of the taint. Omit it with `Exists` to tolerate every taint. |
| <span id="specstoragetolerations--operator"></span>`operator` | string | no | Whether the taint needs the given value. Defaults to `Equal`. One of: `Exists`, `Equal`. |
| <span id="specstoragetolerations--value"></span>`value` | string | no | Value of the taint for `Equal`. Defaults to the empty value. |
| <span id="specstoragetolerations--effect"></span>`effect` | string | no | Effect of the taint. Omit it to match every effect. One of: `NoSchedule`, `PreferNoSchedule`, `NoExecute`. |
| <span id="specstoragetolerations--tolerationseconds"></span>`tolerationSeconds` | integer | no | Seconds that a copy stays after a `NoExecute` taint appears. Omit it to stay for good. |

### spec.progress

The nodes that keep the watch history: who watched what, and how far. The operator makes the `Database` `<catalog>-progress`, or takes over the one that exists. Nothing can make its rows again, so it has no owner and stays when you delete the `Catalog`. Delete the `Database` yourself when you want the history gone.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="specprogress--copies"></span>`copies` | integer | no | Number of nodes that keep a copy of the watch history for good. Omitted, a `Database` that exists keeps its own count, and a new one has 1. Nothing makes the watch history again, so have 2 or more where the cluster has the nodes for it. |
| <span id="specprogress--nodeselector"></span>`nodeSelector` | [object](#specprogressnodeselector) | no | Nodes that keep it, as in `spec.durable.nodeSelector` of a `Database`. An empty selector matches all nodes. Omitted, the selector of `storage` applies, and without that one the same default. |
| <span id="specprogress--tolerations"></span>`tolerations` | [\[\]object](#specprogresstolerations) | no | Taints of those nodes that the copies tolerate, as in `spec.tolerations` of a pod. Omitted, the tolerations of `storage` apply, and without those the same default. |

#### spec.progress.nodeSelector

Nodes that keep it, as in `spec.durable.nodeSelector` of a `Database`. An empty selector matches all nodes. Omitted, the selector of `storage` applies, and without that one the same default.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="specprogressnodeselector--matchlabels"></span>`matchLabels` | map[string]string | no | Each key must have the given value on the node. Omit for no equality tests. |
| <span id="specprogressnodeselector--matchexpressions"></span>`matchExpressions` | [\[\]object](#specprogressnodeselectormatchexpressions) | no | All requirements must match in addition to `matchLabels`. Defaults to none. |

#### spec.progress.nodeSelector.matchExpressions[]

All requirements must match in addition to `matchLabels`. Defaults to none.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="specprogressnodeselectormatchexpressions--key"></span>`key` | string | yes | Node label to test, including its optional prefix. |
| <span id="specprogressnodeselectormatchexpressions--operator"></span>`operator` | string | yes | Whether the label value belongs to a set or the label exists. One of: `In`, `NotIn`, `Exists`, `DoesNotExist`. |
| <span id="specprogressnodeselectormatchexpressions--values"></span>`values` | []string | no | Label values for `In` or `NotIn`. Omit for existence tests. |

#### spec.progress.tolerations[]

Taints of those nodes that the copies tolerate, as in `spec.tolerations` of a pod. Omitted, the tolerations of `storage` apply, and without those the same default.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="specprogresstolerations--key"></span>`key` | string | no | Key of the taint. Omit it with `Exists` to tolerate every taint. |
| <span id="specprogresstolerations--operator"></span>`operator` | string | no | Whether the taint needs the given value. Defaults to `Equal`. One of: `Exists`, `Equal`. |
| <span id="specprogresstolerations--value"></span>`value` | string | no | Value of the taint for `Equal`. Defaults to the empty value. |
| <span id="specprogresstolerations--effect"></span>`effect` | string | no | Effect of the taint. Omit it to match every effect. One of: `NoSchedule`, `PreferNoSchedule`, `NoExecute`. |
| <span id="specprogresstolerations--tolerationseconds"></span>`tolerationSeconds` | integer | no | Seconds that a copy stays after a `NoExecute` taint appears. Omit it to stay for good. |

### spec.screens

The settings every screen pod in the namespace takes.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="specscreens--storageclassname"></span>`storageClassName` | string | no | The StorageClass that the art claim of each screen binds to. Omitted, the cluster's default binds it. A node-local class such as local-path is the right one, because a screen pod runs only on the machine that has its display. On such a class, a screen the scheduler refuses for five minutes loses its pod and its claim, and the next pass creates them again where the display is. On a per-node class the claim pins the pod to no node, and the operator never deletes it. |
| <span id="specscreens--artcache"></span>`artCache` | [object](#specscreensartcache) | no | The volume each screen's browser keeps its scaled art on: posters, backdrops, episode stills, logos, and headshots. A screen that restarts draws the wall from art it already scaled. The volume also has the browser's index of the dialogue. |

#### spec.screens.artCache

The volume each screen's browser keeps its scaled art on: posters, backdrops, episode stills, logos, and headshots. A screen that restarts draws the wall from art it already scaled. The volume also has the browser's index of the dialogue.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="specscreensartcache--size"></span>`size` | string | no | The size of each screen's art claim, in a binary unit such as 3Gi. The art takes at most this size less 1 GiB, which stays free for the index, or half of it on a claim smaller than 2Gi. A size change applies to new screens, not existing ones, because a bound claim's spec is immutable. Delete an existing screen's claim, and the next pass creates it at the new size. Default: `3Gi`. |

### spec.jellyfin

The Jellyfin server this namespace keeps playback progress with, in both directions. A Catalog that names one makes the operator run a pod and a Service named after the Catalog with the suffix -jellyfin, which mounts the progress `Database`. The pod records what Jellyfin reports there, and writes what a screen played back to Jellyfin. Omitted, the operator runs neither and deletes the previous pair.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="specjellyfin--url"></span>`url` | string | yes | The Jellyfin server's address on the cluster network, such as http://jellyfin.jellyfin.svc:8096. |
| <span id="specjellyfin--secretref"></span>`secretRef` | [object](#specjellyfinsecretref) | yes | The Secret in this namespace that holds a Jellyfin API key, and the key inside it. The API key is one an administrator issues on the server, because the pod writes the playback position of any user. |

#### spec.jellyfin.secretRef

The Secret in this namespace that holds a Jellyfin API key, and the key inside it. The API key is one an administrator issues on the server, because the pod writes the playback position of any user.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="specjellyfinsecretref--name"></span>`name` | string | yes | The Secret's name, in this Catalog's own namespace. |
| <span id="specjellyfinsecretref--key"></span>`key` | string | no | The key inside that Secret. When omitted, token. Default: `token`. |

### spec.seasons[]

The themes of the year that every screen in the namespace offers on its home page, each between two dates. The operator decides which titles belong to a theme when it scans a Library, and a screen shows a strip of them only between the dates. The list replaces the default, so name every season you want. An empty list, `[]`, turns the strips off. The dates are days in the household's time zone, which the media.liken.sh `MediaPreferences` sets. A change replaces the screen pods.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="specseasons--theme"></span>`theme` | string | yes | The theme: `christmas`, `halloween`, `thanksgiving`, `newyear`, `valentine`, `easter`, or `summer`. `summer` holds the big films that came out in a summer. One of: `christmas`, `halloween`, `thanksgiving`, `newyear`, `valentine`, `easter`, `summer`. |
| <span id="specseasons--from"></span>`from` | string | yes | The first day of the season: a date, as MM-DD, or a count of days from a holiday that moves each year. `thanksgiving` is the fourth Thursday of November, as in the United States, and `easter` is Easter Sunday of the Western churches. `thanksgiving+1` is the day after, and `easter-7` is a week before. The count goes up to 30 for `thanksgiving` and up to 60 for `easter`. A `from` later than the `to` makes a season that crosses the new year, such as 12-27 to 01-06. Pattern: `^((0[1-9]\|1[0-2])-(0[1-9]\|[12][0-9]\|3[01])\|thanksgiving([+-]([1-9]\|[12][0-9]\|30))?\|easter([+-]([1-9]\|[1-5][0-9]\|60))?)$`. |
| <span id="specseasons--to"></span>`to` | string | yes | The last day of the season, in the same forms as `from`. The day is part of the season. In a year when a holiday puts the last day before the first, the season has no days. Pattern: `^((0[1-9]\|1[0-2])-(0[1-9]\|[12][0-9]\|3[01])\|thanksgiving([+-]([1-9]\|[12][0-9]\|30))?\|easter([+-]([1-9]\|[1-5][0-9]\|60))?)$`. |

### spec.subgenres[]

The subgenres that the home page shows, such as Heists or Time travel. There is no default: a `Catalog` that names no subgenre shows none. Start from the list in https://liken.sh/library/examples/subgenres.yaml, and read https://liken.sh/library/docs/guides/seasons-and-subgenres/ to choose and change the entries. A film or a series is in a subgenre when it has one of the `keywords`, when its pictures fit `picture`, or when it is a film no longer than `maxMinutes`. The next scan of each `Library` applies a change, and it opens no video and asks no provider. A strip needs at least 4 films or series, and the subgenres that have them take turns on the home page, four each day. A row of the home page has every subgenre with at least one film or series, every day.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="specsubgenres--theme"></span>`theme` | string | yes | The key of the subgenre, such as `time-travel`: lowercase letters, digits, and hyphens. Each title of the strip is stored under it, so keep it when you change the `name`. The themes of `seasons` are not allowed here. |
| <span id="specsubgenres--name"></span>`name` | string | yes | The heading of the strip, as a person reads it, such as `Time travel`. A change shows after the next scan. |
| <span id="specsubgenres--keywords"></span>`keywords` | []string | no | The tags that put a film or a series in the subgenre. One of them is enough. Each is compared with a whole tag, without regard to case: `spy` matches the tag `Spy`, and not `spy film`. A tag is a keyword of TMDb's, a class of Wikidata's such as `heist film`, or a tag that a person wrote in the `.nfo` file. |
| <span id="specsubgenres--picture"></span>`picture` | string | no | What the pictures of a film must show. `BlackAndWhite` takes the films whose pictures have no color, as the `color` fact measured them from the trickplay images. A documentary and a film shorter than an hour are never in it. An entry with `keywords` or `maxMinutes` as well takes a title that fits any one of them. One of: `BlackAndWhite`. |
| <span id="specsubgenres--maxminutes"></span>`maxMinutes` | integer | no | The longest running time of a film in the subgenre, in minutes, such as `40` for a strip of short films. A film of exactly this many minutes is in it, and the seconds of the last minute don't count. The length is the longer of two: the running time in the film's `.nfo` file, and the length of its longest video. So a file that is cut short doesn't make a feature film a short one. A film with no known length is not in it, and neither is a series. An entry with `keywords` or `picture` as well takes a title that fits any one of them. |

## status

The two `Databases` of this `Catalog` and the screens that read them. Only the library operator writes it.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="status--catalog"></span>`catalog` | [object](#statuscatalog) | no | The `Database` of the catalog. Absent while the operator cannot read it. |
| <span id="status--progress"></span>`progress` | [object](#statusprogress) | no | The `Database` of the watch history. Absent while the operator cannot read it. |
| <span id="status--screens"></span>`screens` | [\[\]object](#statusscreens) | no | One entry per screen pod in the namespace, in Player order: the Player it draws for, the claim its art cache is on, the node it runs on, and its phase. A screen whose namespace has no single Catalog has its art on an emptyDir and names no claim. |
| <span id="status--jellyfin"></span>`jellyfin` | [object](#statusjellyfin) | no | The one-time backfill of the progress the namespace's Jellyfin server already held before this operator recorded it: the server it ran against, its current phase, and when it finished. Present only while spec.jellyfin names a server. |
| <span id="status--conditions"></span>`conditions` | [\[\]object](#statusconditions) | no | What the operator last saw, in the standard Kubernetes form. `Ready` is `True` when both `Databases` are ready and the reporter and the recorder have caught up with them. It is `False` with one of these reasons. `ManyCatalogs`: the namespace has more than one `Catalog`. `DatabasesNotServed`: sqlite-operator is not installed. `DatabaseNotReady`: a `Database` is not ready, and the message has its own words. `ProgressNotImported`: the claim `<catalog>-progress` of an earlier release exists and the progress `Database` has no play, so nothing is recorded until you import the watch history or delete the claim. `BrokerUnavailable`: the `Broker` that `LIBRARY_BROKER` names does not exist or has no `status.address`. `NameInUse`: a `ServiceAccount` or `RoleBinding` named `library-client` in the namespace was not created by the operator. `ServiceAccountNotCreated`: the API server refused the create of either. `PodPending` or `PodFailed`: the pod of the reporter or of the recorder does not run. `CatchingUp`: a copy does not have the newest rows yet. |

### status.catalog

The `Database` of the catalog. Absent while the operator cannot read it.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="statuscatalog--database"></span>`database` | string | no | The name of the `Database`, in this namespace. |
| <span id="statuscatalog--readykeepers"></span>`readyKeepers` | integer | no | How many of its durable copies are ready, as its own status says. |

### status.progress

The `Database` of the watch history. Absent while the operator cannot read it.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="statusprogress--database"></span>`database` | string | no | The name of the `Database`, in this namespace. |
| <span id="statusprogress--readykeepers"></span>`readyKeepers` | integer | no | How many of its durable copies are ready, as its own status says. |

### status.screens[]

One entry per screen pod in the namespace, in Player order: the Player it draws for, the claim its art cache is on, the node it runs on, and its phase. A screen whose namespace has no single Catalog has its art on an emptyDir and names no claim.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="statusscreens--player"></span>`player` | string | no | The Player the screen draws for. |
| <span id="statusscreens--artclaim"></span>`artClaim` | string | no | The claim the screen's art cache is on, or empty for a screen on an emptyDir. |
| <span id="statusscreens--node"></span>`node` | string | no | The node the screen pod runs on. On a node-local class it is the node its claim is bound to. |
| <span id="statusscreens--phase"></span>`phase` | string | no | The screen pod's phase, as the kubelet reports it. |

### status.jellyfin

The one-time backfill of the progress the namespace's Jellyfin server already held before this operator recorded it: the server it ran against, its current phase, and when it finished. Present only while spec.jellyfin names a server.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="statusjellyfin--server"></span>`server` | string | no | The server address the backfill ran against, from spec.jellyfin.url. A Catalog that changes the address runs the backfill again against the new one. |
| <span id="statusjellyfin--backfill"></span>`backfill` | string | no | The backfill's current phase. Pending waits for the recorder of the watch history to run. Running means the Job is running. Failed means the Job failed past its backoff limit, and the operator deletes it and creates it again after a wait that doubles each time. Finished means the Job exited zero. To run the backfill again against the same server, clear status.jellyfin. |
| <span id="statusjellyfin--backfilled"></span>`backfilled` | string | no | When the backfill finished, in UTC. Absent until it did. |

### status.conditions[]

What the operator last saw, in the standard Kubernetes form. `Ready` is `True` when both `Databases` are ready and the reporter and the recorder have caught up with them. It is `False` with one of these reasons. `ManyCatalogs`: the namespace has more than one `Catalog`. `DatabasesNotServed`: sqlite-operator is not installed. `DatabaseNotReady`: a `Database` is not ready, and the message has its own words. `ProgressNotImported`: the claim `<catalog>-progress` of an earlier release exists and the progress `Database` has no play, so nothing is recorded until you import the watch history or delete the claim. `BrokerUnavailable`: the `Broker` that `LIBRARY_BROKER` names does not exist or has no `status.address`. `NameInUse`: a `ServiceAccount` or `RoleBinding` named `library-client` in the namespace was not created by the operator. `ServiceAccountNotCreated`: the API server refused the create of either. `PodPending` or `PodFailed`: the pod of the reporter or of the recorder does not run. `CatchingUp`: a copy does not have the newest rows yet.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="statusconditions--type"></span>`type` | string | yes | The check this entry reports, in CamelCase. It is the key of this list. Pattern: `^([a-z0-9]([-a-z0-9]*[a-z0-9])?(\.[a-z0-9]([-a-z0-9]*[a-z0-9])?)*/)?(([A-Za-z0-9][-A-Za-z0-9_.]*)?[A-Za-z0-9])$`. |
| <span id="statusconditions--status"></span>`status` | string | yes | The condition's status. True is the healthy status, and Unknown means the operator cannot tell yet. One of: `True`, `False`, `Unknown`. |
| <span id="statusconditions--observedgeneration"></span>`observedGeneration` | integer | no | The metadata.generation that this condition reflects. |
| <span id="statusconditions--reason"></span>`reason` | string | no | One CamelCase word for why the condition has this status, for a program to match on. Pattern: `^[A-Za-z]([A-Za-z0-9_,:]*[A-Za-z0-9_])?$`. |
| <span id="statusconditions--message"></span>`message` | string | no | The same reason, as a sentence for a person to read. |
| <span id="statusconditions--lasttransitiontime"></span>`lastTransitionTime` | string | yes | When the status last changed. A change of the reason or the message alone does not move it. |
