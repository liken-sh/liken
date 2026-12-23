---
name: enrichment
description: "Enrich a library with titles, plots, ratings, art, and people from metadata providers, written as .nfo files and art files beside the media. Use when declaring a MetadataProvider, naming sources on a Library, or handing metadata to Jellyfin."
---

This skill is the guide at https://liken.sh/library/docs/guides/enrichment/, emitted for agents. Before the first command that reaches a cluster, run `kubectl config current-context` and confirm that it names the cluster the person means. A `liken` command that takes a deployment directory reaches that directory's cluster, whatever the context is.

# Enrich a library

Enrichment adds the information that the volume does not hold: a media
folder's title, plot, ratings, art, and people. The operator asks
metadata providers and writes their answers beside the media. Kodi and
Jellyfin read the resulting `.nfo` files and art files. The volume
remains the source of truth, and the catalog is derived from it.

## 1. Declare a provider

A `MetadataProvider` configures one provider. For providers that require
an API key, store the key in a `Secret` in the same namespace:

    apiVersion: v1
    kind: Secret
    metadata:
      name: tmdb-api-key
      namespace: media
    type: Opaque
    stringData:
      token: <your key>
    ---
    apiVersion: library.liken.sh/v1alpha1
    kind: MetadataProvider
    metadata:
      name: tmdb
      namespace: media
    spec:
      tmdb:
        secretRef:
          name: tmdb-api-key

The providers, and the facts each one serves:

* `tmdb`, The Movie Database: identity, overview, tagline,
  certification, its own rating, credits, keywords, poster, backdrop,
  logo, season posters, episode stills, trailers, and the people's ids, biographies, and headshots.
  Every library starts here, because identification happens through
  TMDb.
* `omdb`, OMDb: overview, certification, and the IMDb, Rotten
  Tomatoes, and Metacritic ratings. It answers on an IMDb id, which
  TMDb supplies. The free tier allows a thousand calls a day.
  OMDb states a title with no US rating as `Not Rated` or `Unrated`,
  and the certification fact writes `NR` for both, the value TMDb
  answers.
* `fanart`, Fanart.tv: art only, and the one source of clear art,
  banners, landscapes, disc art, and season banners.
* `tvmaze`, TVmaze: series only, and it needs no account. Declare it
  with an empty block, `tvmaze: {}`.
* `peertube`, one PeerTube instance: trailers only, and it needs no
  account. Declare it with the address of the instance,
  `peertube: {endpoint: https://tube.example}`. The trailer fact
  searches the instance by title, so pick an instance that publishes
  trailers.
* `archive`, the Internet Archive: trailers only, from its
  `movie_trailers` collection, and it needs no account. Declare it
  with an empty block, `archive: {}`. It holds trailers for many older
  films, and the operator asks it no faster than four times a second.
* `theintrodb`, TheIntroDB: marks only, the intro, recap, credits, and
  preview spans of movies and episodes. It finds an episode by its
  series' TheTVDB id, then its TMDb id, then its IMDb id, and a movie
  by its TMDb id first. TheIntroDB stores episodes in TheTVDB's default
  order, which is the order Sonarr names files in. A key is optional.
  Declare it with an empty block, `theintrodb: {}`, or name a `Secret`
  under `secretRef` to use a key. Without a key it answers 5,000 asks
  a day for your address, and the operator asks it about three times a
  second. With one it answers 100,000 a day for your account, the
  operator asks about eleven times a second, and it adds your own
  pending submissions to each answer.
* `introdb`, IntroDB: marks only, the intro, recap, credits, and
  post-credits spans of movies and episodes. It finds a work by its IMDb
  id and needs no account. Declare it with an empty block,
  `introdb: {}`.
* `imdb`, IMDb's published datasets: the IMDb rating of movies, series,
  and episodes, and the principal credits and the alternate titles of
  movies and series, from files that IMDb replaces every day. It needs
  no account and has no daily limit. Declare it with an empty block,
  `imdb: {}`.
  [IMDb ratings and credits from the datasets](#imdb-ratings-and-credits-from-the-datasets)
  describes how the files are read and kept, and
  [Alternate titles from the datasets](#alternate-titles-from-the-datasets)
  describes the titles search matches.
* `wikidata`, Wikidata: keywords, such as `christmas film` and
  `heist film`, for the movies and series whose `.nfo` file holds an
  IMDb id, and the names of people who died lately. It needs no account.
  Declare it with an empty block, `wikidata: {}`. No request names a
  title or a person of your library.
  [Keywords and themes](#keywords-and-themes) describes the tags it
  writes, and [People who died lately](#people-who-died-lately) describes
  the daily ask.

The operator checks that each provider answers with one call: when it
starts, when you edit the provider, and then once an hour. A provider
that gives no usable answer, refuses its key, or has no `Secret` or key
is checked every five minutes until it is `Reachable`. The operator reads the
`Secret` for that call, so a key you fix or a `Secret` you create
shows as `Reachable` within five minutes. It also reads the `Secret`
of each `Reachable` provider just before it creates a `Library`'s
`Job`. A `Secret` that you deleted, or that lost its key, then shows as
`NoSecret` at once, and the `Job` leaves that provider out instead of
waiting for a `Secret` that is gone. An OMDb key that has spent
its calls for the day shows as `LimitReached`, not `Refused`, and is
checked once an hour, so the check does not spend calls the key does
not have. A `secretKeyRef` passes the
key to a phase container of the `Library`'s `Job`, so no long-running
pod stores it.

    $ kubectl -n media get metadataproviders
    NAME    PROVIDER   READY   REASON      UPDATED   AGE
    tmdb    tmdb       True    Reachable             3d
    omdb    omdb       False   Refused               3d
    imdb    imdb       True    Reachable   9h        3d

Each change of the `Ready` reason posts one `Event` on the provider,
which `kubectl -n media describe metadataprovider omdb` shows. A check
that gives the same reason again posts none. `NoSecret`, `Refused`,
`LimitReached`, `Unreachable`, `Unavailable`, and the `Cached` reason
`ClaimFailed` post a `Warning`, and the other reasons post a `Normal`
`Event`.

`UPDATED` is for `imdb` alone: the oldest time IMDb replaced one of the
files the provider reads.

`spec.facts` narrows what one account serves.
[MetadataProvider](https://liken.sh/library/docs/reference/metadataproviders/) describes every
field.

### Provider terms and credits

Each provider sets its own terms for the data it gives your account or
your address. These are the credits the terms ask for:

* TMDb requires its logo, less prominent than your own, and this
  notice, placed prominently in or on the application that uses its
  data:

  > This product uses TMDB and the TMDB APIs but is not endorsed,
  > certified, or otherwise approved by TMDB.

* TVmaze licenses its data under CC BY-SA 4.0. You credit TVmaze as
  the source with a link to TVmaze, and what you make from its data
  shares under the same license.
* IMDb's datasets are for personal and non-commercial use, and IMDb
  requires the credit that
  [IMDb ratings and credits from the datasets](#imdb-ratings-and-credits-from-the-datasets)
  gives.
* Wikidata publishes its data under
  [CC0](https://creativecommons.org/publicdomain/zero/1.0/), so it
  requires no credit. "Data from Wikidata (www.wikidata.org)" is a
  courtesy.
* IntroDB asks for the credit "Intro data provided by IntroDB
  (introdb.app)" and does not require it.
* OMDb's terms name no credit.
* Fanart.tv, TheIntroDB, the Internet Archive, and each PeerTube
  instance state their terms on their own sites. A trailer from the
  Internet Archive or a PeerTube instance carries the license its
  uploader gave it.

## 2. Name the sources on the Library

A `Library` asks the providers it names in `spec.sources`, in that
order:

    spec:
      sources:
        - tmdb
        - omdb
        - fanart

A fact with one value, such as a plot or a certification, takes the
first provider that answers. A fact with a set of values, such as the
genres or the keywords, takes the union of every provider that answers. The providers
spell some genres differently, so the enricher writes each genre in one
spelling: `Sci-Fi` and `Science-Fiction` become `Science Fiction`,
`Sport` becomes `Sports`, and `Talk` becomes `Talk Show`. TMDb's
combined series genres split in two: `Sci-Fi & Fantasy` becomes
`Science Fiction` and `Fantasy`, `Action & Adventure` becomes `Action`
and `Adventure`, and `War & Politics` becomes `War` and `Politics`. Art takes the
first provider that holds an image. The `Sources` condition on the
`Library` reports whether every name resolves and every fact the
library needs has a provider.

Put `imdb` before `omdb` for the IMDb rating. The datasets rate every
title in one read of one file, and OMDb's thousand calls a day then go
to the plot, the certification, and the Rotten Tomatoes and Metacritic
ratings. Only `imdb` rates episodes, and only when it is the first
source that serves `rating.imdb`:

    spec:
      sources:
        - tmdb
        - imdb
        - omdb

Keep `tmdb` before `imdb` for the credits. IMDb's datasets hold about
nine people for each title, the billed cast and the key crew, and TMDb
holds the full cast, of which the `tmdb` source writes the first 50
people. So `imdb` answers the credits of a title only where
no source before it answered: a title TMDb does not hold, or a
`Library` with no TMDb key.

## 3. What the phases do

Enrichment runs as phases of the `Library`'s `Job`, one container for
each phase. The operator runs one `Job` of a `Library` at a time. A walk
`Job` runs the walk and every phase the `Library`'s sources serve. A
`Job` that fills gaps runs no walk and only the phases whose gaps the
last report counted. The [scanning guide](https://liken.sh/library/docs/guides/scanning/#when-a-scan-runs)
says when each one starts.

The phases are `probe`, which reads each video's streams and chapters
and the cue times of each text subtitle file, counts the events of
each subtitle track, measures each image subtitle track, and measures
the active area of each video, `arrival`,
which records when a file was first seen, `identity`, which names each
title, `nfo`, which fills the `.nfo` file, `art`, which downloads the
images, `trailer`, which records where each title's trailers are,
`marks`, which records where each video's intro and credits are,
`color`, which finds the films in black and white, in a library of movies,
unless the `Library` turns it off, `dialogue`, which reads the words of
each video into a text file that a screen can search, unless the `Library`
turns it off, `contributors`, which fills the people, and, where the
`Library` turns it on, `trailer-files`. A phase runs only where a Ready
source of the `Library` serves one of its facts. `probe`, `arrival`,
`color`, and `dialogue` ask no provider, so they need no source. The
trickplay, appearances, and titles
facts are no phases: each runs in a worker `Job` of its own, which the
[trickplay](#trickplay), [appearances](#appearances), and
[titles](#titles) sections describe.

All the phases start together, and each one reads its gap again
whenever the rows it reads change. So a phase works on a title as soon
as the phases before it have written that title's rows: `nfo`, `art`,
and `trailer` wait for the id `identity` writes, `marks` for the id and
the length `probe` measures, `dialogue` for the subtitle tracks `probe`
finds, `contributors` for the people the credits
fact writes, and `trailer-files` for the addresses `trailer` records. The art of the first title lands while
`identity` still works on the rest.

A phase ends when every phase it waits for has ended and one pass after
that found no work. Then it writes a mark on the `Job`'s `phases`
volume, and the `close` container waits for every mark before it writes
the `Job`'s run. Three phases edit the `.nfo` file of a title: `probe`
writes `<fileinfo>`, `identity` writes `<uniqueid>`, and `nfo` writes
its element groups. Each edit takes a lock on the `phases` volume for
that file, so no two of them overwrite each other.

A phase that fails writes a failed mark, and the phases that wait for
it finish what they have and end. The `Job` still succeeds, the
`enrich` run in `status.runs` names the failure, and the failed phase's
titles stay in its gap for the next `Job`.

    kubectl -n media get jobs -l library.liken.sh/library=movies
    kubectl -n media logs job/<job> -c nfo

### Trickplay

The scrub-bar thumbnails are the `trickplay` fact, which runs where
`spec.trickplay.enabled` is set. One title's decode runs for minutes,
so the fact runs in a worker `Job` of its own, outside the `Job` that
walks the `Library`. A walk and a webhook's rescan never wait for a
decode, because the worker runs no catalog agent and holds none of the
`Library`'s catalog claim.

The worker gets its videos from the bus. When every phase of a
`Job` of the `Library` has ended, the `Job`'s close container reads
the trickplay gap from its copy of the catalog, with the `spec.refresh`
time applied, and publishes each video as one retained message on the
broker that media-operator runs, numbered from 0, and then the count
of them:

    liken/library/libraries/<namespace>/<library>/missing/trickplay/<job>/<index>
    liken/library/libraries/<namespace>/<library>/missing/trickplay/<job>/count

Each message holds the video's path, its size, and its length. The
close container waits until the broker holds the count before it
writes the `Job`'s enrich run, and a list the broker did not take is a
failure in that run. The list takes the gap newest arrival first, so
a video imported during a long backlog is near the front of the next
list. The arrival is the time the arrival fact recorded for the path in
`.liken/arrival.yaml`. A file that replaces another at the same path
keeps that time, so an upgraded file does not move to the front.
Videos that arrived in the same second keep path order, so the
episodes of one import sit at neighboring indexes. The list is the
whole gap, up to 10,000 videos, and the next `Job` lists the rest.
[Fewer videos per worker](#fewer-videos-per-worker) describes a
shorter list. You can read the videos that wait with an MQTT client
that connects to the broker as
[Connect a client](https://liken.sh/mqtt/docs/guides/connect-a-client/)
shows, subscribed to this topic:

    liken/library/libraries/media/movies/missing/#

When that `Job` has finished, the bus holds its count, and no trickplay
worker of the `Library` runs, the operator starts one, named
`<library>-trickplay-<suffix>`. The worker is an Indexed `Job` with
one completion for each video of the list, so each pod works one
video, and the `Job` controller starts the next index when a pod ends.
Each pod reads the message at its own index, and checks the video
again before it decodes it. It passes over a video that is gone, a
video whose size changed, and a video with an attempt in
`.liken/trickplay.yaml` from after that enrich run finished. When the
video is done, or passed over, the pod asks the operator to rescan the
video's title folder through the `Library`'s webhook address, so the
catalog shows the tiles, or the change, within seconds. The rescan's
`Job` publishes a list, so a list of only passed-over videos still
starts the next worker.

A pod that dies before it answers, such as a decode the kernel kills
for memory, writes no attempt. Kubernetes runs its index again, up to
twice. The last pod of the index records an error attempt for the
video before it starts the work, and asks for a rescan that reads it.
If that pod dies too, the error stands, and the video stays out of the
gap for a day, as any error does, so it does not lead every later list
and hold the rest of the backlog back. If the pod finishes, its own
attempt replaces the error. A pod whose message is gone, because the
broker restarted, has nothing to do and ends. Its video stays in the
gap, and the next `Job` lists it again.

The operator clears a list from the bus when the worker that took it
has finished, and when a newer list of the same fact replaces a list
that no worker took.

The worker has no time limit of its own. A backlog runs to the end of
the list in one `Job`, and a `Job` that runs for 24 hours reaches its
deadline. The videos whose indexes did not run stay in the gap, and the
end of the next `Job` of the `Library` lists them for another worker.
To keep each worker within its deadline, set `videosPerJob`, as
[fewer videos per worker](#fewer-videos-per-worker) describes.
`kubectl get job` shows the worker's completed indexes out of its
count, and `status.failedIndexes` names the indexes that failed. Each
pod has its own log:

    kubectl -n media get jobs -l library.liken.sh/library=movies,library.liken.sh/worker=trickplay
    kubectl -n media get pods -l library.liken.sh/library=movies,library.liken.sh/worker=trickplay

The operator deletes each pod of a worker that succeeded, as soon as the
`Job` has counted the pod's index as complete, and the pod's GPU claim
goes with it. The `Job` keeps the count, so `kubectl get job` still
shows every completed index. So the pods that you see are the ones that
run now and the ones that failed. A failed pod stays until the `Job` is
deleted, so you can read its log. The operator deletes finished pods
because Kubernetes keeps every pod of a `Job` until the `Job` itself is
deleted, and a worker with thousands of finished pods, each with a GPU
claim, can slow the scheduling of the new pods.

The worker decodes on a GPU when `spec.trickplay.gpuResourceClaimTemplate`
names a `ResourceClaimTemplate`, as the next section describes.
`ffmpeg` decodes through VA-API, and it stops at the first frame the
GPU does not decode, such as the first frame of an AV1 file on a GPU
with no AV1 decoder. The worker logs `ffmpeg`'s error and decodes the
file again in software, so a file the GPU refuses still gets its
tiles. The same happens when the driver cannot open the GPU at all.
Only a file that the software decode also refuses records a miss.
With no template, the worker decodes in software.

#### Tiles of an HDR video

An HDR video stores a wider range of brightness and color than a
thumbnail can hold. So the worker tone maps the frames of an HDR10,
HDR10+, HLG, or Dolby Vision video to SDR, and its thumbnails look
close to the picture that a player shows on an SDR screen. The tone
mapping runs on the CPU, also when a GPU decodes, and it works on
frames that are already the size of a thumbnail. The decode takes
almost all of the time of either kind of video.

The color tags in the video's `.liken/probe.yaml` record decide:

- A stream with the `smpte2084` or `arib-std-b67` transfer function is
  tone mapped. This includes a Dolby Vision video with an HDR10 or HLG
  base layer, which is most of them. The worker reads that base layer
  and ignores the Dolby Vision metadata.
- Dolby Vision profile 5 has no such base layer. Its colors need
  metadata that changes with each scene, and no filter that runs on
  the CPU reads it. The worker applies one fixed conversion instead. The
  scene is easy to recognize and its brightness is close, but a
  thumbnail can have a slight tint.
- A video with no transfer function in its tags is treated as SDR. If
  such a video is HDR, its thumbnails look gray. Correct the tags in
  the file, and delete its `.trickplay` directory after the next probe.

Earlier releases did not tone map, so the thumbnails of an HDR video
look gray and have little color. The walk finds those videos and opens
their trickplay gap again, and the worker makes their tiles once more.
It does this for HDR videos only. A video keeps its gray thumbnails
until the new ones replace them. After an upgrade, `status.gaps` can
therefore show a trickplay gap as large as the number of HDR videos in
the library, and each one costs a full decode of the video. The worker
writes `toneMapping: 1` in the attempt in `.liken/trickplay.yaml` for
each video it has answered. A decode that does not finish is tried again
after a day, and after a second one in a row the video waits 30 days.

Tiles that Jellyfin made stay as they are, and so does a `.trickplay`
directory that holds another width as well. Tiles in the worker's own
layout that a person made with `ffmpeg` look like the worker's, so it
replaces them for an HDR video.

If several operators write to one volume, upgrade all of them. An
earlier release drops `toneMapping` from a folder's ledger when it
writes there, and the worker then makes those tiles again.

#### A worker on a GPU

The operator does not build the GPU claim of a worker. A claim can
take any shape that dynamic resource allocation allows, and the choice
of a GPU is the cluster owner's, so the device classes and selectors
stay in your own YAML. You write a `ResourceClaimTemplate` in the
namespace of the `Library`, and the `Library` names it in
`spec.trickplay.gpuResourceClaimTemplate`,
`spec.appearances.gpuResourceClaimTemplate`, or
`spec.titles.gpuResourceClaimTemplate`. Each pod of the worker
claims a device from that template. The field is named for the role
of the claim, the GPU the worker decodes on, so a claim for another
kind of device, such as an NPU for the face models, takes a field of
its own.

Every worker needs a GPU whose VA-API driver decodes the library's
video, 10-bit HEVC included, and scales 10-bit frames. A render node
alone does not say what its driver can do. On a fleet of mixed GPUs, a
pod can then land on a GPU that the image's driver cannot open, such as
an AMD GPU when the image holds the Intel driver. `ffmpeg` then fails
on every video before it reads a frame, and the worker decodes every
video in software, which is slower and uses the node's CPU. So the
template pairs the render node
with a `media.liken.sh` capability device of the same GPU, and the
scheduler places the pod only on a GPU whose driver states that it
decodes and scales 10-bit video.
[Claim a GPU by what it decodes](https://liken.sh/media/docs/guides/claim-a-gpu-by-capability/)
describes the capability devices and writes the `decode-10bit` class.
The `gpu-render` class here selects every render node that `liken`
publishes:

```yaml
apiVersion: resource.k8s.io/v1
kind: DeviceClass
metadata:
  name: gpu-render
spec:
  selectors:
    - cel:
        expression: |
          device.driver == "liken.sh" &&
          has(device.attributes["liken.sh"].renderNode)
---
apiVersion: resource.k8s.io/v1
kind: ResourceClaimTemplate
metadata:
  name: trickplay-gpu
  namespace: media
spec:
  spec:
    devices:
      requests:
        - name: gpu
          exactly:
            deviceClassName: gpu-render
        - name: decodes
          exactly:
            deviceClassName: decode-10bit
      constraints:
        - requests: [gpu, decodes]
          matchAttribute: resource.kubernetes.io/pciBusID
```

```yaml
apiVersion: library.liken.sh/v1alpha1
kind: Library
metadata:
  name: movies
  namespace: media
spec:
  trickplay:
    enabled: true
    gpuResourceClaimTemplate: trickplay-gpu
```

The appearances worker takes a template of the same shape in
`spec.appearances.gpuResourceClaimTemplate`. On a fleet where every
GPU's driver decodes the library's video, the `gpu` request alone is
enough.

This template needs a `liken` release that publishes
`resource.kubernetes.io/pciBusID` on its render nodes. On an older
release, the claim never allocates, and the worker's pods stay
`Pending`.

The operator reads only whether the template exists. When the
`Library` names a template that its namespace does not hold, the
operator starts no worker of that fact, because the worker's pods
would stay `Pending` until the `Job`'s 24-hour deadline. The
`GPUClaimTemplates` condition of the `Library` is then `False` with
the reason `ClaimTemplateNotFound`, and its message names the
template:

    kubectl -n media get library movies -o jsonpath='{.status.conditions[?(@.type=="GPUClaimTemplates")]}'

The operator watches the templates, so the next worker starts as soon
as you create the template. A template that exists but that no node
can allocate leaves the worker's pods `Pending`, and their events say
so.

The `Library` schema has no `render` field. An earlier release of the
operator built a template for each worker from that field, named
`<library>-trickplay` or `<library>-appearances`, with the `Library`
as its owner. The operator deletes each such template the first time
it reconciles the `Library`, and leaves a template you wrote at the
same name.

#### A worker on several nodes

At the default parallelism, the worker decodes one video at a time. A
large library can decode several videos at once, on several nodes'
GPUs, with `spec.trickplay.parallelism`,
`spec.appearances.parallelism`, or `spec.titles.parallelism`, the
number of pods the worker `Job` runs at once, from 1 to 16:

```yaml
spec:
  appearances:
    enabled: true
    parallelism: 3
    gpuResourceClaimTemplate: appearances-gpu
```

Each pod claims its own device from the template that
`gpuResourceClaimTemplate` names. The pods prefer different nodes.
When fewer nodes offer the device than the worker runs pods, two pods
share a node and its device, because `liken` publishes a render node
for many claims at once. Every pod goes through the scheduler on its
own, so a node's taint and the pod's resource requests apply to each
one. Kubernetes retries a failed pod up to twice on its own video, and
leaves the other indexes alone. The 24-hour deadline is for the whole
`Job`. The worker counts as running until every index has ended, so
the next worker waits for the last pod.

When you change the parallelism while a worker runs, the operator
sets the running `Job` to the new value, and the `Job` controller
starts or stops pods to match it. The value is never more than the
videos of the worker's list. A change of `gpuResourceClaimTemplate`
does not reach a running worker, because a `Job`'s pod template cannot
change. The next worker uses the new template.

To stop a worker, turn its fact off with `enabled: false`. The operator
deletes the running worker `Job` and its pods. The videos the worker
did not reach stay in the gap, and the list after you turn the fact on
again holds them.

#### Fewer videos per worker

A backlog of thousands of videos at one pod at a time runs past the
worker's 24-hour deadline, so every worker `Job` of it ends `Failed`,
and a video imported during the backlog waits until that worker
ends.
`spec.trickplay.videosPerJob`, `spec.appearances.videosPerJob`, and
`spec.titles.videosPerJob` set the most videos that one worker `Job`
of the fact takes from the gap:

```yaml
spec:
  appearances:
    enabled: true
    videosPerJob: 40
```

The close container of each `Job` of the `Library` then lists that
many of the newest videos of the gap, and the worker `Job` has one
completion for each of them. When the worker ends, the list of a later
`Job` of the `Library` starts the next worker on the rest of the gap:
the rescans that the worker's pods ask for publish lists, and so does
the scheduled walk. Choose a number that one worker finishes well
within 24 hours at its `parallelism`.

A pod asks for no rescan when the volume refuses the write of its
attempt, as a read-only volume does. The next worker then starts after
the scheduled walk.

`status.gaps` still counts the whole gap, and the published count on
the bus is the length of the list. A change of `videosPerJob` reaches
the list of the next `Job`, and a worker that runs keeps its list.
Unset, the list is the whole gap. A list holds at most 10,000 videos
either way.

Two pods can work two episodes of one season at once, and each writes
the season folder's ledger. Each write reads the ledger again just
before it replaces the file, and applies the pod's own entry to what
the other pod left, so both attempts stay. The two writes can still
collide in the moment between that read and the rename. Each pod asks
for a rescan of the series folder, and the operator holds the requests
until its next pass, which walks the folder once.

The tile directory is the one Jellyfin reads and writes. So the worker
accepts a directory Jellyfin made first and leaves it alone. The one
exception is a directory older than the file beside it: when a new
file replaced the video at the same path, tiles made before it arrived
place each thumbnail at the earlier file's times. The worker decodes
the new file and replaces the whole directory. The worker also replaces
its own tiles of an [HDR video](#tiles-of-an-hdr-video) that an earlier
release made. The
[scanning guide](https://liken.sh/library/docs/guides/scanning/#a-file-replaced-at-the-same-path)
says how the walk finds a replaced file. To make the tiles of any
title again, delete its `.trickplay` directory, and the next walk opens
its gap, and the end of that `Job` starts a worker. When a video leaves
its folder, a full walk removes its `.trickplay` directory, as the
[scanning guide](https://liken.sh/library/docs/guides/scanning/#the-outputs-of-a-video-that-left)
says.

### Appearances

The `appearances` fact records which credited actor is on screen at
each second of a feature. It runs where `spec.appearances.enabled` is
set. The fact asks no provider: it matches the faces in the video with
the headshots that the people facts put in `.contributors/`. A first
pass decodes every frame of every feature, so the fact runs in a
worker `Job` of its own, named `<library>-appearances-<suffix>`, in the
same way as the [trickplay](#trickplay) worker. The `Job` that walks
the `Library` publishes the appearances gap on the bus under
`missing/appearances`, and each pod of the worker reads one video,
checks it again before it opens it, and asks the operator to rescan
its title folder when it is done.
`spec.appearances.parallelism` runs the worker on several nodes at
once, as [a worker on several nodes](#a-worker-on-several-nodes)
describes, and `spec.appearances.videosPerJob` limits the videos of
each worker, as [fewer videos per worker](#fewer-videos-per-worker)
describes.

A feature is in the gap when the probe gave it a length and its title
credits at least one actor whose entry holds a headshot. The credits
fact credits a series and not each episode, so an episode takes the
cast of its series. No source records an episode's guest stars yet, so
a guest star has no headshot to match. A title whose cast has no
headshot waits until the headshot fact writes one.

For each video, the worker runs two passes of the `appearances` tool:

1. `appearances detect` decodes every frame of the video with `ffmpeg`,
   finds the faces with the YuNet detector in every keyframe and in a
   frame every second, embeds each face with the SFace model, and
   writes the detections record `.liken/appearances/<file>.jsonl`
   beside the video. This is the only pass that opens the video. The
   detector keeps each face it scores at 0.8 or more, and the record
   marks each keyframe. The record's first line names the record's
   format, the file's size, and the hash of each model. When a record
   on the volume names the current format,
   `liken.sh/appearances/detections/v2`, the file's size, and the models
   of the image, the worker uses it and does not decode again. A record
   of any other format holds the keyframes alone, so the worker decodes
   its video again.
2. `appearances match` embeds the headshot of each actor that the
   title folder's `.liken/credits.yaml` names, and names the faces in
   two passes. The headshot pass names a face for the closest actor when
   the similarity is at least 0.363, the threshold OpenCV publishes for
   SFace, and leads the next closest actor by at least 0.05. The film
   pass then names a face the headshots missed, such as a face in
   profile or decades younger than the headshot, when at least 2 faces
   the headshots named in other samples are close to it, all of them
   name one actor, and they are at least 30% of the faces close to it.
   The match takes 1 to 5 seconds, and it runs on the CPU.

After the match, the worker reads the detections record once more for
its faceless end: the last run of one-second samples in which the
detector found no face. End credits are text, so this run is where the
credits of most live-action films start, and the
[estimated marks](#estimated-marks) read it.

The worker writes the answer to `.liken/appearances.yaml` beside the
video, one entry per file:

    appearances:
        - path: Example Movie (2019).mkv
          size: 4831838208
          embedder: {name: face_recognition_sface_2021dec, sha256: 0ba9fbfa...}
          threshold: 0.363
          margin: 0.05
          gallery:
            - {contributor: .contributors/ad/ada-quill, name: Ada Quill, headshot: found, sha256: 5d2c...}
            - {contributor: .contributors/bo/bo-reyes, name: Bo Reyes, headshot: missing}
          unmatched:
            - {contributor: .contributors/bo/bo-reyes, name: Bo Reyes, headshot: missing}
          named: {headshot: 4326, film: 921}
          people: 21
          faceless:
            start: 7051006
            end: 7469351
    attempts:
        - path: Example Movie (2019).mkv
          at: 2026-10-01T12:00:00Z
          result: found

The entry records the inputs of the answer: the size of the file, the
embedding model, the threshold, the margin, and each actor's headshot
with its hash. `named` counts the faces each pass named, and `people`
counts the actors they name. `unmatched` lists the actors who cannot be
named, because their entry holds no headshot or the detector found no
face in it. `faceless` is the faceless end in milliseconds, from the
first sample of the run to the last sample of the record. Its `start`
and `end` are the same where the last sample holds a face. An entry
with no `faceless` was written before the worker read the faceless end,
so the walk opens its video to the worker again, and the worker reads
the record on the volume and runs the match without a decode.

The faces themselves are in `.liken/appearances/<file>.matches.json`
beside the video, one JSON document of 0.4 to 0.8 MB for a film. Each
face is one observation: the time of its sample in seconds, the face's
place in that sample's line of the detections record, the actor, the
pass that named the face, the similarity to the actor's headshot, and
the closest other actor's similarity. A face named `by` `film` can be
under the threshold. The ledger holds only the counts, because a walk
reads every ledger of a folder on each pass, and the faces of one film
would make the ledger entry about 700 KB. A failed pass is an `error`
attempt whose `reason` holds the tool's own error text, and the worker
tries the file again after a day.

The match also writes `.liken/appearances/<file>.spans.json` beside
the video, for the screens. It holds spans, not samples: each run of
samples that names the same actors, with the actors left to right in
the order they stand in the picture, and each actor's name, character,
headshot, and dates. Each sample stands for the time halfway to its
neighbours, and never past the next keyframe, where a cut can fall. The
actors named last hold through samples that name nobody for up to 10
seconds, and two samples in a row with no face end the span. When a person plays a video whose answer is
`found`, the screen's browser names the spans file and the library's
`.contributors/` in the `Play`. The display then shows who is on screen
when the film pauses. The
[tool's README](https://github.com/liken-sh/liken/tree/main/library-operator/appearances#the-spans-file)
gives the file's shape.

A found answer stands until a new file replaces the video at its path.
The answer does not change when a headshot or the credits change. To
match a title again, delete its `.liken/appearances.yaml`. The next
walk opens the gap, and the worker uses the detections records on the
volume and runs only the match. To match every title again, set
`spec.refresh.appearances` to the current time, as the
[When a fact asks again](#when-a-fact-asks-again) section describes
for every fact. A refresh also decodes again each video whose record
is of an earlier format, and the match then rewrites its ledger entry
and its spans file in place.

    kubectl -n media get jobs -l library.liken.sh/library=movies,library.liken.sh/worker=appearances

The worker runs on the `library-operator-appearances` image, which
carries the tool, Intel's OpenVINO runtime, Intel's OpenCL runtime for
the GPU, and the two models from
[OpenCV Zoo](https://github.com/opencv/opencv_zoo): YuNet under the MIT
license and SFace under the Apache 2.0 license. The operator names the
image at its own tag, and `APPEARANCES_IMAGE` on the operator's
`Deployment` names another. The container requests one core of CPU and
may take `1536Mi` of memory. The largest measured run held 740 MB in
the tool and `ffmpeg` together, for a 4K file decoded in software. On a
laptop, the detect pass took 1.5 to 4 minutes for a 1080p film and 6
minutes for a 4K film through VA-API, and 34 minutes for the 4K film in
software. The worker allows each detect pass 6 hours.

With no template, the worker decodes and runs the models on the CPU.
`spec.appearances.gpuResourceClaimTemplate` names a
`ResourceClaimTemplate`, as [A worker on a GPU](#a-worker-on-a-gpu)
describes for both workers. With the claim, `ffmpeg` decodes and scales the video on
the render node through VA-API, and OpenVINO runs the models on the
Intel GPU. Some GPUs decode a format that their video processor cannot
scale, such as 10-bit HEVC on an older Intel GPU. The worker tries the
GPU's scale on the first 2 seconds of each video, and where that fails,
the GPU decodes and the CPU scales. The decode on the render node stops
at the first frame the GPU refuses, and the worker decodes the file
again in software. OpenVINO compiles the models for the GPU when the worker
starts, which took seconds in the measurements, and it keeps the
compiled kernels in an `emptyDir` that the detect and match passes of
the pod's one video share.

#### Checking the faces by hand

`appearances review` shows a person what the match named, on a copy of
a title folder on a workstation. It runs no model and writes nothing
into the folder. Never run the tool on the library itself. The copy
needs the title folder with its `.liken` directory, and the
`.contributors/` entries its credits name, at the same paths under a
common root. The
[tool's README](https://github.com/liken-sh/liken/tree/main/library-operator/appearances)
says how to build it and how to install the runtime.

    appearances match "Movies/Example Movie (2019)"
    appearances review "Movies/Example Movie (2019)" --sheets 24 --play

`--play` opens `mpv` with a chapter for each span and a box around each
face: green for a named face, yellow for a face near the threshold or
the margin, and red for a face no actor is close to. `--sheets 24`
writes contact sheets of the faces named for each actor, weakest
first. `--threshold` and `--margin` show the result of other values
with no pass over the video. For an episode, run the match on the
season folder and name the series' credits:

    appearances match "Series/Example Show/Season 01" --credits "Series/Example Show/.liken/credits.yaml"

### Titles

The `titles` fact reads the text on screen in the last minutes of each
video, so that the second the end titles start can be placed from the
video's own picture. It runs where `spec.titles.enabled` is set:

```yaml
spec:
  titles:
    enabled: true
    parallelism: 2
    gpuResourceClaimTemplate: decode
```

The fact asks no provider. A first pass decodes the last 15 minutes of
every film and the last 6 minutes of every episode, so the fact runs
in a worker `Job` of its own, named `<library>-titles-<suffix>`, in the
same way as the [trickplay](#trickplay) worker. The `Job` that walks
the `Library` publishes the titles gap on the bus under
`missing/titles`, and each pod of the worker reads one video, checks
it again before it opens it, and asks the operator to rescan its title
folder when it is done. `spec.titles.parallelism` runs the worker on
several nodes at once, as
[a worker on several nodes](#a-worker-on-several-nodes) describes, and
`spec.titles.videosPerJob` limits the videos of each worker, as
[fewer videos per worker](#fewer-videos-per-worker) describes.

A video is in the gap when it is the main video of a title and the
probe gave it a length. A database's mark for the video is not needed.

For each video, the worker runs `titles read`. The tool decodes the end
of the video with `ffmpeg` at one frame a second. A text detector finds
the text in each frame, and a text reader reads the lines of every
eighth frame. The tool writes the reading to
`.liken/titles/<file>.jsonl` beside the video: a header with the file's
size, the part of the video that it read, and the two models, and then
one line for each second, with the share of the frame that text
covers, how dark the frame is, how much it changed, and the lines that
the reader read. The worker writes its attempt to `.liken/titles.yaml`.
A reading stays until the file at its path is replaced. A read that
fails is asked again after a day, and its attempt holds the tool's own
error. To read the failed videos again sooner, such as after a release
that fixes the tool, set `spec.retry.titles` to the current time. To
read every video again, set `spec.refresh.titles`. The
[When a fact asks again](#when-a-fact-asks-again) section describes
both fields.

#### The model

The library fits a model of its own on the readings. A video is a
lesson for the model when it has a reading and a provider's mark of
where its end titles start, from the [marks](#intro-and-credits-marks)
fact. No model comes with the operator, and no video of one library
reaches another library's model.

The operator starts a fit `Job`, named `<library>-titles-fit-<suffix>`,
when the library holds 100 such videos of 30 films and series. The
count of films and series is there because the episodes of one series
show one style of titles. It starts another fit each time the count
has grown by half. The `Job` is one pod on the same image. It reads the
readings and the marks ledgers from the volume, runs `titles train`,
and writes the model to `.liken/titles/model.json` under the library's
root. The model belongs to the whole `Library`, so the close container
that removes the other files of the root's `.liken/` keeps it. `train` leaves out the marks that a first model placed far from
and was sure about, because a share of the providers' marks is wrong.
It scores the model on videos it was not fitted on, each without its
film or series, and a model that places under 30% of them within 30
seconds of their marks is rejected, so the library keeps the model it
has. The floor catches a broken fit, such as a fault in the readings or
the marks. It does not reject a model because a library's marks are
loose: a model that works scores far over 30% even against loose marks. Plan 96 in `library-operator/plans/completed/` holds the measurements that
each of these numbers comes from.

The `EndTitlesModel` condition of the `Library` reports the model:

| Status | Reason | Meaning |
|---|---|---|
| `True` | `Fitted` | The library has a model, and the message gives its score. |
| `False` | `WaitingForMarks` | Too few videos have a reading and a mark, and the message gives the count. |
| `False` | `Fitting` | The first fit runs. |
| `False` | `Rejected` | The last fit gave a model under the floor, and the library has no model. |
| `False` | `FitFailed` | The last fit failed, and the message holds the tool's own error. |

`status.titlesModels` holds the score: the videos the model was fitted
on, the marks left out, and the percent of the scored videos placed
within 3, 10, and 30 seconds of their marks. A share of the marks is
wrong, so a model that works does not reach 100. The gauges
`library_titles_model_within_ratio` and `library_titles_model_videos`
hold the same numbers, so the score of each fit has a history.

    kubectl -n media get library movies -o jsonpath='{.status.titlesModels}'

A placing `Job` then places the end titles of every reading with the
model, as [Placing the end titles](#placing-the-end-titles) describes.

    kubectl -n media get jobs -l library.liken.sh/library=movies,library.liken.sh/worker=titles

The worker runs on the `library-operator-titles` image, which carries
the tool, Intel's OpenVINO runtime, and two models of
[PaddleOCR](https://github.com/PaddlePaddle/PaddleOCR) under the Apache
2.0 license: the PP-OCRv3 text detector and the PP-OCRv4 text reader.
The operator names the image at its own tag, and `TITLES_IMAGE` on the
operator's `Deployment` names another. The container requests one core
of CPU and may take `1536Mi` of memory. The worker allows each read
one hour.

The text models run on the CPU. With no template, `ffmpeg` decodes in
software too. `spec.titles.gpuResourceClaimTemplate` names a
`ResourceClaimTemplate`, as [A worker on a GPU](#a-worker-on-a-gpu)
describes, and with the claim `ffmpeg` decodes and scales the video on
the render node through VA-API. The tool decodes a video that the
render node refuses again in software.

#### Placing the end titles

The placing `Job` writes the second that each video's end titles start
into the catalog, from the video's reading and the library's model. The
operator starts it, named `<library>-titles-place-<suffix>`, when the
library has a model and one of these holds:

- No placing has run with the model in `status.titlesModels`. A new
  fit places the whole library again this way.
- The catalog holds fewer placements than the last placing wrote, and
  the `Job` of that placing is gone. A catalog that is built again gets
  its placements back this way.
- 50 readings have landed since the last placing, so a worker that
  reads for days does not start a `Job` for each video.
- A reading has landed since the last placing, and no titles worker of
  the library runs, so the last videos of a backfill and a single new
  episode do not wait for 50.

The `Job` is one pod on the titles image, with the catalog agent of a
library `Job` beside it on the library's catalog claim. So it runs only
while no other `Job` of the library that holds that claim runs, and a
walk waits for it. It also waits for a fit `Job`. It mounts the library
read-only, writes the paths of the videos into a file in an `emptyDir`,
and runs `titles place` once, on four threads, over every reading, because
`place` places the episodes of a folder together. A reading that the
catalog names and the volume does not hold is left out.

Each video whose reading holds end titles gets one row in the catalog's
marks table, of the kind `credits-placement` and the source `titles`,
with the placement's confidence. A screen ignores that kind. A video
whose reading holds no end titles gets no row, because a mark with no
start means "from the start of the file". The `Job` writes only the rows
that changed, deletes the row of a video that has no placement now, and
then derives the library's mark estimates again, as the close container
of a library `Job` does. The estimate takes a placement with a confidence
of 0.6 or more over every other clue, as
[Estimated marks](#estimated-marks) describes.

The `Job` publishes its result on the bus, and `status.titlesModels`
holds the last run under `placed`: when it ended, the time of the model
it placed with, the readings it found, the placements the catalog holds,
how many of them have a confidence of 0.6 or more, and how many readings
hold no end titles. A run that found no model on the volume, or whose
`titles place` failed, records `failed` with the tool's own words and
keeps the rows it found. Each run posts one `Event` on the `Library`:
`EndTitlesPlaced` (`Normal`) with the counts, or
`EndTitlesPlacingFailed` (`Warning`) with the reason. The gauge
`library_titles_placements` holds the placements, the sure ones, and
the readings with no end titles.

A library that turns `spec.titles.enabled` off keeps its readings and
its model on the volume, and it keeps no placement. The close container
of the library's next `Job` deletes the placements from the catalog and
derives the mark estimates again, so each video's credits answer comes
from its other clues. A library that turns the fact on again gets its
placements back from the next placing `Job`.

    kubectl -n media get library movies -o jsonpath='{.status.titlesModels[0].placed}'
    kubectl -n media get jobs -l library.liken.sh/library=movies,library.liken.sh/worker=titles-place

The container requests one core of CPU and may take `1Gi` of memory.
`titles place` may run for an hour.

### Identification

The identity fact asks TMDb for the folder's title and runs a fixed
sequence of tests: the title, then the year, then a year on either side,
then, for a series, the episode names, then the runtime within five
minutes. The episode test reads the episode titles from the file names
of the folder's first season. It keeps a candidate whose season on TMDb
has at least two of them and at least half. So a series folder named
with the title alone identifies without an `.nfo` file. One survivor is the
answer, and its reason is recorded. Several survivors become candidates
in `.liken/identity.yaml`, and the title counts in `status.waiting`
until a person names the right `uniqueid` in the `.nfo`. A title no
provider can name counts in `status.unresolved`.

The identity fact gives every title the ids liken keys titles on: the
TMDb and IMDb ids for a movie, and the TheTVDB, TMDb, and IMDb ids for a
series. A title stays in the identity gap until it holds all of them,
whether the ladder named it, a person did, or another tool such as
Sonarr wrote its `.nfo`.

A title that holds a TheTVDB or IMDb id and no TMDb id never climbs the
ladder, because a search by name could match a different show with the
same name. The fact asks TMDb's find call with each of those ids. Where
every answer names the same title, the fact writes its TMDb id, and the
ledger's reason names the calls, such as `find by tvdb 113981 and imdb
tt0099864`. Where two ids name two different titles, both become
candidates in `.liken/identity.yaml`, and the title counts in
`status.waiting`. Where TMDb names no title, the title counts in
`status.unresolved`.

Once a title has its TMDb id, TMDb's external ids call gives the rest,
and the fact writes each id the title lacks into the `.nfo` file. An id
the `.nfo` file already holds stays as it is. The TMDb id carries
`default="true"` only where no other uniqueid carries it, so a file
Sonarr wrote keeps its TheTVDB id as the default. A title TMDb holds no
id for is asked again after thirty days, and a call that failed is asked
again the next day.

Sonarr rewrites `tvshow.nfo` when it refreshes a series, and the rewrite
drops the TMDb id. The fact writes back the ids its ledger holds,
without asking TMDb, as long as every id the ledger and the `.nfo` file
share still agrees. An id a person changed means a different title, so
the fact asks the find call again.

A movie can lose its whole `.nfo` file, as when Radarr upgrades the
movie's video and deletes `movie.nfo`. When the file is gone or holds
none of the facts, the next walk opens the `identity` gap, and the fact
writes back the ids from its ledger without a search by name. To reject a
wrong match, change the id in the `.nfo` file to the right one. If you
delete the ids and leave the plot, the fact doesn't write them back from
the ledger.

OMDb uses the IMDb id to look up the title. Fanart.tv uses the TMDb id
for a movie and the TVDB id for a series. These ids identify the title;
OMDb and Fanart.tv still require their own API keys, configured through
each provider's `secretRef`.

A movie's canonical id prefers TMDb, so a movie that held an IMDb id
alone moves from `movie:imdb:…` to `movie:tmdb:…` on the scan after the
fact writes its TMDb id. Its old id stays an alias of the new one, and
the progress store finds a work through its aliases, so the movie keeps
its place. A series keeps its canonical id, because a series prefers
TheTVDB.

### A season that is another show

Providers do not agree on what a series is. Netflix's anthology
`Monster` is one series of four seasons on TheTVDB and IMDb, and Sonarr
puts it in one folder, `Monster (2022)/Season 01` to `Season 04`. TMDb
and TVmaze give each installment its own show:

| Season | TheTVDB | TMDb | TVmaze |
|---|---|---|---|
| Dahmer | `389492` season 1 | `113988` season 1 | `50907` season 1 |
| Menendez | `389492` season 2 | `225634` season 1 | `68626` season 1 |
| Ed Gein | `389492` season 3 | `286801` season 1 | `86754` season 1 |
| Lizzie Borden | `389492` season 4 | `299939` season 1 | `87597` season 1 |

The series folder holds one id for each provider, so no TMDb id fits
all four seasons. To tell the facts which show a season is on a
provider, add a `<showid>` to the season folder's `season.nfo`:

    <season>
      <showid type="tmdb" season="1">225634</showid>
      <showid type="tvmaze" season="1">68626</showid>
    </season>

`type` names the provider, by the names a `<uniqueid>` takes: `tmdb`,
`tvdb`, `imdb`, or `tvmaze`. The text is the show's id on that
provider, and `season` is that show's season. Without `season`, the
show's season is the folder's own. An episode keeps its number, so
`S02E03` of the folder is episode 3 of season 1 of TMDb's `225634`.
Jellyfin and Kodi read `season.nfo` too, and skip an element they do
not know.

These facts read the mapping before they ask about a season or an
episode:

* `episode-thumb` and `season-poster` from TMDb ask the mapped show
  and season.
* `season-poster` and `season-banner` from Fanart.tv read the season
  art of the mapped TheTVDB show.
* `marks` from TheIntroDB and IntroDB send the mapped id with its
  season.

Every other fact asks about the series as a whole, with the ids in
`tvshow.nfo`. The IMDb ratings of episodes read each episode's own
IMDb id, and they do not read the mapping.

Each attempt records the mapping it asked under. When you add,
change, or remove a `<showid>`, the next walk opens these facts again
for the season's episodes, and the next `Job` asks again. An episode
still or a season poster that the art phase wrote under the earlier
mapping leaves the catalog until the phase writes the new one over it.
The phase writes over the file only while the file is as the phase
left it, so a still you replaced by hand stays. A `<showid>` the walk
cannot use, such as one with no id or an unknown `type`, is skipped,
and the walk logs one line that names the file and the reason.

### The write rule

Each program that writes into a library is responsible for some kinds
of file. The operator is responsible for the `.nfo` elements of its
facts, its art, its `.trickplay` directories, and its `.liken/`
records. The download managers are responsible for the videos and
their extras, and they adopt and delete an episode's `-thumb.jpg`. The
operator removes a `.trickplay` directory and the `.liken/` records of
a video that left its folder, whoever wrote them, and it leaves the
kinds that other programs own.

Each fact owns a fixed group of elements in the `.nfo` file and writes
nothing outside it. The `overview` fact owns the plot, the genres,
the studios, a series' creators, the premiere date, and the runtime.
`tagline` owns the tagline, by a rule of its own that
[Taglines](#taglines) describes. Each
rating owns its one element. `credits` owns the actors, directors,
and writers. Before a fact writes again, it hashes the group as it is
now and compares that hash with the one it recorded after its last
write. If the hashes differ, another writer changed that group. The
fact records a fight and does not write the group. `status.fights`
counts the fights. A group that has no element left is not a fight:
no writer holds it, so the fact writes it again. Radarr deletes
`movie.nfo` when it upgrades a movie's file, and this rule lets each
fact fill the new file. The next walk opens the gaps of the overview,
the tagline, the certification, and the ratings, as
[A file replaced at the same path](https://liken.sh/library/docs/guides/scanning/#a-file-replaced-at-the-same-path)
describes. The cast on the screens stays, because it comes from
`.liken/credits.yaml`. To write the cast into the new `.nfo` file as well,
refresh `credits`.

A series' creators are the people TMDb names under `created_by` and the
people TVmaze names in the show's crew with the type `Creator`. The
`overview` fact writes one `<creator>` element for each, and the
series page shows them in its facts line. They are not the series'
`<director>` and `<writer>` elements, because those name the people
who directed and wrote its episodes. The `overview` fact asks again
only for a title with no plot, so a series that already has a plot
gets its creators when you refresh the fact, as
[When a fact asks again](#when-a-fact-asks-again) describes:

    kubectl liken library reenrich series --only overview

Radarr and Sonarr write their `.nfo` files again when they refresh a
title, and they leave out ratings they have no element for, such as
Metacritic. So each rating fact also records the score it got in its
`.liken/<fact>.yaml`. When the `.nfo` file holds no rating from that
site, the walk takes the score from there, and the title keeps it on the
screens. A rating in the `.nfo` file comes first. Jellyfin reads the
`.nfo` file alone, so it shows only the ratings the file holds.

A recorded score belongs to the title's ids. If you correct an id in the
`.nfo` file, the walk no longer uses the score, and the fact asks again.
The same is true of a rating that an earlier version of the operator
wrote with no score in the record, once the `.nfo` file has lost it. After an upgrade, the next
runs ask about each such title once, within the provider's daily limit.

An art file that already exists is never replaced. The fact records it
as answered and downloads nothing. The one exception is an episode's
thumbnail that is older than the episode's file, where a new file
replaced the video at the same path. That thumbnail is a frame of the
earlier file, so the fact downloads the still again and writes it over
the old one.

When a provider offers several images for one art file, the fact takes
the image with the most votes in the first language it tries, and an
image of any language when none of them has one. The backdrop,
`fanart.jpg`, tries an image with no text first and then English,
because the browser draws the backdrop behind the title's logo and
name, and a backdrop with the title in it shows the title twice. Every
other art file tries English first and then an image with no text.
TMDb states an image with no text as a null language, and Fanart.tv
states it as the language `00`.

Every file lands whole: the writer fills a temporary beside it and
renames the temporary into place. Two clusters can mount one library,
each with its own `Library` over the same root, and their writers can
reach one file at once. A writer that changes a file it read, an
`.nfo` file, a `.liken` ledger, or a person's `contributor.yaml`,
reads the file again just before its rename. Where another writer
changed the file in between, it applies its change to what that
writer left, so neither change is lost. The two clusters can still do
the same work twice. The check keeps each other's writes, and it does
not divide the work between them.

### Taglines

The media browser leads a film's card with its tagline, because the
poster beside it already has the title. A film with no tagline shows its
title twice. The `tagline` fact fills the `<tagline>` element of the
`.nfo` file of each movie and each series, and only `tmdb` serves it.

Radarr writes an empty `<tagline />` into every `movie.nfo`, beside the plot
and the genres. So the fact treats an empty element as a missing one. It
puts the tagline in its place and leaves the rest of the file as it is. A
tagline that a person or another program wrote stays, also when you
refresh the fact. If it replaced one that the fact wrote, a refresh
records a fight.

When Radarr writes the file again, it empties the element. The fact keeps
the tagline in `.liken/tagline.yaml`, and the walk takes it from there, so
the screens still show it:

    items:
      - path: .
        provider: tmdb
        id: {tmdb: 4242}
        written: 2026-12-23T19:02:11Z
        tagline: The ice remembers.

The fact puts the tagline back in the file once its last attempt is
thirty days old, so it and Radarr don't keep changing the file for each
other. Until then, Jellyfin and Kodi show none, because they read the
`.nfo` file. To put the taglines back sooner:

    kubectl liken library reenrich movies --only tagline

TMDb has no tagline for some titles. The fact records a miss and asks
again after thirty days. It asks nothing about a title whose folder it
can't write to.

After an upgrade from a version without this fact, the next full walk
fills the taglines of the whole library. The fact sends one request for
each title that has none. It takes about a second for each title on a
network volume, so about half an hour for 1,600 films. To start it now,
run `kubectl liken library rescan movies`. If your `tmdb` provider has
`spec.facts`, add `tagline` to the list. The `overview` fact no longer
writes a tagline.

### People

The `credits` fact writes each title's cast and crew into
`.liken/credits.yaml`, and it gives each credited person one entry in
`.contributors/` at the library root. A credit looks for its entry by
id first. When the catalog holds an entry with one of the credit's
ids, the credit names that entry, whatever the spelling of the name.
A credit that holds an IMDb id and no TMDb id asks TMDb for the TMDb
id first, when the `Library`'s sources name a `Ready` `tmdb` provider.
When no id finds an entry, the credit uses the entry at the slug of
the name. A second person of the same name gets the slug with an id,
such as `nora-vance-tmdb-992`.

`credits.yaml` holds the people a screen shows: the billed cast, the
directors, and the writers. When TMDb answers the fact, the fact also
writes `.liken/billing.yaml` beside it, with every person TMDb credits
for the title and each person's department and job:

```yaml
billing:
    - name: Nora Vance
      department: Acting
      job: Actor
    - name: Bo Vance
      department: Camera
      job: Director of Photography
```

No screen and no table of the catalog reads `billing.yaml`, and the
people in it get no entry in `.contributors/`. The file is for a
program that looks for a title's people by name. IMDb's datasets and
TVmaze state no crew to the fact, so an answer from one of them leaves
the file as it is.

A credit from IMDb's datasets names a person by the IMDb id alone. So
it finds the entry a TMDb credit wrote for the same person by that id,
or through the TMDb id that TMDb's find call gives for it, and the
person keeps one entry. An entry the datasets created holds the IMDb id,
and `contributor.ids` fills its TMDb id, its biography, and its
headshot the same way.

The `contributors` container fills each entry. `contributor.ids`
writes the birth date, the death date, and the person's ids in other
databases into `contributor.yaml`. For an entry that holds only an
IMDb id, it asks TMDb for the TMDb id first. `contributor.biography`
and `contributor.headshot` write `biography.txt` and `headshot.jpg`
beside the entry where no file of that name exists.

TMDb deletes a person who was entered twice. It then answers `404` for the
id that an entry holds. Each of the three facts records that as a miss and
asks again after thirty days. The entry stays as it is.

Two entries can hold one id, for example when two providers spell one
name two ways. After it writes the ids, `contributor.ids` merges each
group of entries that share an id into one entry:

- The entry at the slug of its own name, with no id suffix, stays. If
  no entry of the group is at such a slug, the entry with the most ids
  stays.
- The entry that stays gets every id of the group. `biography.txt` and
  `headshot.jpg` move to it where it has no file of that name.
- Each other entry keeps a `contributor.yaml` with one field,
  `mergedInto`, the path of the entry that stays. The catalog shows no
  person for such an entry.
- The next `Job` of the `Library` moves each credit that names a
  removed entry to the entry that stays. The nfo phase moves the
  credits, and it can end before the merge, so the move waits for that
  `Job`. The contributors phase of the same `Job` then deletes each
  removed entry that no credit names.

The merge leaves a group whole in two cases, and
`.liken/contributor.merge.yaml` in each entry of the group records
the reason. A `held` attempt means a person edited a
`contributor.yaml` of the group, and `status.fights` counts each entry
of it. A `conflict` attempt means two entries hold two different ids
in one scheme, so they are two people and one of them holds a wrong
id. The merge asks about the group again after thirty days. To hand
an edited entry back to the merge sooner, delete
`.liken/contributor.ids.yaml` and `.liken/contributor.merge.yaml` in
that entry. The next walk opens the gap, and `contributor.ids` then
reads the file as its own.

#### People who died lately

For a week after someone dies, the media browser shows their work in an
[In memoriam](https://liken.sh/library/docs/guides/browser/#people-who-died-lately) strip.
`contributor.ids` reads a person's death date once, so it misses a death
that comes later. The `contributor.deaths` fact finds those. Once a day, it
asks Wikidata for everyone who died in the last 30 days and looks for your
library's people in the answer. The request holds two dates and nothing of
your library.

To turn it on, declare a `MetadataProvider` with a `wikidata` block, and
name it in the `spec.sources` of each `Library`, beside your `tmdb` provider:

    spec:
      sources: [tmdb, imdb, wikidata]

[Keywords and themes](#keywords-and-themes) shows both objects in full. If
your `Library` already names both for its keywords, there is nothing to
change, unless a provider has `spec.facts`. Then add `contributor.deaths` to
the list of the `wikidata` provider, and `contributor.ids` to the list of the
`tmdb` provider. The first ask is on the next walk. After that a `Library`
asks every 24 hours, even when its schedule walks less often.

Anyone can edit Wikidata, so its answer never dates a death. For each person
it names, `contributor.ids` asks TMDb, and writes the date only if TMDb has
one. If TMDb has none yet, it asks again each day until the death is more than
30 days old. `contributor.yaml` then holds the date and the day it was found:

    name: Ada Example
    born: "1930-04-02"
    died: "2026-12-09"
    diedFound: "2026-12-14"

TMDb is also asked each day about everyone whose known death is in the last 30
days. If it answers that such a person has no death date, a date that has a
`diedFound` is removed. An error, an answer that can't be read, or a `404`
for the person removes nothing.

`.contributors/.liken/contributor.deaths.yaml` has the time of the last ask,
its result, and the people that TMDb is asked about each day, with the date
Wikidata or the catalog gave. If Wikidata refuses or answers with nobody, the
result is `error`, the people of the last answer stay on the list, and the
next ask is a day later. To ask again now, set the fact's time in the
`Library`'s [`spec.refresh`](https://liken.sh/library/docs/reference/libraries/).

To see the deaths of the last weeks that the catalog knows:

    kubectl -n media exec media-catalog-0 -c catalog -- /corrosion query \
      "SELECT library, name, born, died, died_found FROM contributors WHERE died >= date('now', '-37 days') ORDER BY died DESC"

To see who TMDb is asked about, and when Wikidata was last asked, which is
the row of `.contributors`:

    kubectl -n media exec media-catalog-0 -c catalog -- /corrosion query \
      "SELECT library, item, result, datetime(at, 'unixepoch') FROM attempts WHERE concern = 'contributor.deaths'"

If you expected someone and they are not on the screen, check these causes:

- **No row in the second query.** The `Library` doesn't name a `wikidata`
  provider and a `tmdb` provider that both serve their fact, or no walk has
  run since you added one. Or Wikidata has no IMDb id or TMDb id for the
  person, or has none that their `contributor.yaml` holds.
- **On the list, with no `died` in the first query.** TMDb has no date
  yet.
- **A `died` that is only a month or a year.** The browser needs the
  day.
- **An edited `contributor.yaml`.** The operator leaves a file that a person
  changed as it is, and doesn't list it. Write `died` and `diedFound` in it
  yourself, or delete `.liken/contributor.ids.yaml` in that directory to
  give the file back.
- **A death more than a week ago.** The browser counts the week from the
  day the date was found only if that was within 30 days of the death.
- **Someone who only wrote.** The strips show the titles that a person
  directed or acted in.

### Trailers

The `trailer` fact records links, not files. It asks every source
that serves it and writes what it finds to `.liken/trailer.yaml`
beside the title, one entry per video: the provider, the provider's
own key, the site the video plays from, the page to watch it on, its
name, its kind (`trailer`, `teaser`, or `spot`), its language, its
resolution where the provider states one, and a score from 1 to 100
with a one-line reason. The catalog's `trailers` table holds the same
rows.

The score ranks the videos of one title, so a screen can take the first.
A video keyed by the title's own id, as TMDb's are, starts at 100. A
video found by a search starts at 90 when its name has the same title
and year. It starts at 60 when the name has the title and no year at
all. A search result whose name has another title or another year is not
recorded. Then the kind takes points off, a teaser less than a TV spot.
A language the household does not prefer takes points off, and so does a
TMDb video that is not marked official. The reason says which of these
applied. Clips, featurettes, and other extras are not recorded at all.
Within one provider, videos with the same name collapse to the best one,
and at most five videos per provider are kept for a title. An Internet
Archive item is kept only when its own video runs eight minutes or less,
because the `movie_trailers` collection holds whole films beside the
trailers.

The preferred languages are the library's `spec.languages`, then the
household's `audioLanguages` from the media operator's
`MediaPreferences`, and `en` when neither names any.

A trailer file beside the title plays as well.

### Intro and credits marks

The `marks` fact records where a video file's intro, recap, credits,
and preview are. It asks every source that serves it about each main
video of an identified movie, and of each episode of an identified
series, once the `probe` fact has measured the file's length. It writes
what it finds to `.liken/marks.yaml` in the folder that holds the file,
the folder whose `.liken/probe.yaml` records the same file:

    marks:
      - path: A Series - S01E02.mkv
        kind: intro
        end: 107000
        source: theintrodb
      - path: A Series - S01E02.mkv
        kind: intro
        start: 7007
        end: 106482
        source: theintrodb
      - path: A Series - S01E02.mkv
        kind: credits
        start: 3253000
        end: 3316000
        source: theintrodb

Each entry is one span: the file, the kind, the start and the end in
milliseconds from the start of the file, and the provider that answered.
An absent `start` is the start of the file, and an absent `end` is the
end of the file. A provider can answer several candidates for one kind,
from several submissions or several releases of the work, and the fact
records every one exactly as the provider answered it. It chooses none.
The catalog's `marks` table holds one row per span, and the media
browser sends every span to the `Play`, where the player in
`media-operator` reads them and offers the skip.

TheIntroDB reads the file's length from the ask, and it answers the
spans of the release whose length is closest, such as the theatrical
cut or the extended one. IntroDB reads no length. A file that holds two
episodes is asked about neither, because each provider places an
episode's spans in that episode's own file.

The fact asks about an episode by the season and the episode number
the catalog holds, which come from the file's name or its `.nfo` file.
TheIntroDB reads those numbers in TheTVDB's default order when the ask
names the series' TheTVDB id, and in TMDb's numbering when it names the
TMDb id. A series whose files follow a DVD or an absolute order gets the
spans of a different episode, so name those files in TheTVDB's default
order.

The community adds marks for a new episode or film in the days after
it comes out, so the fact asks again about a new work sooner than
about an old one. The release date the catalog holds for the movie or
the episode sets the wait after a find or a miss:

| Released | Asked again after |
|---|---|
| in the last 7 days | 1 day |
| 8 to 90 days ago | 7 days |
| more than 90 days ago, or no date | 30 days |

A file that holds two episodes takes the later of their dates. An
error waits one day, whatever the date.

The table applies only where every provider the `Library` names
answered. Where one provider failed, or was not asked, the attempt
records the result `partial`. The file keeps the spans the other
providers answered, keeps the spans the silent provider answered
before, and waits one day, so that provider is asked again the next
day.

A provider that answers `429` waits for the reset its headers name and
asks again. When a provider has spent its allowance for the day, the
reset is hours away, and the fact asks that provider nothing more in
this run. Every later file of the run is `partial`, and the run stops
when every provider has spent its allowance. A file that every provider
answered keeps the window in the table, so the next day's allowance
goes to the files the spent provider missed and not again to the ones
it answered.

Neither Jellyfin nor Kodi reads these marks. Jellyfin keeps its media
segments in its own database, and Kodi's `.edl` file is a different
format, so the fact writes no file other than its ledger.

### Estimated marks

The catalog holds one answer for where each video's credits start and
one for its intro, and every screen uses that answer as it is. So the
up-next card, both watched rules, and the skip over the intro agree on
every screen, and none of them ranks or merges anything while a video
plays. At the end of every library `Job`, after every phase, the close
container computes both answers for each main video of a movie or an
episode, from every clue the catalog holds. It writes each answer as a
row of the `marks` table with the source `estimate` and an ordinal below
zero, beside the providers' rows, which have ordinals from zero. A video
with no clue has no answer, and a screen then raises the up-next card,
and counts a play as finished, by the time left. Nothing on the volume
holds an answer, so it needs no `marks` provider, and a rebuilt catalog
gets it again at the end of its next `Job`.

A provider can give several candidates for one span, from several
submissions or release versions of a file. The candidates that overlap
count as one clue, at the median start and the median end of the group,
so one submission that is off moves the clue little.

The clues come in tiers, and each is read only when the tiers above it
have nothing:

| Tier | Credits, in the second half of the file | Intro, in the first half |
|---|---|---|
| placement | where the [titles model](#titles) placed the end titles, when its confidence is 0.6 or more | none |
| exact | the providers' credits span, and a chapter whose title names the credits, such as `End Credits` or `Outro` | the providers' intro span, and a chapter whose title names the intro, such as `Intro`, `Opening`, or `Main Titles`, up to the next chapter |
| inferred | for an episode, the median length of the credits of the other episodes of the series, taken from the end of this one | for an episode, the median start and length of the intros of the other episodes of the same season, when at least two of them start within 30 seconds of each other |
| inferred | in a subtitle file, the end of the last line before 45 seconds or more with no dialogue that runs to the end of the file, or to a scene of up to three minutes that ends it | in a subtitle file, the first 30 to 120 seconds with no dialogue that end in the first ten minutes |
| faces | for a film whose genres do not include `Animation`, 90 seconds after the start of the [faceless end](#appearances) of its detections record, when the run starts in the last 15% of the film and lasts at least two minutes | none |

The detector of the faces tier finds few drawn
faces, so an animated film can show no face for minutes of its story,
and the tier skips it. It reads only films, because it was measured on
films. The estimate starts 90 seconds into the faceless run, because a
story often ends on a shot with no face, such as a landscape, before the
credits start, and a card that rises a little after the credits start
costs less than one that covers the end of the story. On a home library
on 2026-11-09, against 302 films with an exact credits clue, the faces
tier started a median 84 seconds after that clue, and within two
minutes of it for 80% of the films. It started more than 30 seconds
early for 5 films, 1.7%, and more than two minutes late for 57, where a
film's credits open over scenes with actors in them. Plan 92 of
`library-operator` records the measurement.

Where the clues of one tier differ, the latest one wins for the credits,
because a card that rises a little late costs less than one that rises
over the end of the story. A provider's `preview` span is a limit: a
preview follows the credits, so the answer starts no later than the
preview does, and a video whose only clue is a preview takes its start.
A placement that the model gave a confidence under 0.6 is not a clue.
For the intro, the providers' span and an intro chapter that overlap
are one intro, and the providers' span wins. Where they do not overlap,
the earlier wins.

A credits answer from the placement has the source `titles`, and one
from the faces tier has the source `faces`, so a person can tell where
an answer came from. The answer ends where the providers end the
credits, and has no end where they give none. A film can hold the main
credits, a scene, and more credits. One provider states the scene as a
span of its own, and another gives two credits spans with the scene in
the gap. For the second form, the close container writes the gap as a
`post-credits` row with the source `estimate`, so the player can still
offer the jump to the scene and hold the up-next card until after it.

A `Play` that the media browser creates carries the answer for the
credits and the answer for the intro, and no provider's candidate of
those two kinds. It carries the `recap`, `preview`, and `post-credits`
spans as the providers gave them, and the player merges those.

The probe reads each video's chapters with `ffprobe -show_chapters`,
and it reads each `.srt`, `.vtt`, `.ass`, and `.ssa` file beside a video
for its cue times. It reads no cue times from a subtitle track inside a
video. A line wrapped in a note mark, such as `♪` or `#`, is music and
counts as no dialogue. Of the subtitle files of one video, the estimate
reads the file in the first of the household's `subtitleLanguages` in
`MediaPreferences` that the video has, or else any file, and the full
track before a forced or a hearing-impaired one. A video probed before
the probe read chapters has none recorded until it is probed again, so
name `probe` in `spec.refresh` to read the chapters of a whole library.

### Subtitle event counts

`media-operator` chooses a subtitle track by its role, and a forced
track often has no forced flag and no title that marks it. Its event
count marks it, because a forced track translates only the lines in
another language and holds far fewer events than the full track in the
same language. mpv cannot read that
count, so the probe records it and the browser sends it on each play
request.

For a subtitle stream inside a video, the count is the `NUMBER_OF_FRAMES`
statistics tag that mkvmerge writes into the file's header, which
`ffprobe` reads without reading the video. For a `.srt`, `.vtt`, `.ass`,
or `.ssa` file, the count is every cue with a start and an end, songs
and empty cues included, because the tag of an embedded track counts
every event too. The counts are in the `events` column of the `streams`
table for an embedded track, and of the `files` table for a subtitle
file. A stream with no statistics tag has no count, and the column holds
null, not 0, because a track of 0 events is an empty track and a track
with no count is one the probe could not count.

A record in `probe.yaml` that the probe wrote before it counted events
has no `counted: true`. When such a record holds a subtitle track, the
walk opens the probe gap for its file, and the next probe run reads the
file's headers again and records the counts. A file with no subtitle
track is not read again. A file that does not open records an error,
which lasts its day as any other error does, so you do not need to set
`spec.refresh` for the counts.

### Image subtitle measurements

`media-operator` draws the last line of every subtitle on one row of the
screen at one text size. An image subtitle track, the PGS track of a
Blu-ray or the VobSub track of a DVD, is a set of pictures, and each
disc's author chose the canvas, the text size, and the row. mpv receives
the pictures one cue at a time while it plays, so it cannot tell where a
track usually draws or how tall its text is. The probe measures each
image subtitle stream inside a video once, records three numbers, and
the browser sends them with the track on each play request. A track with
no numbers is drawn where the disc placed it.

The numbers are in rows of the track's own canvas:

- **`canvasHeight`** is the height of the canvas, from the stream's
  presentation compositions for PGS and from the `size:` line of its
  extradata for VobSub.
- **`lineHeight`** is the height of one line of text that has
  ascenders and descenders: the 90th percentile of the heights of
  every line of every cue that the probe read.
- **`inkBottom`** is the row just below the last row of text of a
  usual bottom cue: the median over the cues in the lower half of the
  canvas whose last line is a full line.

A line is a run of rows of ink. Two kinds of run are not counted as a
line. A run in which three of each four rows have no clear pixel
between their first and last ink pixel, or a run taller than a quarter
of the canvas, is a box behind the text or a picture. A track of boxes
or pictures has no cue to measure, so it gets no numbers and plays
where the disc placed it. A run at least 1.7 times as tall as the
median line of the track is two or more lines whose ascenders and
descenders touch, and it counts in neither number.

After the header read, a video with an image subtitle stream gets a
second `ffprobe` read of the packets of every subtitle stream in a window
of 300 seconds that starts at a quarter of the video's duration, after
the opening titles. The probe decodes the pictures in Go and keeps a few
numbers for each cue and no picture. It stops `ffprobe` when every image
stream has 20 cues in the lower half of its canvas. A stream with fewer
than 10 such cues gets a second window at half the duration, and a
stream that still has fewer than 10 gets no numbers. Each window has the
one-minute limit of the header read, and the cues that arrived before the
limit count.

The read costs the bytes of the file in the window, because `ffprobe`
reads the video and the sound to reach the subtitle packets. A window of
300 seconds of a film at 8 Mbit/s is about 300 MB. The stop at 20 cues
ends most reads earlier. A file with many image streams costs one read,
because one read returns every stream. Plan 97 in
`library-operator/plans/completed/` records the measured times on a home
cluster.

Each image stream's entry in `probe.yaml` gets an `image` block, and the
file's record gets `measured: true` and the version of the measurement,
`measurement: 2`:

```yaml
streams:
  - kind: subtitle
    codec: hdmv_pgs_subtitle
    language: eng
    image:
      canvasHeight: 1080
      lineHeight: 61
      inkBottom: 918
counted: true
measured: true
measurement: 2
```

The numbers are in the `image_canvas_height`, `image_line_height`, and
`image_ink_bottom` columns of the `streams` table. Each column holds null
on a stream that is not an image stream, on an image stream that gave too
few cues, and on an image stream that the probe has not measured. A
stream that gave too few cues has no `image` block in a record with
`measured: true`, and the probe does not read it again.

A record in `probe.yaml` that the probe wrote before it measured image
streams has no `measured: true`. When such a record holds an image
subtitle stream, the walk opens the probe gap for its file, and the next
probe run reads the file again, once. A file with no image subtitle
stream is not read again.

A record with `measured: true` and no `measurement` comes from the first
version of the measurement, which counted boxes, pictures, and lines
that touch as lines of text. When such a record has an `image` block,
the walk leaves the record's numbers out of the catalog, so each of its
tracks plays where the disc placed it, and the next probe run reads the
file again, once. Such a record with no `image` block is not read again,
because its streams had too few cues and still have too few. When the window read fails, the probe records
what the header read found and an error, which lasts its day as any other
error does, so you do not need to set `spec.refresh` for the
measurements.

### Active areas

Some videos have their letterbox bars inside the frame. A film of
2.39:1 can be stored as a 1920x1080 frame with black rows above and
below its picture, and mpv draws those rows as picture.
`media-operator`'s display puts a subtitle cue of two or more lines in a
bar below the picture when the bar can hold it, so it needs to know
where the picture ends. The probe measures the active area of each
video stream once, the rectangle of the frame that contains picture,
and the browser sends it with the video stream on each play request. A
video with no area plays with the bar that mpv reports.

The probe reads 8 samples of each video stream, at 1/9, 2/9, and up to
8/9 of the duration, so no sample is in the opening titles or the end
credits. Each sample is one run of `ffmpeg` with FFmpeg's `cropdetect`
filter over one frame: the keyframe at or before the sample's time.
`cropdetect` gives the smallest rectangle of the frame whose rows and
columns are brighter than 0.094 of the pixel's range, the same share
for 8-bit, 10-bit, and HDR video. A black frame gives no rectangle. The
active area is the smallest rectangle that contains the rectangle of
each sample, so a dark scene does not move an edge into the picture.
Each of the four edges of the area must be within 2 pixels of the same
edge of at least 2 samples. Otherwise the stream gets no area. A film
with IMAX scenes gets the whole frame when at least 2 samples are in
those scenes. When only 1 sample is, its top and bottom edges have no
second sample, so the film gets no area. When none is, the film gets
the area of its wider scenes, and in an IMAX scene a cue of two lines
covers the foot of the picture. The samples of one file share the one-minute limit
of the header read.

`ffmpeg` decodes each frame on one thread, which bounds its memory, and
reads about one keyframe of the file for each sample. Plan 102 in
`library-operator/plans/completed/` records the rectangles and the
times measured on a home library.

Each video stream's entry in `probe.yaml` gets an `activeArea` block in
pixels of its frame, and the file's record gets the version of the
measurement, `activeAreaMeasurement: 1`:

```yaml
streams:
  - kind: video
    codec: hevc
    width: 1920
    height: 1080
    activeArea:
      left: 0
      top: 131
      width: 1920
      height: 817
counted: true
activeAreaMeasurement: 1
```

The area is in the `active_left`, `active_top`, `active_width`, and
`active_height` columns of the `streams` table. Each column holds null
on a stream that is not a video stream, on a video stream that the probe
has not measured, and on a video stream whose samples did not agree. A
stream whose samples did not agree has no `activeArea` block in a record
with `activeAreaMeasurement: 1`, and the probe does not read it again.

A record that holds a video stream and has no `activeAreaMeasurement`
was written before the probe measured active areas. The walk opens the
probe gap for its file, and the next probe run reads the file again,
once. A measurement that the record already has at its current version
is kept, so the read of an older file is the header read and the
samples. So when a build with this measurement first runs, every video
of every `Library` is read again, and you do not need to set
`spec.refresh`.

The probe stops starting files 15 minutes after its phase starts, the
same limit the trailer files have, and finishes the file it has. The rest of
the gap waits for the next walk, so each `Job` closes before its
deadline and posts its webhooks. Within each run the probe reads a new
or changed file before a file that it reads again only for the active
area, so a new download does not wait behind the backlog. At 2 to 3
seconds a file, one walk reads about 300 to 450 videos, so a library of
10,000 videos takes about 25 to 35 walks, a day or two at the default
hourly schedule. Each `Library` has its own probe, so the libraries
work through their videos at the same time. To start a walk at once,
run `kubectl liken library rescan <name>`.
When a sample fails, the probe records what the other reads found and
an error, which lasts its day as any other error does.

### Dialogue

The `dialogue` fact makes the words of a video searchable. Its result is
one text file per language, and a screen that searches dialogue reads
those files.

A subtitle file beside the video, such as `Quiet Harbor (1974).en.srt`,
is the text of its language as it is. For a video with no such file, the
fact reads a text subtitle track out of the video and writes it as a
SubRip file in the `.liken/` directory beside it:

    Quiet Harbor (1974)/.liken/dialogue/Quiet Harbor (1974).mkv.en.srt

It takes the subtitle languages of the household's `MediaPreferences`,
and where the household states none, the languages the `Library` prefers.
A video with text in none of them gives a track that names no language,
in a file with `und` in its name. In each language it takes the full
track, then the one for the hearing impaired, then a forced one, and
never a commentary. Beside the video it takes a `.srt` file alone, and
never a forced one. An image subtitle track, such as PGS or VobSub, holds
pictures and no words, so it gives no text.

The fact does not read the whole video. It finds each line through the
index of a Matroska or MP4 file, so a film costs one or two thousand
small reads, about 1 MB in all. The time is the time the disk under the
volume takes to seek: seconds on a disk that has nothing else to do, and
up to a minute on one that is busy. The fact has at most four reads in
flight, so that a person who watches a film from the same disk is not
held up.

Each result is an attempt in `.liken/dialogue.yaml`, with an entry for
each text and its count of lines. A video whose index does not locate its
subtitle track, which some older files do not, is a miss with that
reason. The fact does not read such a file from end to end. A track with a
few damaged lines gives the rest of its text.

The entry also counts the lines that name a holiday or a season, and in
how many tenths of the video they are. The themes of a film or an episode
take points from that count, so a film that speaks of Christmas from its
start to its end is a Christmas film even where nothing else says so.

**The fact is on by default.** Turn it off where two clusters read one
volume and only one of them writes to it:

    spec:
      dialogue:
        enabled: false

The cluster then writes no text and no `dialogue.yaml`, and its
`status.gaps` has no `dialogue` count. Its walks still put the texts that
the other cluster wrote in its own catalog, so its screens can search
them. The `probe` and `arrival` phases have no such field and still write
their records.

Two clusters that both write to one volume can look for different
languages. Each one keeps the texts of the other. When a cluster looks
for a language that `dialogue.yaml` has no answer for, its next walk opens
the gap of each video.

**A read that does not end.** The fact writes an `error` attempt with the
reason `the last read of this video did not finish` before it opens a
video or a subtitle file beside it, and replaces it with the result. If the container stops in the
middle, that video waits a day and the next run goes on with the others.
A folder that does not take that attempt has its video left unread, and on
a read-only volume the phase ends at the first one. One video has five
minutes. A language that is finished by then keeps its text, the rest is
tried again the next day, and a second try that is too slow is a miss.

A subtitle file that does not open makes the attempt `partial`. The other
texts of the video stay, and the file is tried again the next day. Where
another file takes the path of a video during its read, the fact keeps
nothing of the read, and the next walk opens the gap for the new file.

A video that is a symbolic link is read like any other, and its text goes
in the folder of the link. The fact writes and reads no text through a
symbolic link in `.liken/`.

**A backlog drains over several `Job`s.** The phase starts no new video 15
minutes into a run, and the next `Job` starts as soon as the last one
ends, for as long as the gap holds a video. The newest arrival is first,
and the phase reads its gap again every 30 seconds, so a film that
arrives during the backlog is read before the rest of it. A webhook's
`Job` reads only the folders the webhook named. While a backlog drains,
`status.gaps.dialogue` and the metric `library_fact_gap{fact="dialogue"}`
fall from one `Job` to the next, `kubectl get jobs` shows one `gaps`
`Job` after another, and the phase logs one line for each read of its
gap:

    read the dialogue of 6 videos and found text for 5

A new file at a video's path, a subtitle file that arrives, changes, or
leaves, and an extracted file that is gone each open the gap for that
video at the next walk. The gap also opens when a new release of the
operator knows more words for a theme, and the fact then reads the text
files again and not the videos. A change that a person makes to an extracted file
stays until the video is replaced or the fact is refreshed. The extracted
files take about 80 KB per video.

The [catalog](https://liken.sh/library/docs/guides/catalog/) holds no text. Its `dialogue` table
has one row per video and language, with the path of the text file, where
the text came from (`sidecar` or `track`), and the file's modified time.

### Trailer files

The `trailerfile` fact pulls one video file per title. It is off unless
`spec.trailers.enabled` is `true`, and it pulls nothing until the
`trailer` fact has recorded links.

The file lands at `<title>/trailers/<name>.mp4`. The name is the
trailer's own name with every character a file name cannot hold taken
out, and its length is capped.

The fact takes the highest-scored trailer whose site the operator can
fetch from. Today those sites are the Internet Archive and PeerTube,
never YouTube. From that trailer's files it takes the tallest file that
is no taller than the title's own feature, or the shortest above it
where none fits.

The fact never pulls for a title that already holds a trailer file
anywhere under its folder. A trailer a person placed by hand stays, and
the fact records nothing.

Every pull is remuxed to MP4 and checked with `ffprobe` before it
lands. The check requires a video stream and a length between 10
seconds and 8 minutes, so a TV spot passes and a whole film does not.
A file that fails the check never reaches a name the walk reads, and
the attempt records the error.

**A trailer is tens of megabytes per title, so a library of any size
adds gigabytes to the volume the first time this fact runs.**

The `trailer-files` phase of the `Library`'s `Job` runs the fact, and
two titles pull at once inside it. The phase starts no new title
fifteen minutes into a run, and the next `Job` goes on with the rest.

A time under `trailerfile` in `spec.retry` or `spec.refresh` makes the
fact ask again, as [When a fact asks again](#when-a-fact-asks-again)
describes. Both ask again only for a title that holds no trailer file,
so neither one pulls a second trailer for a title.

### IMDb ratings and credits from the datasets

IMDb publishes its datasets as gzipped files at `datasets.imdbws.com`
for personal and non-commercial use. No `liken` image carries them, so
each cluster downloads them from IMDb. IMDb's terms require this credit
where the data is shown:

> Information courtesy of IMDb (https://www.imdb.com). Used with
> permission.

The `nfo` container reads its whole `rating.imdb` gap first. Then it
reads `title.ratings` once, from start to end, and keeps only the rows
of the titles in the gap, so one read serves one title or ten thousand.
The read starts when the container starts, and the other facts run
while it works. A run with no `rating.imdb` gap sends no request.

A movie or a series is found by the IMDb id in its `.nfo` file. An
episode is found by its own IMDb id where its `.nfo` file names one.
Otherwise the container reads `title.episode` once and finds the
episode by its season and episode numbers under the series' IMDb id. It
records the id it found in `.liken/rating.imdb.yaml`, so a later run
does not read `title.episode` again for that episode. A file that holds
two episodes gets no rating, because its ledger entry names one episode.

The credits read two files in sequence. The container reads
`title.principals` once and keeps the rows of the titles in its
`credits` gap, then reads `name.basics` once for the names of the
people those rows name. It does not read `name.basics` when every one
of those people already has an entry in `.contributors/`, because the
entry holds the name. Decompressing and reading the two files took
about 32 seconds on a cloud host in September 2026, however many titles
they fill, and the downloads add to that on the first run of a node. `actor`, `actress`, and `self`
rows are the cast, in IMDb's order, with the characters as the role.
`director` and `writer` rows are the crew. The other categories, such
as `producer` and `composer`, have no part in the credits and are not
written, and neither are `archive_footage` and `archive_sound`. The
credits are not asked for again on a timer. Set `credits` in
`spec.refresh` to ask again.

The rating is written into the `.nfo` file as OMDb writes it: the
`imdb` rating, out of 10, with the vote count. The container writes the
file only when the rating at one decimal changed. A change in the vote
count alone writes nothing, so a library's `.nfo` files do not all
change every month. The attempt records the `Last-Modified` time of the
`title.ratings` copy it read.

A rating from the datasets is asked for again after 30 days, but only
when IMDb has published a newer `title.ratings` than the one the
attempt read. A rating OMDb wrote counts as older, so a library that
moves from `omdb` to `imdb` moves each title within 30 days. A rating
that another tool, such as Radarr or Jellyfin, wrote into the `.nfo`
file has no attempt. The next `nfo` container that reads the datasets
reads that rating once and records an attempt, and it writes the file
only when the rating at one decimal differs. The gap count in the
status does not include these ratings, so they start no `Job` of their
own. While the
provider's `Stale` condition is `True`, IMDb has published no newer
file, and the operator starts no `Job` that fills gaps for these ratings
alone.

With a per-node `StorageClass` in the cluster, the operator keeps the
files on the claim `<provider>-datasets`, which the `nfo` container
mounts. Each node's copy fills the first time a run on that node needs
a file. Every later run asks IMDb with the copy's `ETag`, gets `304 Not
Modified` while the file is unchanged, and reads the copy from disk. A
new version replaces the copy only after the whole file arrived and its
gzip checksum is correct. Two runs on one node download a file once:
the second waits for the first and reads its copy. When the claim is
full or cannot be written, the container reads the file from IMDb and
logs the filesystem's error. With no per-node class, every run reads
the files from IMDb.

    kubectl -n media get metadataprovider imdb -o jsonpath='{.status.imdb.datasets}'
    kubectl -n media logs job/<job> -c nfo | grep -E 'title.ratings|title.principals'

### Alternate titles from the datasets

The `alternate-titles` fact lets the media browser's search find a
movie or a series by a title other than its own: its original title,
or the title it was released under in another English-speaking market.
A search for `die hard 4` finds "Live Free or Die Hard" through its UK
title, `Die Hard 4.0`. Only the `imdb` block serves the fact, and only
for a title whose `.nfo` file holds an IMDb id.

The `nfo` container reads `title.akas` once for its whole gap, as the
rating and the credits read their files, and keeps only the rows of the
titles in the gap. The file is the largest but one that the operator
reads, about 520 MB gzipped and 60 million rows in November 2026, and
the container holds only the rows it keeps. Of each title's rows it
keeps five at most:

1. The original title.
2. Then, in IMDb's order, each title that IMDb marks as English, and
   each US or UK title that IMDb marks with no language.

A title that has the same letters and digits as the title in the
`.nfo` file, or as a title kept before it, is left out, so `WINTER
HARBOUR!` adds nothing to `Winter Harbour`.

The fact writes the titles to the title's `.liken/alternate-titles.yaml`,
beside its attempts, and writes nothing into the `.nfo` file, because
Kodi and Jellyfin have no element for them. The scan reads the file into
the `alternateTitles` field of the title's body, and the browser's
search reads them from there:

    titles:
      - title: Port d'hiver
        original: true
      - title: Harbour of Winter
        region: GB
    attempts:
      - path: .
        at: 2026-11-09T04:12:00Z
        result: found
        provider: imdb
        datasetModified: 2026-11-09T00:44:12Z

A title that `title.akas` holds is found, even when none of its rows
passed the rules, and the fact does not ask again on a timer. Set
`alternate-titles` in `spec.refresh` to read the file again. A title the
file does not hold is a miss, and the fact asks again after thirty days.

### Keywords and themes

The `keywords` fact writes what a movie or a series is about as `<tag>`
elements in its `.nfo` file. Kodi and Jellyfin show tags on a title's
page and filter by them. The fact asks every source of the `Library`
that serves it and writes the union:

* `tmdb` gives the keywords that TMDb's community wrote for the title,
  such as `heist` or `small town`. A title has none, a few, or dozens.
* `wikidata` gives the classes that Wikidata puts the title in, out of
  22 that the operator asks for, such as `christmas film`,
  `heist film`, and `neo-noir`.
  [Where the tags come from](https://liken.sh/library/docs/guides/seasons-and-subgenres/#where-the-tags-come-from)
  lists them.

Turning Wikidata on takes two edits: declare a `MetadataProvider` with a
`wikidata` block, and add its name to `spec.sources` of each `Library`
that should use it. A `Library` that doesn't name it never asks it. Your
`tmdb` provider already serves the fact, unless its `spec.facts` leaves
`keywords` out. Name both to get the most themes:

    apiVersion: library.liken.sh/v1alpha1
    kind: MetadataProvider
    metadata:
      name: wikidata
      namespace: media
    spec:
      wikidata: {}
    ---
    apiVersion: library.liken.sh/v1alpha1
    kind: Library
    metadata:
      name: movies
      namespace: media
    spec:
      sources: [tmdb, imdb, wikidata]
      # the rest as before

When no source of a `Library` serves the fact, the message of its
`Sources` condition says so, and the condition stays `True`:

    kubectl -n media get library movies -o jsonpath='{.status.conditions[?(@.type=="Sources")].message}'

Other programs and people write tags too, so the fact adds and removes
single tags and leaves the rest of the file as it is. It never removes
a tag that it did not write. `.liken/keywords.yaml` beside the title
names the source of each tag:

    keywords:
      - name: heist
        provider: tmdb
      - name: christmas film
        provider: wikidata
      - name: favorite
        provider: tmdb
        existing: true
      - name: elevator
        provider: tmdb
        removed: true
      - name: small town
        provider: tmdb
        pending: true

`existing` marks a tag that the file held before the fact ran, which
the fact leaves alone from then on. `removed` marks a tag that a person
took out of the file, and the fact does not write it again. `pending`
marks a tag that the fact was about to write or remove when its run
ended, and the next run finishes it.

A media server that saves its own metadata can write the file again and
drop the tags. Jellyfin does so, and it can write TMDb's keywords
itself. So the fact judges the tags of TMDb and the tags that Wikidata
alone gave apart. When the file holds none of the tags it wrote from one
of the two, it concludes that another program wrote the file, and it puts
those tags back the next time it asks. So to remove the only tag that a
source gave a title, take it out of the file and also set `removed: true`
on its entry in the ledger.

The fact asks about a title again after 30 days. A tag that no source
gives any longer then leaves the file. Only a source that answered can
take its tags back. The tags of a source stay when its provider is not
Ready, when you take it out of `spec.sources`, and when the `.nfo` file
has no id for it. If one source fails, the fact
writes what the others gave, records the attempt as `partial`, and asks
again after a day.

The `wikidata` source sends one request to the
[Wikidata Query Service](https://www.wikidata.org/wiki/Wikidata:SPARQL_query_service).
It asks for every member of the 22 classes, and the `nfo` container
finds your titles in the answer. With a per-node `StorageClass` in the
cluster, the operator keeps the answer on the claim
`<provider>-datasets`, 16Mi, and a copy serves every run on its node
for seven days. When the service is down or slow, the container uses
the old copy, however old it is, and logs the failure. With no copy, the
container skips the source, the `Job` still succeeds, and the titles
stay in the gap for a later run. A class that comes back with no member
keeps the members of the copy, and the container logs that too.

The fact leaves an `.nfo` file as it is when the file is empty, or when it
is not well-formed enough to edit, such as one with an element that has
no end tag. It logs the reason, records the attempt as `error`, and reads
the file again after a day. It asks no provider about the title until
the file can take a tag.

    kubectl -n media logs job/<job> -c nfo | grep -E 'Wikidata|keywords'

#### Themes

The walk scores each movie, series, and episode, and writes a row to the
`themes` table for each season and each subgenre that the title belongs
to. The media browser makes its strips from these rows, such as Christmas
in December and Heists on any day. Most of the signs of a season need no
fact and no provider. Most subgenres need the tags, and one with
`maxMinutes` needs the length that the `probe` fact measures, or the running
time in the `.nfo` file. The keywords make the seasons better, because a
Christmas film can have no word about Christmas in its title or its plot.
The walk reads the classes of Wikidata from
`.liken/keywords.yaml` and not from the tags, so a title keeps its themes
when a class's tag leaves the `.nfo` file.

[Seasons and subgenres](https://liken.sh/library/docs/guides/seasons-and-subgenres/) describes
the lists in the `Catalog`, which titles belong to each theme, and how to
put one title in a theme or keep it out.

#### In Black and White

A subgenre with `picture: BlackAndWhite` takes the movies whose pictures
have no color. The `Catalog` must list it: the
[example](https://liken.sh/library/examples/subgenres.yaml) names it In Black and White.

The `color` fact measures the [trickplay](#trickplay) tiles of each movie,
whether the operator or Jellyfin made them. It opens no video and it needs
no GPU. A movie with no tiles is not in the theme. It is measured in the
first `Job` after its tiles arrive.

The fact is on by default. Turn it off where two clusters read one volume
and only one of them writes to it:

    spec:
      color:
        enabled: false

The `Library` then reads no tiles and writes no record, and `status.gaps`
does not count the fact. The walk still reads the records that the other
cluster wrote, so the theme shows on both.

One picture has no color when its color follows from its lightness alone, so
a sepia print or a silent film with a blue tint for the night counts as black
and white. A movie is in the theme when at least four fifths of its pictures
have no color. A short part in color keeps a movie in the theme. A movie in
color that was drained until little is left is not in it, and neither is one
with an object in color in more than a fifth of its pictures. A movie with a
version in black and white beside one in color is in the theme. A documentary
and a movie shorter than an hour are not.

The result is in `.liken/color.yaml` beside the movie:

    colors:
      - path: Quiet Harbor (1931).mkv
        tiles: 1790000000
        measurement: 1
        pictures: 512
        colorless: 507
        at: 2026-12-22T21:04:00Z

`tiles` is when the tiles were made. The walk opens the gap again when a
video has newer tiles. A sheet that does not open is an `error` attempt with
its reason, and the fact tries again after a day. So is a sheet of more than
3200 by 3200 pixels, or a progressive JPEG, because the container's memory
limit does not hold one. Jellyfin and the operator write 10 by 10 pictures to
a sheet, so tiles up to 320 pixels wide fit. A folder that refuses the ledger
has none of its tiles read.

A movie takes one to three seconds and a read of about 4 MB. The phase
starts no new movie 15 minutes into a run, and the next `Job` goes on with
the rest, so the first pass over a large library takes a few `Job`s.

### When a fact asks again

A miss lasts for thirty days and an error for one day, then the fact
asks again. The `marks` fact asks about a new work sooner, as the
section above describes. An attempt made before a title's release date
lasts only until that date. An attempt also stops counting when the walk finds that a new file
replaced the video at its path, or that the file or directory the
attempt wrote is gone. The
[scanning guide](https://liken.sh/library/docs/guides/scanning/#a-file-replaced-at-the-same-path)
describes both. To ask one fact again for every title now, set its
time in `spec.refresh`:

    spec:
      refresh:
        overview: "2026-09-06T00:00:00Z"

Every attempt of that fact before the time no longer counts. A refresh
starts a `Job` that fills gaps, without a walk, as soon as the
`Library` has no other `Job` running, and a refresh set while a `Job`
runs starts another one after it. The fact
rewrites its own files and rows in place, and nothing is deleted.
The `appearances` and `titles` keys work the same way: the reopened
videos are in the gap the worker reads after the `Job` that fills gaps.
The appearances worker takes them in the order of its list, newest
arrival first. For a video whose detections record is on the volume, it runs
only the match and skips the detect pass. The titles worker reads the
end of each video again. The `color` key measures the tiles of every
movie again, which is a read of all of them. The `trailerfile` key
reopens only the titles that hold no trailer file. The `dialogue` key
reads the track of every video again and replaces the extracted files.

To ask a fact again only for the titles it missed, set its time in
`spec.retry` instead. Use it when a fault made a fact record misses and
the fault is now fixed, such as a GPU that could not decode a codec, or
a provider that answered nothing while it was broken. A miss lasts for
thirty days, so without a retry those titles wait out the window. Every
attempt of that fact before the time whose result is not `found` no
longer counts, so the titles the fact missed or failed on are in its gap
again. An attempt that found its answer still counts, so the retry does
not reopen the titles the fact answered, and their files and rows stay
as they are:

    spec:
      retry:
        trickplay: "2026-10-29T00:00:00Z"

A retry starts a `Job` that fills gaps the same way a refresh does, and
nothing is deleted. A miss made after the time counts as usual, so a
title the fact still cannot answer waits for its window again.

`kubectl liken library reenrich movies` writes `spec.refresh` for you and
asks again every fact that a provider serves. Add `--only overview` to
reopen one fact, and `-n` to select the namespace. With no `--only`,
`reenrich` leaves out `trailerfile`, `appearances`, `titles`, `color`, and
`dialogue`, because a refresh of the appearances or the titles
worker decodes every video again, a refresh of the color reads every tile
again, and a refresh of the dialogue opens every video again. Name one of
them with `--only` to refresh it.
`kubectl liken library retry movies --only trickplay` writes
`spec.retry` the same way, and with no `--only` it retries every fact,
those five too, because a retry reopens only what a fact missed or
failed on. Both commands read your kubeconfig, and in bash they
complete the library names and the facts.

The same map takes one key that is not a fact: `scan` asks for a full
walk of the library, and `kubectl liken library rescan movies` writes
it. The [scanning guide](https://liken.sh/library/docs/guides/scanning/) describes what it does.

## 4. The Jellyfin handover

Jellyfin reads the `.nfo` files and the art that this operator writes, under the
same names its own scraper uses. **Turn off Jellyfin's
`SaveLocalMetadata` for a library this operator enriches.** With it
on, two writers change the same `.nfo` files, and the fight check leaves
the file to Jellyfin.

## Reading progress

    kubectl -n media get library movies -o jsonpath='{.status.gaps}'
    kubectl -n media get library movies -o jsonpath='{.status.waiting} {.status.unresolved} {.status.fights}'
    kubectl -n media get library movies -o jsonpath='{.status.conditions[?(@.type=="Sources")]}'

`status.gaps` counts, per fact, the rows still to fill. Between walks,
the operator starts a `Job` that fills gaps with the phases whose counts
are above zero, once a refresh time or a source provider that turned
`Ready` has given them work since the last `Job` started. `probe`,
`dialogue`, and `trailer-files` run in such a `Job` while their counts
are above zero, because each run stops at its time limit. The `trickplay`, `appearances`, and `titles`
counts start no `Job` that fills gaps: each starts its fact's worker when a
`Job` of the `Library` ends.
