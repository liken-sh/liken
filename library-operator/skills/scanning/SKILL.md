---
name: scanning
description: "How a scan walks a library's root into the catalog: what it reads, when it runs, how mark and sweep removes what is gone, and what deleting a Library does. Use when titles are missing from the wall, when a scan seems stuck, or before deleting a Library."
---

This skill is the guide at https://liken.sh/library/docs/guides/scanning/, emitted for agents. Before the first command that reaches a cluster, run `kubectl config current-context` and confirm that it names the cluster the person means. A `liken` command that takes a deployment directory reaches that directory's cluster, whatever the context is.

# Scanning

A scan walks a library's root and writes what it finds into the
namespace's catalog. This guide describes what the walk reads, when
it runs, how it removes what is gone, and what happens when a
`Library` is deleted.

## What a scan reads

The scanner reads the layout Kodi and Jellyfin read, so a volume those
players already organize needs no change.

A `Library`'s root holds title folders and grouping folders. It never
holds a title of its own. The walk reads titles only in the folders
below the root, so it catalogs no video file that sits directly in the
root, and none in a `trailers` or other extras folder at the root. Put
each film in a folder of its own.

### Movies

One folder per title. A folder is a title folder when it holds
`movie.nfo` or a video file. Any other folder is a grouping folder,
and the walk descends through it, up to eight levels deep:

    movies-pvc/
      Action/
        Example Movie (2019)/
          Example Movie (2019).mkv
          movie.nfo
          folder.jpg
          fanart.jpg
          Example Movie (2019).trickplay/
          Extras/
            Making Of.mkv
          Trailers/
            Example Movie (2019)-trailer.mkv

A readable `movie.nfo` with a title names the movie. Without one, the
folder name is parsed as `Title (Year)` or `Title [Year]`, or cut at
the first release token such as `bluray` or `x264`. A folder with no
`.nfo` file and no year is counted in `status.unidentified` and cataloged
under its folder name.

### Series

One folder per series, directly under the root. Episodes are the files
in the series folder and in its season folders, one level down:

    series-pvc/
      Example Series/
        tvshow.nfo
        folder.jpg
        Season 02/
          season02-poster.jpg
          Example Series - S02E05.mkv
          Example Series - S02E05.nfo
          Example Series - S02E05-thumb.jpg
          Example Series - S02E05.en.srt
        Specials/
          Example Series - S00E01.mkv

`Season NN` is season N, and `Specials` is season 0. An episode's
number comes from a marker in its file name, `s02e05` or `2x05`, and a
range such as `s04e10-e11` names two episodes in one file. Nothing on
the volume marks where the second episode begins, so the episodes
split the file evenly: in a file of 2,640 seconds that holds two
episodes, the second episode starts at 1,320 seconds. Each episode's
runtime is its share of the file's duration, and Play on a later
episode starts the file at that episode's share. When no probe and no
`.nfo` `<fileinfo>` gives the file a duration, each episode keeps the
runtime of its `.nfo` block, and every episode plays from the start of
the file. A file whose episodes are not the same length marks an
episode watched early or late. The season comes from the folder first,
then from the marker. The `.nfo` beside a file of two episodes can hold one
`<episodedetails>` block or one for each episode, in any order. Each
block gives its title and plot to the episode that its `<episode>`
number names, and an episode with no block shows as `S04E11`.

### Extras and file kinds

A folder named `extras`, `featurettes`, `trailers`, `behind the
scenes`, `deleted scenes`, `interviews`, `scenes`, `shorts`, `clips`,
or `other` beside a feature or a season is read one level deep. Videos
under `trailers` are trailers, and the rest are extras.

A folder with one of those names that holds video files is an extras
folder wherever it is, at the library root or inside a grouping folder.
The scanner reads no title from it, and nothing under it is cataloged.
A folder with one of those names that holds only folders is a grouping
folder. So a genre folder named `Shorts` is read, and the titles under
it are cataloged. A title whose own name is one of those words has its
year in its folder name, `Trailers (2016)`, which is not the bare
word.

Every file gets a row. The scanner classifies each one as `video`,
`audio`, `subtitle`, `image`, `metadata`, `trickplay`, or `other`
from its name, its folder, and one `stat`. It opens no file to
classify it. A subtitle's language is the tag in its name, and `hi`
after a language tag marks it hearing-impaired. Dot-named entries,
`Thumbs.db`, `desktop.ini`, and the trash and service directories of
common NAS systems are skipped. A `.trickplay` directory with no video
of its name in its folder gets no row, because it serves no video.

### .nfo files and art

The scanner reads `movie.nfo`, `tvshow.nfo`, and the `.nfo` beside
each episode, leniently, because Jellyfin writes bare ampersands in
URLs. It reads the title, the year, the plot, the genres, the people,
the ratings, and the provider ids in `uniqueid` elements, with
`imdbid`, `tmdbid`, and `tvdbid` as fallbacks. In a season folder, it
reads the `<showid>` elements of `season.nfo`, which name the show a
provider keeps the season under. The
[enrichment guide](https://liken.sh/library/docs/guides/enrichment/#a-season-that-is-another-show)
explains them. The scanner writes the
genres to the catalog in the spelling the enricher uses, so a `.nfo`
file that holds `Sci-Fi` shows `Science Fiction` in the browser. The
file itself does not change, whether another program or an earlier
enricher wrote it.

Art uses Kodi's names: `poster.jpg`, `fanart.jpg`, `clearlogo.png`,
`clearart.png`, `banner.jpg`, `landscape.jpg`, and `disc.png` in the
title folder, `season02-poster.jpg` beside `tvshow.nfo`, and
`<episode>-thumb.jpg` beside the episode. The scanner also accepts
`folder.jpg` and name-prefixed forms such as `<title>-poster.jpg`.

### The `.liken/` directory

In each title folder, a dot-named directory holds the data that the `.nfo` file has
no element for: one YAML file per fact, named for the fact. `identity.yaml`
holds the provider ids, or the candidates left for a person to choose
from. `arrival.yaml` holds when each video file was first seen.
`probe.yaml` holds what the probe read of each file, its size included:
a video's streams and chapters with the event count of each subtitle
stream, the measurement of each image subtitle stream, and the active
area of each video stream, and the count of timed cues and the
stretches with no dialogue in a text subtitle file. `dialogue.yaml`
names the text of each video, and `dialogue/` holds the ones extracted
from a video. The enrichment
guide describes the
[image subtitle measurement](https://liken.sh/library/docs/guides/enrichment/#image-subtitle-measurements)
and the [active area](https://liken.sh/library/docs/guides/enrichment/#active-areas).
Every other `<fact>.yaml` holds what that fact wrote, which provider
answered, and its attempts, and a rating's file also holds the score.
One file per writer lets the phases of a `Job` run at
once on a network mount with no locks. The scan reads these files and
never writes them.

Every writer writes its file under a partial name beside the final name
and renames it into place, so a reader never reads half a file. The
operator's partial names carry `.liken-tmp-`, and those of the
appearances tool and the titles tool carry `.partial-<host>-<number>`, in
`.liken/`, `.liken/appearances/`, `.liken/titles/`, and
`.liken/dialogue/`.
A writer that is stopped before the rename leaves its partial file
behind. The walk lists each `.liken/` directory, and the
`.liken/appearances/`, `.liken/titles/`, and `.liken/dialogue/`
directories where they exist, and names each partial
file that no writer has changed for 24 hours. The scan mounts the volume
read-only, so it hands those names to the `Job`'s close container, which
removes each file and logs one line for it. The longest writer, the
appearances tool's detect pass, stops after 6 hours and changes its file as
it writes, so the walk never names a file that a live writer holds.

### The outputs of a video that left

A download manager that takes a better release writes the new video
under a new name and deletes the old one. The operator removes what it
derived from the old video: its `.trickplay` directory, whoever wrote
it, its records in `.liken/appearances/` and `.liken/titles/`, and its
text in `.liken/dialogue/`. Each one is a cache that another read of a
video makes again. The operator leaves the
files that other programs are responsible for, such as an episode's
`-thumb.jpg` and the `.nfo` file of a video.

An output goes when all of these hold:

- Its video is not in the folder, under its own name or with
  `.backup~` or `.partial~`, the names a download manager gives a
  file it moves.
- No video in the folder has the same name with another extension or
  in another case, because such a video shares the `.trickplay`
  directory. A video here is a file with an extension from Jellyfin's
  list: `.001`, `.3g2`, `.3gp`, `.amv`, `.asf`, `.asx`, `.avi`, `.bin`,
  `.bivx`, `.divx`, `.dv`, `.dvr-ms`, `.f4v`, `.fli`, `.flv`, `.ifo`,
  `.img`, `.iso`, `.m2t`, `.m2ts`, `.m2v`, `.m4v`, `.mkv`, `.mk3d`,
  `.mov`, `.mp4`, `.mpe`, `.mpeg`, `.mpg`, `.mts`, `.mxf`, `.nrg`,
  `.nsv`, `.nuv`, `.ogm`, `.ogv`, `.pva`, `.qt`, `.rec`, `.rm`,
  `.rmvb`, `.strm`, `.svq3`, `.tp`, `.ts`, `.ty`, `.viv`, `.vob`,
  `.vp3`, `.webm`, `.wmv`, `.wtv`, or `.xvid`. The list is wider than
  the formats the scanner catalogs, so a video in any format Jellyfin
  plays keeps its tiles. Another file of the same name, such as an
  `.nfo` file, does not.
- The title still has a video, in its folder or in an extras or
  season folder. A folder that is still arriving, and a share that
  hides its videos, keep every output.

Only a full walk of a `Job` finds these outputs, and only when it
reads the whole volume and its rows are durable. A webhook rescan removes
nothing. The scan hands the
outputs to the close container, which checks each one again, removes
it, and logs one line of counts:

    removed 2 outputs of gone videos and 1 stale temporaries, kept 0, and could not remove 0

The same line counts the temporaries that a stopped writer left beside
the media, such as a trickplay staging named
`.<video>.trickplay.liken-tmp-<writer>-<number>`. The walk names each name with
`.liken-tmp-` in a title, season, extras, or `trailers/` folder, and
the close container removes it once nothing in it has changed for 48
hours. A staging that holds the earlier tiles of a replaced file stays
while its tile directory is missing and its video is still there,
because it is then the only copy of that video's tiles. A volume that refuses a remove adds to the last count
and does not fail the `Job`.

The library root holds no title, so no fact of a title writes a
`.liken/` directory there. The close container of every `Library`
`Job` removes every file of a `.liken/` directory at the root except
`.liken/titles/`, which holds the `Library`'s titles model. The
[enrichment guide](https://liken.sh/library/docs/guides/enrichment/#the-model) describes the model.

### `.contributors/`

At the library root, one directory per credited person, sharded by
the first two characters of the person's slug. Each holds
`contributor.yaml` with the name and the provider ids, and, once the
contributors phase fills them, `biography.txt` and `headshot.jpg`. The walk
reads this directory after the titles. It is the one dot-named
directory the walk enters. An entry whose `contributor.yaml` holds
only `mergedInto` is one that a merge of two entries removed. The walk
records the merge and no person for it. The
[enrichment guide](https://liken.sh/library/docs/guides/enrichment/#people) describes the
merge.

### A file replaced at the same path

A download manager that upgrades a title imports the new file under
the old name, and it often gives the new file the old modified time.
So the walk compares each video's size with the size in its
`probe.yaml` record. A file of another size is a new file:

- The walk stops counting the `probe`, `trickplay`, `episode-thumb`,
  `marks`, `appearances`, `titles`, and `dialogue` attempts at that path, and it drops the file's marks from the
  catalog. The file's length and codecs are empty until the probe reads
  the new file.
- The tile directory and the thumbnail beside the file were made from
  the earlier file, so the walk no longer counts them as this file's.
  The trickplay worker and the `art` phase make them again and replace
  the old ones. A tile directory or a thumbnail made after the new file
  arrived, by Jellyfin or by any other writer, is this file's, and both
  keep it.
- A movie's color was measured from the earlier tiles, so it counts for
  nothing until the `color` phase has measured the new ones.
- The text extracted from the earlier file is no longer the video's. The
  `dialogue` phase replaces it, or removes it where the new file has no
  text.
- `arrival.yaml` keeps the path's first arrival, so an upgrade does not
  put an old title back on the recently added rail.

The `trickplay`, `marks`, and `appearances` gaps open once the probe
has measured the new file, because the three facts need its length. A new modified time on a
file of the same size opens only the probe.

A found attempt also needs its output. When the walk finds no tile
directory beside a video whose `trickplay` attempt found one, or no
thumbnail beside an episode, poster, season art, trailer file, headshot,
biography, or extracted dialogue that its fact recorded, that fact's gap opens. So a person
who deletes an output gets it back on the next walk or webhook rescan.
The walk also counts as missing the tiles of an HDR video that an
earlier release made without
[tone mapping](https://liken.sh/library/docs/guides/enrichment/#tiles-of-an-hdr-video). The
video keeps those tiles until the trickplay worker replaces them.

The same is true of a title's `.nfo` file when it is gone, or when it
holds nothing the `.nfo` facts write: no overview, tagline,
certification, rating, or cast. Radarr deletes `movie.nfo` when it upgrades a movie's
file, for example. The gaps of the overview, the tagline, the
certification, and the ratings open again, and so does the `identity` gap if the title has no
provider id left. A file that lost only some of these keeps its attempts,
because a program that drops the same element each time it saves the file
would otherwise make the facts ask again on every walk. A lost rating
comes from the score in its `.liken/` record, as
[The write rule](https://liken.sh/library/docs/guides/enrichment/#the-write-rule) describes, and
so does a lost [tagline](https://liken.sh/library/docs/guides/enrichment/#taglines).

An upgrade can also import the new file under a new name and delete the
old one, and a person can delete a video. The folder's ledgers then
still hold the entries of the file that is gone. The walk counts none
of the `probe`, `arrival`, `trickplay`, `episode-thumb`, `marks`,
`appearances`, `titles`, and `dialogue` attempts at a path that holds no file, and
the sweep removes their rows from the catalog. The walk does not write
to the volume, so the entries stay in the ledger files until one of
those facts next writes a ledger of that folder. That write lists the
folder and drops the entries of each file that is not there.

The walk logs each replaced file with both sizes, and one count of what
it opened and what it left out. The missing outputs are also counted for
each fact:

    replaced file path:6f1c2a90d3b4: 3345988372 bytes in the probe record, 3362396196 on the volume
    reopened the facts of 16 replaced files, 32 missing outputs (12 poster, 20 trickplay), and 0 art files of another show, and left out 5 attempts of files that are gone

## When a scan runs

Every scan runs in a `Job` the operator creates for the `Library`, and
only one `Job` of a `Library` runs at a time. The operator starts a
walk `Job` when one of these asks for it and no other `Job` of the
`Library` is unfinished:

* `spec.scan.schedule`, a cron expression in the form a `CronJob`
  takes, once an hour by default. It is in UTC unless it starts with a
  `CRON_TZ=` prefix. A walk is due when a time in the
  schedule has passed since the last full walk started. A `Library`
  that has never been walked is due at once.
* A request in `spec.refresh.scan`. `kubectl liken library rescan
  movies` writes the current time there. A walk that starts at or
  after the time answers the request, so asking again is a matter of
  setting a later time. It is the same map the
  [enrichment guide](https://liken.sh/library/docs/guides/enrichment/) uses for facts.
* A [webhook](https://liken.sh/library/docs/guides/webhooks/). The walk reads only the folders
  the webhooks named, and a webhook that named no folder asks for a
  full walk.

A walk that is due while another `Job` of the `Library` runs waits for
that `Job` to finish, and the folders webhooks name in the meantime
wait with it. The next `Job` walks all of them.

    kubectl -n media get jobs -l library.liken.sh/library=movies,library.liken.sh/worker=walk

A walk `Job` is named `<library>-walk-<suffix>`. It runs the `scan`
container beside every phase the `Library`'s sources serve: the probe,
the arrival fact, identity, the `.nfo` facts, the art, the trailers,
the marks, the color of the movies, the people, and the trailer files. All of them start
together, and each phase works on a title as soon as the walk and the
phases before it have written that title's rows. Trickplay, the
appearances, and the end titles each run in a worker `Job` of their
own after the walk
`Job` ends. The
[enrichment guide](https://liken.sh/library/docs/guides/enrichment/#3-what-the-phases-do)
describes the phases. The `scan` container runs a person's own image
when the kind's settings block names one, and it always mounts the
library volume read-only.

The operator starts `/library-operator-programs scan` in that image, so
the scanner needs a program at that path, and it gets its settings from
the environment of the container. Release `2027.01.02-002` and the
releases before it started `/library-operator-pod scan`, so an image that
was built for them needs the new path. The project's own image for the
scan is `ghcr.io/liken-sh/library-operator-programs:<tag>`, with the
operator's tag. In an image without the program, the `scan` container
doesn't start, and the phases wait for it until the
[deadline of the `Job`](#a-job-that-does-not-start-or-that-fails). Then
`Ready` is `False` with the reason `JobFailed`, and its message names the
deadline and not the image. `kubectl describe pod` names the missing
program while the pod is there.

The walk writes a `runs` row under the `scan` worker when it starts,
and again when it finishes. A walk of folders writes its row under the
`rescan` worker, so the full walk's counts stay beside it. The `Job`'s
`close` container writes the `enrich` row after the last phase and
waits until it is durable. So a `Job` that completed is a `Job` whose
rows are on the disks of
[as many durable nodes as the `Catalog` asks for](https://liken.sh/library/docs/guides/catalog/#copies).

The workers of trickplay, the appearances, and the end titles do not use
the catalog, so they run beside these `Job`s, and the rule of one `Job` at
a time leaves them out.

## A Job that does not start or that fails

Only one `Job` of a `Library` runs at a time, so a `Job` whose pod
cannot start holds back every walk and every phase of that `Library`.
The `Library`'s status names such a `Job`. When the pod of a `Job`
stays `Pending` for five minutes, the phase is `Blocked`, and the
`Ready` condition is `False` with the reason `JobNotStarted`:

    $ kubectl -n media get libraries
    NAME         KIND         TITLES   ITEMS   FILES   WAITING   SOURCES   STATUS    READY   AGE
    franchises   franchises   12       12      0       0                   Blocked   False   19d

    $ kubectl -n media get library franchises -o jsonpath='{.status.conditions[?(@.type=="Ready")].message}{"\n"}'
    the pod franchises-walk-dlov5hvq2ryn-gklk6 of the Job franchises-walk-dlov5hvq2ryn has not started: GitVolumeRefused: readOnly: a claim on this driver has to be mounted read-only; set readOnly: true on the pod's persistentVolumeClaim volume

The text after the `Job`'s name is from Kubernetes. When no node can
take the pod, it is the scheduler's reason, `Unschedulable`, and its
sentence. When a node took the pod, it is the newest `Warning` event
about the pod, for example a volume that a CSI driver refused or an
image that the kubelet cannot pull. `kubectl describe pod` shows every
event of the pod.

Repair what the message names. A `Job` keeps the pod spec it was
created with, so when the repair is in the `Library` or in the
operator, delete the `Job`. The next pass then creates the `Job` that
is due from the `Library` as it is now:

    kubectl -n media delete job franchises-walk-dlov5hvq2ryn

A trickplay worker holds back no other `Job`, so the `Ready` condition
names neither a worker whose pod has not started nor a worker that
failed. Read its pods by its worker label:

    kubectl -n media get pods -l library.liken.sh/library=movies,library.liken.sh/worker=trickplay

Every `Job` of a `Library` that uses the catalog has a deadline of
two hours in `activeDeadlineSeconds`, and the time its pod stays
`Pending` counts. The longest healthy `Job` is shorter: its copy of the
catalog catches up within 30 minutes, the probe, the color, the dialogue, and the
trailer files start no title after 15 minutes, one trailer file takes at
most 20 minutes, and its rows are durable within 30 minutes. At the
deadline, Kubernetes fails the `Job` with the
reason `DeadlineExceeded`, so a `Job` whose pod never starts holds back
the next `Job` of the `Library` for at most two hours.

A `Job` also fails when three of its pods fail, with the reason
`BackoffLimitExceeded`. After a `Job` fails, the phase is `Failed`,
and `Ready` is `False` with the reason `JobFailed`, until a later `Job`
of the `Library` succeeds. The message names the `Job` and the reason.
The operator starts the next `Job` at once after the first failure.
After each failure that follows, it waits 10 seconds, and it doubles
the wait up to 5 minutes. A `Job` that succeeds resets the wait. A
failed `Job` stays for an hour, so its logs can be read:

    kubectl -n media logs job/franchises-walk-dlov5hvq2ryn --all-containers

## Mark and sweep

Each full walk has an epoch. The walk marks every id, path, and link
it reads with that epoch. A prune pass then deletes every row of this
library the epoch did not mark, in batches of five hundred.

The phases of the `Job` run beside the walk, so a phase can write rows
for a title that the walk already read. A phase marks each row it writes,
so the prune keeps those rows too. No time on a file or in a ledger
decides what the prune keeps, so a file dated in the future leaves the
catalog with the title.

Two guards keep a bad walk from emptying a library. A walk that could
not read every directory, or that found less than half of what the
catalog holds, is incomplete. It writes what it read and prunes
nothing, and the log reports it:

    incomplete walk: could not read the whole volume, keeping the last counts

A prune whose epoch marked nothing at all is refused as an error.
`status.removedLastSweep` reports what the last sweep removed, so a
mass delete is visible without a shell.

The walk itself runs eight workers over a shared pool of directories.
That keeps a network volume busy without a burst large enough to slow
a player.

## Deleting a Library

A `Library` has a finalizer, and deleting it starts a departure that
removes its rows from the namespace's catalog. The operator starts no
new `Job` for a deleting `Library`, and it waits for any `Job` of the
`Library` to finish. Then it runs a cleanup `Job` named
`<library>-cleanup`, which deletes the rows in batches and ends when the
deletes are durable, so the catalog keeps no row of the departed
`Library`. The finalizer clears when the
cleanup `Job` succeeds. Before it clears, the operator drops the
library's retained messages from the bus: its status, its
availability, its refresh, and the results of its titles fit and of
its placing. So a `Library` that is created again with the same name
reads none of them. While the operator has no connection to the broker,
the `Library` keeps its finalizer, and the operator releases it on the
pass after the connection returns.

While this runs, the phase is `Departing`, and the `Departing`
condition names the step: `ScanRunning` while a walk `Job` runs,
`EnrichRunning` while another `Job` of the `Library` runs, `Sweeping`
while the cleanup `Job` runs, or `Blocked` when the cleanup `Job`
keeps failing or the namespace holds two `Catalogs`. There is no timeout. The operator
reports the blocker for as long as the object is deleting.

A namespace with no `Catalog` releases at once, because nothing there
holds the rows.

## Reading progress

    kubectl -n media get library movies -o jsonpath='{.status.phase} titles={.status.titles} unidentified={.status.unidentified} waiting={.status.waiting} gaps={.status.gaps}{"\n"}'
    kubectl -n media logs -l library.liken.sh/library=movies,library.liken.sh/worker=walk -c scan --tail=100

A finished walk logs its counts:

    walk complete: 128 titles from 131 folders, 3 unidentified, 0 removed, in 41s

`status.unidentified` counts the folders cataloged by name.
`status.waiting` counts the titles a provider returned candidates for,
and the identity phase does not retry those until a person names the
right `uniqueid` in the `.nfo`. `status.gaps` counts, per fact, the
rows the phases still have to fill, including the facts of a replaced
file and the outputs that are gone.
