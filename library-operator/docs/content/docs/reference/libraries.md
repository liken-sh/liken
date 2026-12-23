---
title: Libraries
weight: 10
toc: true
---

<!-- Generated from deploy/libraries-crd.yaml by crdref. Do not edit. -->

# `Library`

A `Library` is one root directory on one volume, holding media of one
kind. It names a `PersistentVolumeClaim` in its namespace, a directory
inside it, and the kind that directory holds. The operator reconciles
it into `Job`s, one at a time, that walk the volume into the
namespace's catalog and fill in what the walk found, and it reports
back what the catalog holds: how many titles, how many folders the walk
could not identify, and when it last walked. An import can rescan
folders at once through the webhook address in the status.

A `Library` name is at most 32 characters. The name starts the name
of each `Job` the `Library` runs, and the pods of those `Job`s take
hostnames that Kubernetes limits to 63 characters.

A namespace may hold many libraries, of any mix of kinds, and one
volume may hold several libraries, each with its own root. The kind
and the storage are immutable: a different volume or a different kind
is a different `Library`.

    apiVersion: library.liken.sh/v1alpha1
    kind: Library
    metadata:
      name: movies
      namespace: media
    spec:
      storage:
        claim: movies
        root: /
      kind: movies
      movies: {}

The block named by `kind` must be present and the other kinds' blocks
must not. Each block holds that kind's own settings, and an empty
block is a complete one.

A Library is media of one kind, indexed into the catalog the screens read. Every kind covers one volume, a Library of franchises included: its volume holds one directory per franchise, and it names a second claim for the art the scan downloads. Create one for each volume and kind you hold.

## spec

The storage this library covers, the kind of media it holds, and the settings for that kind.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="spec--storage"></span>`storage` | [object](#specstorage) | yes | Where the media is: a claim, and a directory inside it. A franchises library names the claim that holds its checkout here, one directory per franchise, and names the claim for its art under spec.franchises.art. |
| <span id="spec--kind"></span>`kind` | string | yes | What this library holds. The kind selects the scanner that walks the storage and the shape the catalog stores each title in. The settings block of the same name must be present, and no other. One of: `movies`, `series`, `franchises`. |
| <span id="spec--movies"></span>`movies` | [object](#specmovies) | no | The settings for a library of movies, one folder per title. Present exactly when kind is movies, and empty is a complete block: every setting has a default. |
| <span id="spec--series"></span>`series` | [object](#specseries) | no | The settings for a library of series, one folder per series with a folder per season inside it. Present exactly when kind is series, and empty is a complete block. |
| <span id="spec--franchises"></span>`franchises` | [object](#specfranchises) | no | The settings for a library of franchises: one directory per franchise on the storage claim, each with a franchise.yaml, and the claim the scan writes the art into. Present exactly when the kind is franchises, and the art claim is its one required setting. |
| <span id="spec--sources"></span>`sources` | []string | no | The MetadataProviders in this namespace to ask about a title, by name, in the order they are asked: for each fact, the first provider in the list that serves it and is Ready is the one asked. The Sources condition reports a name that resolves to no provider, or a list where none serves a fact this library needs. A library that omits the list runs only the facts that need no provider. |
| <span id="spec--scan"></span>`scan` | [object](#specscan) | no | When the full walk of this library runs. |
| <span id="spec--trickplay"></span>`trickplay` | [object](#spectrickplay) | no | The thumbnail sheets a scrub bar reads, built beside each video from the file alone, with no provider, in the folder layout Jellyfin reads and writes. |
| <span id="spec--trailers"></span>`trailers` | [object](#spectrailers) | no | The trailer files this library pulls beside its titles, from the links the trailer fact recorded. |
| <span id="spec--appearances"></span>`appearances` | [object](#specappearances) | no | Which credited actor is on screen at each second of each feature, found by matching the faces in the video with the actors' headshots, and written to a file beside the feature. The fact asks no provider. |
| <span id="spec--color"></span>`color` | [object](#speccolor) | no | Which films are in black and white, measured from the trickplay tiles beside each film. The fact asks no provider and opens no video. |
| <span id="spec--dialogue"></span>`dialogue` | [object](#specdialogue) | no | The words spoken in each video, as a text file beside it that a screen can search. The fact asks no provider and decodes nothing. |
| <span id="spec--titles"></span>`titles` | [object](#spectitles) | no | The text on screen in each second of the end of each video, written to a file beside the video. The second that a video's end titles start is placed from this reading. The fact asks no provider. |
| <span id="spec--languages"></span>`languages` | []string | no | The languages this library prefers, most preferred first, as tags such as en or en-US. Enrichment ranks a trailer in one of these languages above one in another. The list goes before the household's audio languages from MediaPreferences, and a library that names none takes the household's list alone. |
| <span id="spec--ignore"></span>`ignore` | []string | no | Path components to skip. The scanner leaves out any folder whose name matches an entry, and everything under it, so a volume's non-media folders such as a recycle bin or a staging directory stay out of the catalog. |
| <span id="spec--refresh"></span>`refresh` | map[string]string | no | One time per refresh target. A key named for a fact, by the names status.gaps uses, makes that fact ask again: an attempt whose time is before the refresh does not count, so the title needs the fact again although its file and its rows are there, the fact asks a provider again, and it rewrites its own files and rows in place. The key scan asks for one full walk of the library, and a walk that starts at or after the time answers it. Nothing is deleted, and a target this map does not name is untouched. A time that has not come yet waits, and the work runs once when it arrives. |
| <span id="spec--retry"></span>`retry` | map[string]string | no | One time per fact, by the names status.gaps uses. An attempt of that fact whose time is before the retry and whose result is not found does not count, so each title the fact missed or failed on needs the fact again, and the fact asks for it again. An attempt that found its answer still counts, so the retry does not reopen the titles the fact answered, and their files and rows stay. Use it after a fault that made a fact miss titles is fixed. Nothing is deleted, and a fact this map does not name is untouched. A time that has not come yet waits, and the work runs once when it arrives. |
| <span id="spec--webhooks"></span>`webhooks` | [\[\]object](#specwebhooks) | no | The addresses that a walk `Job` of this library posts to after it adds or replaces a video. The `Job`'s close container sends one `POST` to each address, with one JSON document that lists every movie or series the walk changed and the catalog's rows of each one. It sends the request after a catalog pod holds those rows, so each title in the document is ready to play. A walk that changes no video sends nothing, and so does the first walk of a `Library`, which catalogs what the volume already held. The webhooks guide describes the document. |
| <span id="spec--containers"></span>`containers` | [object](#speccontainers) | no | The CPU and memory of each container that the `Job`s of this library run, under the name the container has in the pod. A field you leave out keeps the number the operator's build uses, so a `Library` that names none builds the pods it builds today. The request is what the scheduler places the pod by, and the limit is the ceiling the kernel ends the container at. The soft limit of a Go container follows its memory limit, 32Mi under it. There is no `limits.cpu`, because a CPU limit only throttles a decode. |

### spec.storage

Where the media is: a claim, and a directory inside it. A franchises library names the claim that holds its checkout here, one directory per franchise, and names the claim for its art under spec.franchises.art.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="specstorage--claim"></span>`claim` | string | yes | The PersistentVolumeClaim in this namespace that holds the media. Any volume the cluster can mount will do, an NFS export or a CSI volume or a disk on one node. Every scanner mounts it read-only and writes nothing to it. The operator reads the PersistentVolume behind the claim and reports it in the status, because playing a title needs to know how the volume is served. |
| <span id="specstorage--root"></span>`root` | string | no | The directory inside the claim this library starts at, as an absolute path from the root of the volume. One volume may hold several libraries, each with its own root, such as /movies beside /kids-movies. Omitted, it is /, the whole volume. Default: `/`. |

### spec.movies

The settings for a library of movies, one folder per title. Present exactly when kind is movies, and empty is a complete block: every setting has a default.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="specmovies--image"></span>`image` | string | no | The scanner image to run in place of the one this project ships for movies. Set it to run a scanner of your own, which must speak the scanner contract: mount the volume read-only, write through the catalog sidecar, and write its runs row last. Omitted, the operator runs the project's own image. |

### spec.series

The settings for a library of series, one folder per series with a folder per season inside it. Present exactly when kind is series, and empty is a complete block.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="specseries--image"></span>`image` | string | no | The scanner image to run in place of the one this project ships for series, on the same terms as the movies image. |

### spec.franchises

The settings for a library of franchises: one directory per franchise on the storage claim, each with a franchise.yaml, and the claim the scan writes the art into. Present exactly when the kind is franchises, and the art claim is its one required setting.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="specfranchises--image"></span>`image` | string | no | The scanner image to run in place of the one this project ships for franchises, on the same terms as the movies image. |
| <span id="specfranchises--art"></span>`art` | [object](#specfranchisesart) | yes | Where the art the scan downloads lands. The storage claim holds the checkout and is read-only, so the art needs a claim of its own, and a screen reads this library's art from that claim. |

#### spec.franchises.art

Where the art the scan downloads lands. The storage claim holds the checkout and is read-only, so the art needs a claim of its own, and a screen reads this library's art from that claim.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="specfranchisesart--claim"></span>`claim` | string | yes | The PersistentVolumeClaim in this namespace that the scan writes the art into, under one directory per franchise with Kodi's names. The Job of this library mounts it writable, and a screen mounts it read-only. The Job and every screen that shows this library mount it at once, so it has to allow that. |

### spec.scan

When the full walk of this library runs.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="specscan--schedule"></span>`schedule` | string | no | The cron expression the full walk runs on, in the form a CronJob takes, in UTC unless it starts with a CRON_TZ= prefix; omitted, once an hour on the hour. The operator starts the walk when a time in the schedule has passed since the last walk started and no Job of this library runs. An expression the operator cannot read sets Ready to False with the reason ScheduleInvalid, and no walk starts on a schedule. Default: `0 * * * *`. |

### spec.trickplay

The thumbnail sheets a scrub bar reads, built beside each video from the file alone, with no provider, in the folder layout Jellyfin reads and writes.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="spectrickplay--enabled"></span>`enabled` | boolean | no | Off by default, because a first pass reads every feature in the library end to end, which is hours of CPU for a library of any size. Only a title's feature gets sheets, and no trailer, extra, sample, or theme does. Turned on, the operator starts a trickplay worker Job when a Job of this library ends with features that still need sheets. The worker is an Indexed Job with one index, and one pod, per feature, and no walk or rescan of the library waits for it. The catalog shows a feature's sheets within seconds of its pod finishing. Turned off while a trickplay worker runs, the operator deletes the worker and its pods, and the features it did not reach wait until the fact is turned on again. Default: `false`. |
| <span id="spectrickplay--gpuresourceclaimtemplate"></span>`gpuResourceClaimTemplate` | string | no | The name of a ResourceClaimTemplate in the Library's namespace. Each pod of the trickplay worker gets its own ResourceClaim from this template, and the pod decodes on the render node the claim allocates. A file the render node will not decode is decoded again in software. The cluster owner writes the template, so the claim can take any shape that dynamic resource allocation allows, and the operator checks only whether the template exists. While it does not exist, the operator starts no trickplay worker, and the GPUClaimTemplates condition names the template. Unset, the worker's pods carry no claim and decode in software. |
| <span id="spectrickplay--parallelism"></span>`parallelism` | integer | no | How many pods of the trickplay worker Job run at once, each on its own feature. A change reaches a trickplay worker that runs, and the Job controller starts or stops pods to match it. When a pod ends, the Job controller starts the pod of the next index. Each pod gets its own ResourceClaim from the template that gpuResourceClaimTemplate names. The pods prefer different nodes and share a node when no other node can take them. A failed index is retried on its own feature, up to twice, and the other pods keep their work. An index that still fails leaves the others to finish, and the Job then ends Failed. The cap of 16 keeps one typing error from starting hundreds of pods at once. Default: `1`. |
| <span id="spectrickplay--videosperjob"></span>`videosPerJob` | integer | no | The most features one trickplay worker Job takes, one index each. A worker takes the newest features that still need sheets, and a worker that a later library Job starts takes the rest. A smaller cap lets each worker end before the worker Job's 24-hour deadline, and a feature imported during a long backlog waits for one short worker and not for the whole backlog. A change reaches the next worker the operator starts, and a worker that runs keeps the features it has. status.gaps still counts every feature that needs sheets. Unset, one worker takes every feature that needs sheets. One worker takes at most 10,000 features either way. |

### spec.trailers

The trailer files this library pulls beside its titles, from the links the trailer fact recorded.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="spectrailers--enabled"></span>`enabled` | boolean | no | Off by default, because every title pulls a video file of tens of megabytes onto the library volume. Turned on, the Job of this library runs a trailer-files container, which pulls one trailer per title: the highest-scored trailer whose site it can fetch from, at the tallest height the title's own feature allows, remuxed and checked before it lands under the title's trailers folder. The container starts no new title after fifteen minutes of one run, and the next Job continues with the titles that remain. Default: `false`. |

### spec.appearances

Which credited actor is on screen at each second of each feature, found by matching the faces in the video with the actors' headshots, and written to a file beside the feature. The fact asks no provider.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="specappearances--enabled"></span>`enabled` | boolean | no | Off by default, because a first pass decodes every frame of every feature in the library, which takes minutes for each film on a GPU and longer in software. A feature needs this fact when the probe gave it a length and its title credits at least one actor with a headshot. An episode takes its series' cast. Turned on, the operator starts an appearances worker Job when a Job of this library ends with features that still need this fact. The worker is an Indexed Job with one index, and one pod, per feature, and no walk or rescan of the library waits for it. A result stays until the file at its path is replaced. Turned off while an appearances worker runs, the operator deletes the worker and its pods, and the features it did not reach wait until the fact is turned on again. Default: `false`. |
| <span id="specappearances--gpuresourceclaimtemplate"></span>`gpuResourceClaimTemplate` | string | no | The name of a ResourceClaimTemplate in the Library's namespace. Each pod of the appearances worker gets its own ResourceClaim from this template, and the pod decodes and scales video on the render node the claim allocates. A file the render node will not decode is decoded again in software. The cluster owner writes the template, so the claim can take any shape that dynamic resource allocation allows, and the operator checks only whether the template exists. While it does not exist, the operator starts no appearances worker, and the GPUClaimTemplates condition names the template. Unset, the worker's pods carry no claim and do both on the CPU. |
| <span id="specappearances--parallelism"></span>`parallelism` | integer | no | How many pods of the appearances worker Job run at once, each on its own feature. A change reaches an appearances worker that runs, and the Job controller starts or stops pods to match it. When a pod ends, the Job controller starts the pod of the next index. Each pod gets its own ResourceClaim from the template that gpuResourceClaimTemplate names. The pods prefer different nodes and share a node when no other node can take them. A failed index is retried on its own feature, up to twice, and the other pods keep their work. An index that still fails leaves the others to finish, and the Job then ends Failed. The cap of 16 keeps one typing error from starting hundreds of pods at once. Default: `1`. |
| <span id="specappearances--videosperjob"></span>`videosPerJob` | integer | no | The most features one appearances worker Job takes, one index each. A worker takes the newest features that still need this fact, and a worker that a later library Job starts takes the rest. A smaller cap lets each worker end before the worker Job's 24-hour deadline, and a feature imported during a long backlog waits for one short worker and not for the whole backlog. A change reaches the next worker the operator starts, and a worker that runs keeps the features it has. status.gaps still counts every feature that needs this fact. Unset, one worker takes every feature that needs this fact. One worker takes at most 10,000 features either way. |

### spec.color

Which films are in black and white, measured from the trickplay tiles beside each film. The fact asks no provider and opens no video.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="speccolor--enabled"></span>`enabled` | boolean | no | On by default. The Job of a library of movies reads the narrowest tiles of each film, about 4 MB for each film, once, and writes what it measured to .liken/color.yaml in the folder of the film. Turned off, the fact reads no tiles and writes no record, status.gaps does not count it, and the catalog still uses the records that another cluster wrote to the volume. Turn it off where two clusters read one volume and only one of them writes to it. Default: `true`. |

### spec.dialogue

The words spoken in each video, as a text file beside it that a screen can search. The fact asks no provider and decodes nothing.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="specdialogue--enabled"></span>`enabled` | boolean | no | On by default. For a video with no subtitle file beside it, the Job of this library reads a text subtitle track out of the video, in each language that the household reads subtitles in, and writes it under .liken/dialogue in the folder of the video. This costs a few megabytes of reads for each video, once. Turned off, the fact writes no text and no record, status.gaps does not count it, and the catalog still lists the texts that another cluster wrote to the volume, so a screen can search them. Turn it off where two clusters read one volume and only one of them writes to it. Default: `true`. |

### spec.titles

The text on screen in each second of the end of each video, written to a file beside the video. The second that a video's end titles start is placed from this reading. The fact asks no provider.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="spectitles--enabled"></span>`enabled` | boolean | no | Off by default, because a first pass decodes the end of every video in the library. A video needs this fact when it is the main video of a title and the probe gave it a length. Turned on, the operator starts a titles worker Job when a Job of this library ends with videos that still need this fact. The worker is an Indexed Job with one index, and one pod, per video, and no walk or rescan of the library waits for it. A result stays until the file at its path is replaced. Turned off while a titles worker runs, the operator deletes the worker and its pods, and the videos it did not reach wait until the fact is turned on again. Default: `false`. |
| <span id="spectitles--gpuresourceclaimtemplate"></span>`gpuResourceClaimTemplate` | string | no | The name of a ResourceClaimTemplate in the Library's namespace. Each pod of the titles worker gets its own ResourceClaim from this template, and the pod decodes and scales video on the render node the claim allocates. Text recognition runs on the CPU either way. A file the render node will not decode is decoded again in software. The cluster owner writes the template, so the claim can take any shape that dynamic resource allocation allows, and the operator checks only whether the template exists. While it does not exist, the operator starts no titles worker, and the GPUClaimTemplates condition names the template. Unset, the worker's pods carry no claim and decode in software. |
| <span id="spectitles--parallelism"></span>`parallelism` | integer | no | How many pods of the titles worker Job run at once, each on its own video. A change reaches a titles worker that runs, and the Job controller starts or stops pods to match it. When a pod ends, the Job controller starts the pod of the next index. Each pod gets its own ResourceClaim from the template that gpuResourceClaimTemplate names. The pods prefer different nodes and share a node when no other node can take them. A failed index is retried on its own video, up to twice, and the other pods keep their work. An index that still fails leaves the others to finish, and the Job then ends Failed. The cap of 16 keeps one typing error from starting hundreds of pods at once. Default: `1`. |
| <span id="spectitles--videosperjob"></span>`videosPerJob` | integer | no | The most videos one titles worker Job takes, one index each. A worker takes the newest videos that still need this fact, and a worker that a later library Job starts takes the rest. A smaller cap lets each worker end before the worker Job's 24-hour deadline, and a video imported during a long backlog waits for one short worker and not for the whole backlog. A change reaches the next worker the operator starts, and a worker that runs keeps the videos it has. status.gaps still counts every video that needs this fact. Unset, one worker takes every video that needs this fact. One worker takes at most 10,000 videos either way. |

### spec.webhooks[]

The addresses that a walk `Job` of this library posts to after it adds or replaces a video. The `Job`'s close container sends one `POST` to each address, with one JSON document that lists every movie or series the walk changed and the catalog's rows of each one. It sends the request after a catalog pod holds those rows, so each title in the document is ready to play. A walk that changes no video sends nothing, and so does the first walk of a `Library`, which catalogs what the volume already held. The webhooks guide describes the document.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="specwebhooks--url"></span>`url` | string | yes | The address to post to, over `http` or `https`. The `Job`'s pod sends the request, so the address must be reachable from this namespace. Pattern: `^https?://`. |
| <span id="specwebhooks--secretref"></span>`secretRef` | [object](#specwebhookssecretref) | no | The key of a `Secret` in this namespace whose value the request carries as `Authorization: Bearer <value>`, for a receiver that checks who posts. |

#### spec.webhooks[].secretRef

The key of a `Secret` in this namespace whose value the request carries as `Authorization: Bearer <value>`, for a receiver that checks who posts.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="specwebhookssecretref--name"></span>`name` | string | yes | The name of the `Secret`. |
| <span id="specwebhookssecretref--key"></span>`key` | string | no | The key inside the `Secret`. Default: `token`. |

### spec.containers

The CPU and memory of each container that the `Job`s of this library run, under the name the container has in the pod. A field you leave out keeps the number the operator's build uses, so a `Library` that names none builds the pods it builds today. The request is what the scheduler places the pod by, and the limit is the ceiling the kernel ends the container at. The soft limit of a Go container follows its memory limit, 32Mi under it. There is no `limits.cpu`, because a CPU limit only throttles a decode.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="speccontainers--scan"></span>`scan` | [object](#speccontainersscan) | no | The walk of the volume. Its limit is wide because a walk reads eight title folders at once and holds each one whole, so eight long series set its peak. Unset, the build asks for a CPU request of 10m, a memory request of 32Mi, and a memory limit of 128Mi. |
| <span id="speccontainers--probe"></span>`probe` | [object](#speccontainersprobe) | no | Measures each video's active area with `ffmpeg` and `ffprobe`, which hold a decoded frame. Its limit is wide because a 3840x2160 HEVC frame needs more than 256Mi. Unset, the build asks for a CPU request of 10m, a memory request of 32Mi, and a memory limit of 512Mi. |
| <span id="speccontainers--arrival"></span>`arrival` | [object](#speccontainersarrival) | no | Records the files that arrived. Unset, the build asks for a CPU request of 10m, a memory request of 32Mi, and a memory limit of 64Mi. |
| <span id="speccontainers--identity"></span>`identity` | [object](#speccontainersidentity) | no | Matches each title to a provider's id. Unset, the build asks for a CPU request of 10m, a memory request of 32Mi, and a memory limit of 64Mi. |
| <span id="speccontainers--nfo"></span>`nfo` | [object](#speccontainersnfo) | no | Asks the providers and writes the `.nfo` files. Unset, the build asks for a CPU request of 10m, a memory request of 32Mi, and a memory limit of 64Mi. |
| <span id="speccontainers--art"></span>`art` | [object](#speccontainersart) | no | Holds an image while it writes it. Unset, the build asks for a CPU request of 10m, a memory request of 32Mi, and a memory limit of 256Mi. |
| <span id="speccontainers--trailer"></span>`trailer` | [object](#speccontainerstrailer) | no | Asks the providers for trailer links. Unset, the build asks for a CPU request of 10m, a memory request of 32Mi, and a memory limit of 64Mi. |
| <span id="speccontainers--marks"></span>`marks` | [object](#speccontainersmarks) | no | Reads the marks for where the end titles and the intro start. Unset, the build asks for a CPU request of 10m, a memory request of 32Mi, and a memory limit of 64Mi. |
| <span id="speccontainers--color"></span>`color` | [object](#speccontainerscolor) | no | Measures from the trickplay tiles of each film whether it is in black and white, in a library of movies. Unset, the build asks for a CPU request of 10m, a memory request of 32Mi, and a memory limit of 128Mi. |
| <span id="speccontainers--dialogue"></span>`dialogue` | [object](#speccontainersdialogue) | no | Reads the words spoken in each video into a text file that a screen can search. Unset, the build asks for a CPU request of 10m, a memory request of 32Mi, and a memory limit of 128Mi. |
| <span id="speccontainers--contributors"></span>`contributors` | [object](#speccontainerscontributors) | no | Writes the credited people. Unset, the build asks for a CPU request of 10m, a memory request of 32Mi, and a memory limit of 64Mi. |
| <span id="speccontainers--trailer-files"></span>`trailer-files` | [object](#speccontainerstrailer-files) | no | Downloads one trailer file beside each title and holds it while it writes it. Unset, the build asks for a CPU request of 10m, a memory request of 32Mi, and a memory limit of 256Mi. |
| <span id="speccontainers--close"></span>`close` | [object](#speccontainersclose) | no | Writes the walk's webhook document one title at a time and posts it. Unset, the build asks for a CPU request of 10m, a memory request of 32Mi, and a memory limit of 64Mi. |
| <span id="speccontainers--catalog"></span>`catalog` | [object](#speccontainerscatalog) | no | The Corrosion agent of the library's `Job`. Its limit is wide because the first sync onto an empty per-node claim receives changesets faster than SQLite applies them. Unset, the build asks for a CPU request of 10m, a memory request of 64Mi, and a memory limit of 1Gi. |
| <span id="speccontainers--cleanup"></span>`cleanup` | [object](#speccontainerscleanup) | no | Sweeps a deleted library's rows out of the namespace's catalog. Unset, the build asks for a CPU request of 10m, a memory request of 32Mi, and a memory limit of 64Mi. |
| <span id="speccontainers--trickplay"></span>`trickplay` | [object](#speccontainerstrickplay) | no | Decodes each video to build the scrub bar's sheets. Its CPU request is wide because `ffmpeg` starts a decoder thread for each core of the node. Unset, the build asks for a CPU request of 500m, a memory request of 32Mi, and a memory limit of 768Mi. |
| <span id="speccontainers--appearances"></span>`appearances` | [object](#speccontainersappearances) | no | Decodes every frame of a feature and runs the face models. Unset, the build asks for a CPU request of 1, a memory request of 32Mi, and a memory limit of 1536Mi. |
| <span id="speccontainers--titles"></span>`titles` | [object](#speccontainerstitles) | no | Reads the text on screen in the last minutes of each video. Unset, the build asks for a CPU request of 1, a memory request of 32Mi, and a memory limit of 1536Mi. |
| <span id="speccontainers--titles-fit"></span>`titles-fit` | [object](#speccontainerstitles-fit) | no | Fits the model that places end titles. It holds every marked second of the library in memory, so its memory grows with the library. Unset, the build asks for a CPU request of 1, a memory request of 32Mi, and a memory limit of 4Gi. |
| <span id="speccontainers--titles-place"></span>`titles-place` | [object](#speccontainerstitles-place) | no | Places the end titles of each video from that model. Unset, the build asks for a CPU request of 1, a memory request of 32Mi, and a memory limit of 1Gi. |

#### spec.containers.scan

The walk of the volume. Its limit is wide because a walk reads eight title folders at once and holds each one whole, so eight long series set its peak. Unset, the build asks for a CPU request of 10m, a memory request of 32Mi, and a memory limit of 128Mi.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="speccontainersscan--requests"></span>`requests` | [object](#speccontainersscanrequests) | no | What the scheduler places the pod by. |
| <span id="speccontainersscan--limits"></span>`limits` | [object](#speccontainersscanlimits) | no | The ceiling the kernel ends the container at. |

#### spec.containers.scan.requests

What the scheduler places the pod by.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="speccontainersscanrequests--cpu"></span>`cpu` | string | no | The CPU request, such as 10m. |
| <span id="speccontainersscanrequests--memory"></span>`memory` | string | no | The memory request, such as 32Mi. |

#### spec.containers.scan.limits

The ceiling the kernel ends the container at.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="speccontainersscanlimits--memory"></span>`memory` | string | no | The memory limit, such as 128Mi. |

#### spec.containers.probe

Measures each video's active area with `ffmpeg` and `ffprobe`, which hold a decoded frame. Its limit is wide because a 3840x2160 HEVC frame needs more than 256Mi. Unset, the build asks for a CPU request of 10m, a memory request of 32Mi, and a memory limit of 512Mi.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="speccontainersprobe--requests"></span>`requests` | [object](#speccontainersproberequests) | no | What the scheduler places the pod by. |
| <span id="speccontainersprobe--limits"></span>`limits` | [object](#speccontainersprobelimits) | no | The ceiling the kernel ends the container at. |

#### spec.containers.probe.requests

What the scheduler places the pod by.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="speccontainersproberequests--cpu"></span>`cpu` | string | no | The CPU request, such as 10m. |
| <span id="speccontainersproberequests--memory"></span>`memory` | string | no | The memory request, such as 32Mi. |

#### spec.containers.probe.limits

The ceiling the kernel ends the container at.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="speccontainersprobelimits--memory"></span>`memory` | string | no | The memory limit, such as 512Mi. |

#### spec.containers.arrival

Records the files that arrived. Unset, the build asks for a CPU request of 10m, a memory request of 32Mi, and a memory limit of 64Mi.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="speccontainersarrival--requests"></span>`requests` | [object](#speccontainersarrivalrequests) | no | What the scheduler places the pod by. |
| <span id="speccontainersarrival--limits"></span>`limits` | [object](#speccontainersarrivallimits) | no | The ceiling the kernel ends the container at. |

#### spec.containers.arrival.requests

What the scheduler places the pod by.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="speccontainersarrivalrequests--cpu"></span>`cpu` | string | no | The CPU request, such as 10m. |
| <span id="speccontainersarrivalrequests--memory"></span>`memory` | string | no | The memory request, such as 32Mi. |

#### spec.containers.arrival.limits

The ceiling the kernel ends the container at.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="speccontainersarrivallimits--memory"></span>`memory` | string | no | The memory limit, such as 64Mi. |

#### spec.containers.identity

Matches each title to a provider's id. Unset, the build asks for a CPU request of 10m, a memory request of 32Mi, and a memory limit of 64Mi.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="speccontainersidentity--requests"></span>`requests` | [object](#speccontainersidentityrequests) | no | What the scheduler places the pod by. |
| <span id="speccontainersidentity--limits"></span>`limits` | [object](#speccontainersidentitylimits) | no | The ceiling the kernel ends the container at. |

#### spec.containers.identity.requests

What the scheduler places the pod by.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="speccontainersidentityrequests--cpu"></span>`cpu` | string | no | The CPU request, such as 10m. |
| <span id="speccontainersidentityrequests--memory"></span>`memory` | string | no | The memory request, such as 32Mi. |

#### spec.containers.identity.limits

The ceiling the kernel ends the container at.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="speccontainersidentitylimits--memory"></span>`memory` | string | no | The memory limit, such as 64Mi. |

#### spec.containers.nfo

Asks the providers and writes the `.nfo` files. Unset, the build asks for a CPU request of 10m, a memory request of 32Mi, and a memory limit of 64Mi.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="speccontainersnfo--requests"></span>`requests` | [object](#speccontainersnforequests) | no | What the scheduler places the pod by. |
| <span id="speccontainersnfo--limits"></span>`limits` | [object](#speccontainersnfolimits) | no | The ceiling the kernel ends the container at. |

#### spec.containers.nfo.requests

What the scheduler places the pod by.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="speccontainersnforequests--cpu"></span>`cpu` | string | no | The CPU request, such as 10m. |
| <span id="speccontainersnforequests--memory"></span>`memory` | string | no | The memory request, such as 32Mi. |

#### spec.containers.nfo.limits

The ceiling the kernel ends the container at.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="speccontainersnfolimits--memory"></span>`memory` | string | no | The memory limit, such as 64Mi. |

#### spec.containers.art

Holds an image while it writes it. Unset, the build asks for a CPU request of 10m, a memory request of 32Mi, and a memory limit of 256Mi.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="speccontainersart--requests"></span>`requests` | [object](#speccontainersartrequests) | no | What the scheduler places the pod by. |
| <span id="speccontainersart--limits"></span>`limits` | [object](#speccontainersartlimits) | no | The ceiling the kernel ends the container at. |

#### spec.containers.art.requests

What the scheduler places the pod by.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="speccontainersartrequests--cpu"></span>`cpu` | string | no | The CPU request, such as 10m. |
| <span id="speccontainersartrequests--memory"></span>`memory` | string | no | The memory request, such as 32Mi. |

#### spec.containers.art.limits

The ceiling the kernel ends the container at.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="speccontainersartlimits--memory"></span>`memory` | string | no | The memory limit, such as 256Mi. |

#### spec.containers.trailer

Asks the providers for trailer links. Unset, the build asks for a CPU request of 10m, a memory request of 32Mi, and a memory limit of 64Mi.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="speccontainerstrailer--requests"></span>`requests` | [object](#speccontainerstrailerrequests) | no | What the scheduler places the pod by. |
| <span id="speccontainerstrailer--limits"></span>`limits` | [object](#speccontainerstrailerlimits) | no | The ceiling the kernel ends the container at. |

#### spec.containers.trailer.requests

What the scheduler places the pod by.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="speccontainerstrailerrequests--cpu"></span>`cpu` | string | no | The CPU request, such as 10m. |
| <span id="speccontainerstrailerrequests--memory"></span>`memory` | string | no | The memory request, such as 32Mi. |

#### spec.containers.trailer.limits

The ceiling the kernel ends the container at.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="speccontainerstrailerlimits--memory"></span>`memory` | string | no | The memory limit, such as 64Mi. |

#### spec.containers.marks

Reads the marks for where the end titles and the intro start. Unset, the build asks for a CPU request of 10m, a memory request of 32Mi, and a memory limit of 64Mi.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="speccontainersmarks--requests"></span>`requests` | [object](#speccontainersmarksrequests) | no | What the scheduler places the pod by. |
| <span id="speccontainersmarks--limits"></span>`limits` | [object](#speccontainersmarkslimits) | no | The ceiling the kernel ends the container at. |

#### spec.containers.marks.requests

What the scheduler places the pod by.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="speccontainersmarksrequests--cpu"></span>`cpu` | string | no | The CPU request, such as 10m. |
| <span id="speccontainersmarksrequests--memory"></span>`memory` | string | no | The memory request, such as 32Mi. |

#### spec.containers.marks.limits

The ceiling the kernel ends the container at.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="speccontainersmarkslimits--memory"></span>`memory` | string | no | The memory limit, such as 64Mi. |

#### spec.containers.color

Measures from the trickplay tiles of each film whether it is in black and white, in a library of movies. Unset, the build asks for a CPU request of 10m, a memory request of 32Mi, and a memory limit of 128Mi.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="speccontainerscolor--requests"></span>`requests` | [object](#speccontainerscolorrequests) | no | What the scheduler places the pod by. |
| <span id="speccontainerscolor--limits"></span>`limits` | [object](#speccontainerscolorlimits) | no | The ceiling the kernel ends the container at. |

#### spec.containers.color.requests

What the scheduler places the pod by.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="speccontainerscolorrequests--cpu"></span>`cpu` | string | no | The CPU request, such as 10m. |
| <span id="speccontainerscolorrequests--memory"></span>`memory` | string | no | The memory request, such as 32Mi. |

#### spec.containers.color.limits

The ceiling the kernel ends the container at.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="speccontainerscolorlimits--memory"></span>`memory` | string | no | The memory limit, such as 128Mi. |

#### spec.containers.dialogue

Reads the words spoken in each video into a text file that a screen can search. Unset, the build asks for a CPU request of 10m, a memory request of 32Mi, and a memory limit of 128Mi.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="speccontainersdialogue--requests"></span>`requests` | [object](#speccontainersdialoguerequests) | no | What the scheduler places the pod by. |
| <span id="speccontainersdialogue--limits"></span>`limits` | [object](#speccontainersdialoguelimits) | no | The ceiling the kernel ends the container at. |

#### spec.containers.dialogue.requests

What the scheduler places the pod by.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="speccontainersdialoguerequests--cpu"></span>`cpu` | string | no | The CPU request, such as 10m. |
| <span id="speccontainersdialoguerequests--memory"></span>`memory` | string | no | The memory request, such as 32Mi. |

#### spec.containers.dialogue.limits

The ceiling the kernel ends the container at.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="speccontainersdialoguelimits--memory"></span>`memory` | string | no | The memory limit, such as 128Mi. |

#### spec.containers.contributors

Writes the credited people. Unset, the build asks for a CPU request of 10m, a memory request of 32Mi, and a memory limit of 64Mi.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="speccontainerscontributors--requests"></span>`requests` | [object](#speccontainerscontributorsrequests) | no | What the scheduler places the pod by. |
| <span id="speccontainerscontributors--limits"></span>`limits` | [object](#speccontainerscontributorslimits) | no | The ceiling the kernel ends the container at. |

#### spec.containers.contributors.requests

What the scheduler places the pod by.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="speccontainerscontributorsrequests--cpu"></span>`cpu` | string | no | The CPU request, such as 10m. |
| <span id="speccontainerscontributorsrequests--memory"></span>`memory` | string | no | The memory request, such as 32Mi. |

#### spec.containers.contributors.limits

The ceiling the kernel ends the container at.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="speccontainerscontributorslimits--memory"></span>`memory` | string | no | The memory limit, such as 64Mi. |

#### spec.containers.trailer-files

Downloads one trailer file beside each title and holds it while it writes it. Unset, the build asks for a CPU request of 10m, a memory request of 32Mi, and a memory limit of 256Mi.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="speccontainerstrailer-files--requests"></span>`requests` | [object](#speccontainerstrailer-filesrequests) | no | What the scheduler places the pod by. |
| <span id="speccontainerstrailer-files--limits"></span>`limits` | [object](#speccontainerstrailer-fileslimits) | no | The ceiling the kernel ends the container at. |

#### spec.containers.trailer-files.requests

What the scheduler places the pod by.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="speccontainerstrailer-filesrequests--cpu"></span>`cpu` | string | no | The CPU request, such as 10m. |
| <span id="speccontainerstrailer-filesrequests--memory"></span>`memory` | string | no | The memory request, such as 32Mi. |

#### spec.containers.trailer-files.limits

The ceiling the kernel ends the container at.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="speccontainerstrailer-fileslimits--memory"></span>`memory` | string | no | The memory limit, such as 256Mi. |

#### spec.containers.close

Writes the walk's webhook document one title at a time and posts it. Unset, the build asks for a CPU request of 10m, a memory request of 32Mi, and a memory limit of 64Mi.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="speccontainersclose--requests"></span>`requests` | [object](#speccontainerscloserequests) | no | What the scheduler places the pod by. |
| <span id="speccontainersclose--limits"></span>`limits` | [object](#speccontainerscloselimits) | no | The ceiling the kernel ends the container at. |

#### spec.containers.close.requests

What the scheduler places the pod by.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="speccontainerscloserequests--cpu"></span>`cpu` | string | no | The CPU request, such as 10m. |
| <span id="speccontainerscloserequests--memory"></span>`memory` | string | no | The memory request, such as 32Mi. |

#### spec.containers.close.limits

The ceiling the kernel ends the container at.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="speccontainerscloselimits--memory"></span>`memory` | string | no | The memory limit, such as 64Mi. |

#### spec.containers.catalog

The Corrosion agent of the library's `Job`. Its limit is wide because the first sync onto an empty per-node claim receives changesets faster than SQLite applies them. Unset, the build asks for a CPU request of 10m, a memory request of 64Mi, and a memory limit of 1Gi.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="speccontainerscatalog--requests"></span>`requests` | [object](#speccontainerscatalogrequests) | no | What the scheduler places the pod by. |
| <span id="speccontainerscatalog--limits"></span>`limits` | [object](#speccontainerscataloglimits) | no | The ceiling the kernel ends the container at. |

#### spec.containers.catalog.requests

What the scheduler places the pod by.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="speccontainerscatalogrequests--cpu"></span>`cpu` | string | no | The CPU request, such as 10m. |
| <span id="speccontainerscatalogrequests--memory"></span>`memory` | string | no | The memory request, such as 64Mi. |

#### spec.containers.catalog.limits

The ceiling the kernel ends the container at.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="speccontainerscataloglimits--memory"></span>`memory` | string | no | The memory limit, such as 1Gi. |

#### spec.containers.cleanup

Sweeps a deleted library's rows out of the namespace's catalog. Unset, the build asks for a CPU request of 10m, a memory request of 32Mi, and a memory limit of 64Mi.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="speccontainerscleanup--requests"></span>`requests` | [object](#speccontainerscleanuprequests) | no | What the scheduler places the pod by. |
| <span id="speccontainerscleanup--limits"></span>`limits` | [object](#speccontainerscleanuplimits) | no | The ceiling the kernel ends the container at. |

#### spec.containers.cleanup.requests

What the scheduler places the pod by.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="speccontainerscleanuprequests--cpu"></span>`cpu` | string | no | The CPU request, such as 10m. |
| <span id="speccontainerscleanuprequests--memory"></span>`memory` | string | no | The memory request, such as 32Mi. |

#### spec.containers.cleanup.limits

The ceiling the kernel ends the container at.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="speccontainerscleanuplimits--memory"></span>`memory` | string | no | The memory limit, such as 64Mi. |

#### spec.containers.trickplay

Decodes each video to build the scrub bar's sheets. Its CPU request is wide because `ffmpeg` starts a decoder thread for each core of the node. Unset, the build asks for a CPU request of 500m, a memory request of 32Mi, and a memory limit of 768Mi.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="speccontainerstrickplay--requests"></span>`requests` | [object](#speccontainerstrickplayrequests) | no | What the scheduler places the pod by. |
| <span id="speccontainerstrickplay--limits"></span>`limits` | [object](#speccontainerstrickplaylimits) | no | The ceiling the kernel ends the container at. |

#### spec.containers.trickplay.requests

What the scheduler places the pod by.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="speccontainerstrickplayrequests--cpu"></span>`cpu` | string | no | The CPU request, such as 500m. |
| <span id="speccontainerstrickplayrequests--memory"></span>`memory` | string | no | The memory request, such as 32Mi. |

#### spec.containers.trickplay.limits

The ceiling the kernel ends the container at.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="speccontainerstrickplaylimits--memory"></span>`memory` | string | no | The memory limit, such as 768Mi. |

#### spec.containers.appearances

Decodes every frame of a feature and runs the face models. Unset, the build asks for a CPU request of 1, a memory request of 32Mi, and a memory limit of 1536Mi.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="speccontainersappearances--requests"></span>`requests` | [object](#speccontainersappearancesrequests) | no | What the scheduler places the pod by. |
| <span id="speccontainersappearances--limits"></span>`limits` | [object](#speccontainersappearanceslimits) | no | The ceiling the kernel ends the container at. |

#### spec.containers.appearances.requests

What the scheduler places the pod by.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="speccontainersappearancesrequests--cpu"></span>`cpu` | string | no | The CPU request, such as 1. |
| <span id="speccontainersappearancesrequests--memory"></span>`memory` | string | no | The memory request, such as 32Mi. |

#### spec.containers.appearances.limits

The ceiling the kernel ends the container at.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="speccontainersappearanceslimits--memory"></span>`memory` | string | no | The memory limit, such as 1536Mi. |

#### spec.containers.titles

Reads the text on screen in the last minutes of each video. Unset, the build asks for a CPU request of 1, a memory request of 32Mi, and a memory limit of 1536Mi.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="speccontainerstitles--requests"></span>`requests` | [object](#speccontainerstitlesrequests) | no | What the scheduler places the pod by. |
| <span id="speccontainerstitles--limits"></span>`limits` | [object](#speccontainerstitleslimits) | no | The ceiling the kernel ends the container at. |

#### spec.containers.titles.requests

What the scheduler places the pod by.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="speccontainerstitlesrequests--cpu"></span>`cpu` | string | no | The CPU request, such as 1. |
| <span id="speccontainerstitlesrequests--memory"></span>`memory` | string | no | The memory request, such as 32Mi. |

#### spec.containers.titles.limits

The ceiling the kernel ends the container at.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="speccontainerstitleslimits--memory"></span>`memory` | string | no | The memory limit, such as 1536Mi. |

#### spec.containers.titles-fit

Fits the model that places end titles. It holds every marked second of the library in memory, so its memory grows with the library. Unset, the build asks for a CPU request of 1, a memory request of 32Mi, and a memory limit of 4Gi.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="speccontainerstitles-fit--requests"></span>`requests` | [object](#speccontainerstitles-fitrequests) | no | What the scheduler places the pod by. |
| <span id="speccontainerstitles-fit--limits"></span>`limits` | [object](#speccontainerstitles-fitlimits) | no | The ceiling the kernel ends the container at. |

#### spec.containers.titles-fit.requests

What the scheduler places the pod by.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="speccontainerstitles-fitrequests--cpu"></span>`cpu` | string | no | The CPU request, such as 1. |
| <span id="speccontainerstitles-fitrequests--memory"></span>`memory` | string | no | The memory request, such as 32Mi. |

#### spec.containers.titles-fit.limits

The ceiling the kernel ends the container at.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="speccontainerstitles-fitlimits--memory"></span>`memory` | string | no | The memory limit, such as 4Gi. |

#### spec.containers.titles-place

Places the end titles of each video from that model. Unset, the build asks for a CPU request of 1, a memory request of 32Mi, and a memory limit of 1Gi.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="speccontainerstitles-place--requests"></span>`requests` | [object](#speccontainerstitles-placerequests) | no | What the scheduler places the pod by. |
| <span id="speccontainerstitles-place--limits"></span>`limits` | [object](#speccontainerstitles-placelimits) | no | The ceiling the kernel ends the container at. |

#### spec.containers.titles-place.requests

What the scheduler places the pod by.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="speccontainerstitles-placerequests--cpu"></span>`cpu` | string | no | The CPU request, such as 1. |
| <span id="speccontainerstitles-placerequests--memory"></span>`memory` | string | no | The memory request, such as 32Mi. |

#### spec.containers.titles-place.limits

The ceiling the kernel ends the container at.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="speccontainerstitles-placelimits--memory"></span>`memory` | string | no | The memory limit, such as 1Gi. |

## status

What the volume resolved to and what the namespace's reporter says about this library, written only by the library operator. No pod it creates holds an API credential. The catalog pod publishes a retained report on the bus, and the operator folds that report in here.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="status--volume"></span>`volume` | [object](#statusvolume) | no | The PersistentVolume the claim is bound to. It is absent until the claim binds. Playing a title from this library needs the volume's kind and address, so the operator reports them here and no reader has to follow the claim to its volume. |
| <span id="status--phase"></span>`phase` | string | no | What this library is doing. Scanning while a walk runs, Enriching while the Job's phases run after its walk or in a Job that fills gaps, Idle between Jobs, Pending while the storage, the catalog pod, or the schedule is not ready, Blocked while a Job of this library has a pod that has not started for five minutes, Failed when the last walk failed and wrote no rows or when a Job failed and no later Job succeeded, and Offline when the namespace's reporter has left the bus. The Ready condition names the Job and the reason Kubernetes gives for Blocked and for a failed Job. Departing means the Library is deleted and the operator holds it open while a cleanup Job takes this library's rows out of the namespace's catalog; the Departing condition says which step that teardown has reached. |
| <span id="status--titles"></span>`titles` | integer | no | How many titles the scanner's last walk cataloged. |
| <span id="status--items"></span>`items` | integer | no | How many entries this library holds: its movies, or its series and their episodes counted together. |
| <span id="status--files"></span>`files` | integer | no | How many files this library holds: the video files and everything beside them, the `.nfo` files, the artwork, the subtitles, and the trickplay directories. |
| <span id="status--unidentified"></span>`unidentified` | integer | no | How many folders the last walk could not identify: no `.nfo` file, and no confident parse of the folder name. They are cataloged under their folder names, so they are still browsable. |
| <span id="status--removedlastsweep"></span>`removedLastSweep` | integer | no | How many catalog rows the scanner's last full sweep removed. A mass delete that a partial walk caused shows here, without a shell. |
| <span id="status--gaps"></span>`gaps` | map[string]integer | no | The namespace reporter counts the catalog rows still missing each fact, with the refresh times in spec.refresh, which the operator publishes on the bus. Between walks, the operator creates a Job that fills gaps with the phases whose counts are above zero, once a refresh time, a provider that turned Ready, or a walk has given them work. The count falls as each phase writes its rows. After a fact attempts a row, the row is excluded from that fact's count while its attempt window is active: thirty days for a miss and one day for an error. The marks fact holds a find or a miss for one day while the work is in its first week and for seven days until it is ninety days old. The row becomes eligible for the count again when that window expires. An appearances find holds its file until the file is replaced. An attempt made before the item's release date excludes the row only until that date, so an episode a fact asked about before it aired is in the count again on the day it airs. An attempt excludes nothing once the walk finds a new file of another size at the attempt's path, or finds that the file or directory a found attempt wrote is gone, so the count shows that work as soon as a walk or a rescan reads the folder. |
| <span id="status--waiting"></span>`waiting` | integer | no | How many titles the identity fact left as candidates for a person to choose from, because the ladder found several matches or the ids in the title's .nfo named different titles on TMDb. The candidates are in the title's .liken/identity.yaml. A person puts the right uniqueid into the .nfo, and the next scan identifies the title. |
| <span id="status--unresolved"></span>`unresolved` | integer | no | How many titles TMDb could not name, by their folder name or by the IMDb or TheTVDB id their .nfo holds. A miss is recorded with its date, and the identity fact asks again after its retry interval. |
| <span id="status--fights"></span>`fights` | integer | no | How many titles a fact left because another writer changed the elements it writes, and how many .contributors/ entries the merge of one person's entries left because a person edited a contributor.yaml of the group. The fact recorded the attempt and wrote nothing. The repair for a title is to stop the other writer for this library, such as Jellyfin with its metadata saver on. For an entry, .liken/contributor.merge.yaml in each entry of the group names the file a person edited. |
| <span id="status--lastwalk"></span>`lastWalk` | string | no | When the scanner last finished a full walk of the volume. |
| <span id="status--lastchange"></span>`lastChange` | string | no | When the scanner last wrote a change to the catalog. A walk that finds nothing new moves lastWalk and leaves this alone. |
| <span id="status--runs"></span>`runs` | [\[\]object](#statusruns) | no | The last run of each worker of this library, as the namespace's reporter published it. Until the operator has the reporter's report, such as just after the operator starts, it keeps runs and lastWalk from the last report, and the schedule counts from the start of the scan run here. |
| <span id="status--sources"></span>`sources` | [\[\]object](#statussources) | no | One entry per name in spec.sources, in the order the spec names them, so you read which providers this library asks and which it drops. A name that spec.sources repeats appears once per repeat. |
| <span id="status--sourcessummary"></span>`sourcesSummary` | string | no | How many of the sources are ready against how many names spec.sources holds, in the form 6/6. The SOURCES column of kubectl get reads this field. |
| <span id="status--titlesmodels"></span>`titlesModels` | [\[\]object](#statustitlesmodels) | no | One entry for each kind of titles a model places, on a library that sets spec.titles.enabled. The library fits its own model on its videos that have a reading and a provider's mark of where their end titles start, and the entry holds the score of that model, the last fit, and the last placing of the end titles with it. |
| <span id="status--webhook"></span>`webhook` | string | no | The address you give to Radarr, Sonarr, or Jellyfin so that an import rescans that one folder at once; it names the operator's own Service and this Library, so it holds for the life of the Library, and it is reported once the storage is bound and the namespace holds one Catalog. |
| <span id="status--podrequests"></span>`podRequests` | [object](#statuspodrequests) | no | The CPU and memory the pod of this library's newest `Job` asks for, summed over its containers. A request is what the scheduler places a pod by, and the pod of a `Job` holds a dozen containers, so this is the number to read after a change to `spec.containers`. A `Job` that fills gaps runs fewer containers than a walk, so the sum follows the `Job` that started last. |
| <span id="status--conditions"></span>`conditions` | [\[\]object](#statusconditions) | no | The typed observations the operator keeps on this library, in the standard Kubernetes form. Bound reports the storage: True when the claim exists, is bound, and its PersistentVolume was read, and False with the reason ClaimNotFound, ClaimUnbound, or VolumeNotFound. Ready reports the scanning path: True when the namespace's catalog pod runs with every container ready, spec.scan.schedule parses, the library's Jobs start and succeed, and the reporter has reported this library, and False with the reason NotBound, NoCatalog, ManyCatalogs, BrokerUnavailable, NameInUse, ServiceAccountNotCreated, CatalogPending, CatalogCopiesBehind, ScheduleInvalid, JobNotStarted, JobFailed, Offline, or NoReport. BrokerUnavailable says that the Broker that LIBRARY_BROKER names does not exist or has no status.address, and NameInUse says that a ServiceAccount or RoleBinding named library-client in the namespace was not created by the operator, and ServiceAccountNotCreated says that the API server refused the create of either. With each of these reasons, the operator creates no pod or Job that connects to the broker, and the pods and Jobs that run keep running. CatalogCopiesBehind says that a durable copy of the namespace's catalog has not caught up with its peers, so the Jobs of this library that read the catalog wait, and it gives the time an hour after the Catalog's status.catalogBehind.since, when they start anyway and post the Warning Event StartedBehindCopies. JobNotStarted names a Job whose pod has stayed Pending for five minutes, with the reason from the pod's scheduling condition or from its newest Warning event. JobFailed names the newest Job that failed, with the reason the Job controller gives, until a later Job succeeds. Departing reports the teardown of a deleted Library: True for as long as the operator's finalizer holds the object open, with the reason ScanRunning, EnrichRunning, Sweeping, or Blocked, and a message that names what the teardown waits on. Sources reports spec.sources: True when every name resolves to a MetadataProvider and one of them serves each fact this library needs, and False with the reason ProviderNotFound, ProviderNotReady, or FactNotServed. Its message also says when no source serves the keywords fact, which leaves the status True. A library that names no source carries no Sources condition. GPUClaimTemplates reports the ResourceClaimTemplates that spec.trickplay.gpuResourceClaimTemplate and spec.appearances.gpuResourceClaimTemplate name for an enabled worker: True with the reason ClaimTemplatesFound when each one exists in the library's namespace, and False with the reason ClaimTemplateNotFound when one does not, which holds that worker back. A library whose enabled workers name no template carries no GPUClaimTemplates condition. EndTitlesModel reports the model that places the library's end titles, on a library that sets spec.titles.enabled: True with the reason Fitted when the library has a model, and False with the reason WaitingForMarks while too few videos have a reading and a provider's mark for a first fit, Fitting while the first fit runs, Rejected when the last fit gave a model under the floor, or FitFailed when the last fit failed. A library that leaves spec.titles off carries no EndTitlesModel condition. |

### status.volume

The PersistentVolume the claim is bound to. It is absent until the claim binds. Playing a title from this library needs the volume's kind and address, so the operator reports them here and no reader has to follow the claim to its volume.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="statusvolume--name"></span>`name` | string | no | The PersistentVolume's name. |
| <span id="statusvolume--type"></span>`type` | string | no | How the volume is served, which is the name of the source key on the PersistentVolume, such as nfs, csi, local, or hostPath. |
| <span id="statusvolume--server"></span>`server` | string | no | The NFS server that exports the volume. Only an nfs volume has one. |
| <span id="statusvolume--path"></span>`path` | string | no | The path the NFS server exports. Only an nfs volume has one. A title's media reference is this path and the title's own path under it. |

### status.runs[]

The last run of each worker of this library, as the namespace's reporter published it. Until the operator has the reporter's report, such as just after the operator starts, it keeps runs and lastWalk from the last report, and the schedule counts from the start of the scan run here.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="statusruns--worker"></span>`worker` | string | yes | Which worker ran: scan for a full walk, rescan for a walk of the folders webhooks named, enrich for the phases of a Job and its hand-off, webhooks for the post of a walk to spec.webhooks, titles-place for the placing of the end titles, or cleanup. The failure of a webhooks run names each address that refused, by its position in spec.webhooks and its host. |
| <span id="statusruns--job"></span>`job` | string | no | The name of the Job that ran, for kubectl describe and logs. |
| <span id="statusruns--started"></span>`started` | string | no | When that Job started its work. |
| <span id="statusruns--finished"></span>`finished` | string | no | When that Job wrote its last row, which is what a catalog pod confirms before the Job exits. |
| <span id="statusruns--unidentified"></span>`unidentified` | integer | no | How many folders that run could not identify. |
| <span id="statusruns--removed"></span>`removed` | integer | no | How many rows that run removed. |
| <span id="statusruns--failure"></span>`failure` | string | no | Why that run failed, in one sentence. It is empty for a run that finished its work, and status.phase reads Failed while the scan run carries one. |

### status.sources[]

One entry per name in spec.sources, in the order the spec names them, so you read which providers this library asks and which it drops. A name that spec.sources repeats appears once per repeat.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="statussources--name"></span>`name` | string | yes | The MetadataProvider this entry reports, as spec.sources spells it. |
| <span id="statussources--block"></span>`block` | string | no | The provider block that MetadataProvider declares, such as tmdb, peertube, or archive. It is empty where no MetadataProvider of this name exists. |
| <span id="statussources--ready"></span>`ready` | boolean | yes | Whether the provider passed its last check, which decides whether the phases of a library Job ask it at all. |
| <span id="statussources--reason"></span>`reason` | string | no | The reason of that provider's Ready condition, or Missing where the namespace holds no MetadataProvider of this name. |

### status.titlesModels[]

One entry for each kind of titles a model places, on a library that sets spec.titles.enabled. The library fits its own model on its videos that have a reading and a provider's mark of where their end titles start, and the entry holds the score of that model, the last fit, and the last placing of the end titles with it.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="statustitlesmodels--kind"></span>`kind` | string | yes | The titles the model places: end-titles. |
| <span id="statustitlesmodels--fitted"></span>`fitted` | string | no | When the model the library places with was fitted. Absent while the library has no model. |
| <span id="statustitlesmodels--videos"></span>`videos` | integer | no | How many videos the model was fitted on. |
| <span id="statustitlesmodels--leftout"></span>`leftOut` | integer | no | How many marks the fit left out, because a first model placed the end titles of their videos far from them and was sure of it. |
| <span id="statustitlesmodels--heldout"></span>`heldOut` | integer | no | How many videos the model was scored on. Each was placed by a model that was fitted without its film or series. |
| <span id="statustitlesmodels--within3"></span>`within3` | integer | no | The percent of the scored videos that the model placed within 3 seconds of their marks. A share of the providers' marks is wrong, so a model that works does not reach 100. |
| <span id="statustitlesmodels--within10"></span>`within10` | integer | no | The percent of the scored videos that the model placed within 10 seconds of their marks. |
| <span id="statustitlesmodels--within30"></span>`within30` | integer | no | The percent of the scored videos that the model placed within 30 seconds of their marks. A fit whose model is under 30 here is rejected, and the library keeps the model it has. |
| <span id="statustitlesmodels--lastfit"></span>`lastFit` | string | no | When the last fit ended. |
| <span id="statustitlesmodels--lastresult"></span>`lastResult` | string | no | What the last fit left: fitted for a model the library now places with, rejected for a model under the floor, and failed for a fit that wrote no model. |
| <span id="statustitlesmodels--lastreason"></span>`lastReason` | string | no | Why the last fit was rejected or failed, in a sentence. |
| <span id="statustitlesmodels--markedvideos"></span>`markedVideos` | integer | no | How many videos with a reading and a provider's mark the last fit found. The next fit starts when the library holds half as many again. |
| <span id="statustitlesmodels--markedgroups"></span>`markedGroups` | integer | no | How many films and series those videos are of. |
| <span id="statustitlesmodels--placed"></span>`placed` | [object](#statustitlesmodelsplaced) | no | The last run of the placing Job, which places the end titles of every reading of the library with the model and writes each placement into the catalog. Absent until the first run ends. |

#### status.titlesModels[].placed

The last run of the placing Job, which places the end titles of every reading of the library with the model and writes each placement into the catalog. Absent until the first run ends.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="statustitlesmodelsplaced--at"></span>`at` | string | no | When the run ended. |
| <span id="statustitlesmodelsplaced--result"></span>`result` | string | no | placed for a run that wrote its placements, and failed for a run that could not place, such as one that found no model on the volume or whose titles place failed. |
| <span id="statustitlesmodelsplaced--reason"></span>`reason` | string | no | Why the run failed, in the tool's own words. |
| <span id="statustitlesmodelsplaced--model"></span>`model` | string | no | When the model the run placed with was fitted. A run starts when the model in fitted is not this one. |
| <span id="statustitlesmodelsplaced--readings"></span>`readings` | integer | no | How many videos with a reading the run found in the catalog. A run starts when 50 more readings have landed, or when any reading has landed and no titles worker runs. |
| <span id="statustitlesmodelsplaced--newestreading"></span>`newestReading` | string | no | When the newest of those readings landed. |
| <span id="statustitlesmodelsplaced--placements"></span>`placements` | integer | no | How many placements the catalog holds after the run. A run starts when the catalog holds fewer, which is a catalog that was built again. |
| <span id="statustitlesmodelsplaced--sure"></span>`sure` | integer | no | How many of the placements have a confidence of 0.6 or more. |
| <span id="statustitlesmodelsplaced--none"></span>`none` | integer | no | How many readings hold no end titles. Their videos have no placement. |
| <span id="statustitlesmodelsplaced--missing"></span>`missing` | integer | no | How many readings the catalog names and the volume does not hold. The run leaves them out. |

### status.podRequests

The CPU and memory the pod of this library's newest `Job` asks for, summed over its containers. A request is what the scheduler places a pod by, and the pod of a `Job` holds a dozen containers, so this is the number to read after a change to `spec.containers`. A `Job` that fills gaps runs fewer containers than a walk, so the sum follows the `Job` that started last.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="statuspodrequests--cpu"></span>`cpu` | string | no | The CPU the pod asks for, such as 120m. |
| <span id="statuspodrequests--memory"></span>`memory` | string | no | The memory the pod asks for, such as 416Mi. |

### status.conditions[]

The typed observations the operator keeps on this library, in the standard Kubernetes form. Bound reports the storage: True when the claim exists, is bound, and its PersistentVolume was read, and False with the reason ClaimNotFound, ClaimUnbound, or VolumeNotFound. Ready reports the scanning path: True when the namespace's catalog pod runs with every container ready, spec.scan.schedule parses, the library's Jobs start and succeed, and the reporter has reported this library, and False with the reason NotBound, NoCatalog, ManyCatalogs, BrokerUnavailable, NameInUse, ServiceAccountNotCreated, CatalogPending, CatalogCopiesBehind, ScheduleInvalid, JobNotStarted, JobFailed, Offline, or NoReport. BrokerUnavailable says that the Broker that LIBRARY_BROKER names does not exist or has no status.address, and NameInUse says that a ServiceAccount or RoleBinding named library-client in the namespace was not created by the operator, and ServiceAccountNotCreated says that the API server refused the create of either. With each of these reasons, the operator creates no pod or Job that connects to the broker, and the pods and Jobs that run keep running. CatalogCopiesBehind says that a durable copy of the namespace's catalog has not caught up with its peers, so the Jobs of this library that read the catalog wait, and it gives the time an hour after the Catalog's status.catalogBehind.since, when they start anyway and post the Warning Event StartedBehindCopies. JobNotStarted names a Job whose pod has stayed Pending for five minutes, with the reason from the pod's scheduling condition or from its newest Warning event. JobFailed names the newest Job that failed, with the reason the Job controller gives, until a later Job succeeds. Departing reports the teardown of a deleted Library: True for as long as the operator's finalizer holds the object open, with the reason ScanRunning, EnrichRunning, Sweeping, or Blocked, and a message that names what the teardown waits on. Sources reports spec.sources: True when every name resolves to a MetadataProvider and one of them serves each fact this library needs, and False with the reason ProviderNotFound, ProviderNotReady, or FactNotServed. Its message also says when no source serves the keywords fact, which leaves the status True. A library that names no source carries no Sources condition. GPUClaimTemplates reports the ResourceClaimTemplates that spec.trickplay.gpuResourceClaimTemplate and spec.appearances.gpuResourceClaimTemplate name for an enabled worker: True with the reason ClaimTemplatesFound when each one exists in the library's namespace, and False with the reason ClaimTemplateNotFound when one does not, which holds that worker back. A library whose enabled workers name no template carries no GPUClaimTemplates condition. EndTitlesModel reports the model that places the library's end titles, on a library that sets spec.titles.enabled: True with the reason Fitted when the library has a model, and False with the reason WaitingForMarks while too few videos have a reading and a provider's mark for a first fit, Fitting while the first fit runs, Rejected when the last fit gave a model under the floor, or FitFailed when the last fit failed. A library that leaves spec.titles off carries no EndTitlesModel condition.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="statusconditions--type"></span>`type` | string | yes | The check this entry reports, in CamelCase. It is the key of this list, so a library carries one entry for each type. The description of the conditions field lists the types this operator publishes. Pattern: `^([a-z0-9]([-a-z0-9]*[a-z0-9])?(\.[a-z0-9]([-a-z0-9]*[a-z0-9])?)*/)?(([A-Za-z0-9][-A-Za-z0-9_.]*)?[A-Za-z0-9])$`. |
| <span id="statusconditions--status"></span>`status` | string | yes | The condition's status. For Bound and Ready, True is the healthy status. For Departing, True means the teardown is running, and the reason says how far it has got. Unknown means the operator cannot tell yet. One of: `True`, `False`, `Unknown`. |
| <span id="statusconditions--observedgeneration"></span>`observedGeneration` | integer | no | The metadata.generation that this condition reflects. The generation counts spec edits, so a reader can tell a condition on the current spec from one on an earlier spec. |
| <span id="statusconditions--reason"></span>`reason` | string | no | One CamelCase word for why the condition has this status, for a program to match on. Pattern: `^[A-Za-z]([A-Za-z0-9_,:]*[A-Za-z0-9_])?$`. |
| <span id="statusconditions--message"></span>`message` | string | no | The same reason, as a sentence for a person to read, such as the claim that is not bound or the container that will not start. |
| <span id="statusconditions--lasttransitiontime"></span>`lastTransitionTime` | string | yes | When the status last changed. It does not move on every write, so it shows how long a library has been Ready. |

## On the bus

No pod the operator creates holds an API credential. The namespace's
catalog pod publishes one report per `Library` on `media-operator`'s
bus, under this operator's own topic base, `liken/library` by default,
and the operator folds each report into that `Library`'s status.
[The library bus](/docs/reference/bus/) is the contract of the whole
tree, and it gives every field of the report.

| Topic | Writer | Retained | Carries |
|---|---|---|---|
| `libraries/{namespace}/{name}/status` | the catalog pod | yes | the library's report |
| `catalogs/{namespace}/availability` | the catalog pod | yes | `online` or `offline` |
| `libraries/{namespace}/{name}/refresh` | the operator | yes | the refresh time of each fact in `spec.refresh` |

### `status`

The report, as the operator writes it into the status: the counts, the
rows the last sweep removed, the two times, the gaps and the oldest
attempts per fact, and the last run of each worker. The close container
of a `Library`'s `Job` writes the `enrich` run as the `Job`'s last
catalog write and exits only when a catalog pod confirms it, so a run
in this report with a finish is also the proof that a catalog pod holds
every row the `Job` wrote.

    {
      "titles": 128,
      "unidentified": 9,
      "lastWalk": "2026-08-29T21:04:11Z",
      "lastChange": "2026-08-29T21:04:11Z",
      "items": 128,
      "files": 560,
      "walking": false,
      "removedLastSweep": 3,
      "runs": [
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

`walking` is true while a walk runs, and the operator's phase
follows it. The reporter counts `gaps` with the refresh times the operator
publishes on the `refresh` topic. `oldestAttempts` is what the operator
reads `spec.refresh` against: a refresh later than the oldest attempt is
a fact with work left, whatever `gaps` says.

### `availability`

`online` while the catalog pod's reporter runs. The reporter names this
topic as its MQTT Last Will with `offline` as the payload, so a pod the
kubelet killed reads `offline`, and every `Library` of the namespace
reads `Offline` with it. The reports it left behind stand: the counts
describe the catalog, and they hold until the next run replaces them.
One reporter serves every `Library` of the namespace, so there is one
availability topic per namespace and none per `Library`.
