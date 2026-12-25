# Working on library-operator

This directory contains `library-operator`, a Go Kubernetes operator
with a media browser and video tools in Rust. `README.md` says what
it is for and describes its kinds.

## How it runs

The operator is a `Deployment`, and a Lease makes sure that only one
replica acts at a time. The operator is the only process of this
component that has a Kubernetes credential. It writes every status
and creates every pod, `Job`, and `Play`. It serves the webhook that
Radarr, Sonarr, and Jellyfin post to, and it starts a scan of the
folder that each post names. The pods and `Job`s run the pod build of
this program, which is the same code built with the tag `pod`.

Each namespace has a Corrosion cluster for the catalog and another
for the progress store, the database of each person's progress in
each title. Each Corrosion agent stores a full SQLite copy of its
database. The catalog pods publish a report of each `Library` on the
bus, and the operator writes the report into the `Library`'s status.

Each `Library` runs one `Job` at a time. The `Job` scans the library
and then enriches it, with one container for each phase, and it
writes the `.nfo` and art files to the media volume. Some facts about
a video need heavy processing, such as its trickplay images. For each
of those tasks, the `Job` publishes a list of videos that still need
processing. The operator starts a worker `Job` for that list. The
worker writes files to the volume, and the next scan reads them into
the catalog. After the walk `Job` hands off, its close container
posts the titles that the walk added or replaced to the addresses in
the `Library`'s `spec.webhooks` (plan 99).

For each `Player` that hands its idle screen to this operator, a
screen pod runs the media browser from `media-browser/`, beside one
Corrosion agent for each cluster. The browser reads its own copy of
the catalog and reads presses from `media-operator`'s bus. When a
person picks a title, the browser publishes it, and the operator
creates the `Play`.

## Design

The files on the media volume are the source of truth. The catalog is
an index built from them, so if the catalog is lost, a rescan
rebuilds it. Each phase of a `Job` and each worker writes to the
volume, not to the catalog. The pods and `Job`s have no Kubernetes
credential. So each fact that they report goes over the bus, and the
operator writes it to the API server.

A log line identifies a title only by its catalog id. It never
contains a title, a person from the credits, a path, or the size of a
library. A media library's titles are private, and people copy log
lines into the issues of a public repository.

`library-operator` reads `media-operator`'s resources, uses its bus,
and follows its protocol for handing over the idle screen.
`media-operator` reads no data from `library-operator`. If this
component needs a change in `media-operator`, describe the change in
a plan here and name the component that implements it.

## Finding things

- `logcontent_test.go` checks the log line rule against the lines that
  the `Job`s and the operator write.
- `corrosion/schema/` and `corrosion/progress-schema/` contain the
  schemas that every agent loads, and the Corrosion image includes
  them.
- `storecopy.go` is the interface between the rows of a store and the
  program that keeps its copies. `corrosionagent.go` implements it over
  the HTTP API of the Corrosion agent, and `storefile.go` in the SQLite
  file that `sqlite-operator` keeps on the machine. A writer gives each
  statement one text for all rows, because a statement is slow only the
  first time (`filewriter.go`).
  A reader of a number takes it through `cells.go`, because its Go type
  depends on the implementation.
  A program that needs a write on another machine before it goes on
  waits with `untilDurable` in `durablewrite.go`. Its transaction must be
  safe to repeat, and the repeat also writes rows with equal contents.
- `databasetrial.go` and `databasetrialpods.go` are the trial of the
  catalog in a `Database` ([plan 122](plans/122-the-stores-move-to-sqlite-operator.md)).
  An annotation on the `Catalog` starts it. The operator builds each pod
  first and moves it onto the `Database` afterwards, so no builder may
  know of a trial. `databasetrialmedia.go` keeps the Jobs of a trial
  from writing to the media. `containercatalog.go` is how a container finds out
  which catalog it has, `jobcopy.go` how the containers of a Job know
  that they all write into one copy, `reportercopy.go` how a report
  waits for the rows of a finished run, `reporterpace.go` when the
  reporter builds one, and `pacedcopy.go` how a walk leaves room for
  other writers. SQLite runs inside each of these programs, so
  `databasetrialmemory.go` gives their containers more memory, and
  `maxReaders` in `storefile.go` bounds the connections of each. A read
  must not start another read while it takes its rows.
- `progresscompare.go` is the command `progress-compare`, which reads
  copies of the progress store and says whether they are equal.
  `progressrepair.go` prints what one copy of Corrosion lacks.
  `progresscopies.go` reads each kind of copy, and `progressshape.go`
  lists the columns, so add a new column of the progress store there
  too. The files in `testdata/progress-copies/` come from the cr-sqlite
  extension itself, so do not write them by hand.
- `cli/facts.go` has a copy of the operator's `factVocabulary`, so
  when you add a fact to the operator, add it there too.
- The browser and `media-operator`'s command sidecar read the cases of
  the subtitle rule from `media-operator/testdata/subtitle-rule.json`.
  The browser selects tracks in `tracks/`. The browser and
  `media-operator`'s display both get their track roles, language
  names, and format labels from `media-screen`.
