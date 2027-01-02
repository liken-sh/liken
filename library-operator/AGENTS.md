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
folder that each post names. The pods and `Job`s run
`library-operator-programs`, a Rust program with a mode for each
(`programs/`), except for the workers of the heavy facts and the screens,
which are Rust programs of their own.

Each `Catalog` has two `Database`s of `sqlite-operator`: one for the
catalog, and one for the progress store, the database of each person's
progress in each title. The operator applies both and never deletes one,
because nothing can make the progress store again. Every node that uses a
`Database` has a full SQLite copy, which all pods of the node share. The
reporter, a pod of its own, publishes a report of each `Library` on the
bus, and the operator writes the report into the `Library`'s status. The
recorder, another pod, is the only writer of the progress store.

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
screen pod runs the media browser from `media-browser/`. The browser
reads its machine's copy of both databases and reads presses from
`media-operator`'s bus. When a person picks a title, the browser publishes
it, and the operator creates the `Play`.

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

- `logline_test.go` checks the log line rule against the lines that
  the operator writes, and `comparison/` checks it against those of the
  `Job`s (`comparison/lognames.go`).
- `schema/catalog.sql` and `schema/progress.sql` are the schemas of the two
  `Database`s, and the operator writes them into `spec.schema`. A schema can
  only grow: `sqlite-operator` refuses one that drops or changes a table or
  a column. After a change, run
  `go test . -run TestTheRecordedDatabases -write-databases` in
  `comparison/`, which makes the databases of the Rust tests again.
- `nfo/` is the Rust crate that reads and edits `.nfo` files.
  `nfo/testdata/recorded.json` has the edits of hard documents.
- `programs/` is a Rust binary for the programs of the pods and the `Job`s,
  with a mode for each. `testdata/containers.json` names the modes and the facts
  that the operator's containers ask for. A Go test and a Rust test read it, so
  a container never asks for something that the program lacks.
  `src/modes.rs` lists the modes,
  `src/catalog/` holds the tables, the keys of an item, and the gaps of the
  facts, `src/walk/` reads the folders of a library into rows, and
  `src/scan.rs` is the first container of a library `Job`, which runs the walk.
  The tests read hard inputs and their answers from `programs/testdata/`. The
  operator's tests read those of a report and of a placing too, because the
  operator reads both from the bus.
  `testdata/walk/volume.txtar` is a small volume with the files that are hard to
  read, and `rows.json` beside it has every row that they become.
  Most answers in `programs/testdata/`, and `volume/testdata/yaml.json`, are
  from an earlier program in Go. The commit `2be13b968` has that program, and
  nothing in this checkout writes the answers again. When a program must do
  something else, change its answers by hand in the same commit: they are text,
  with one case to a line or one value to a field. To learn what the Go program
  does with another input, make a worktree of that commit, add the input to the
  `record_*_test.go` file there, and run `RECORD=1 go test .`, with
  `-write-volume` for `yaml.json`.
  Read rows with the methods of `src/catalog/reads.rs`. They leave out a row
  with a name that is not UTF-8, which would otherwise fail the whole query.
  Write a column with JSON with `json` of `src/catalog/items.rs`. A write
  compares the bytes, so another text for the same value writes the row again.
- `programs/src/facts/` fills what the catalog lacks. `phase.rs` runs the facts
  of a container until their gaps are empty, `work.rs` is what a fact gets for
  its work, and `columns.rs` says which columns a fact writes. Each fact has a
  module beside them, and `arrival.rs` is the smallest. How a video, its
  subtitles, and its marks are read is in `probe/`, `subtitles/`, `dialogue/`,
  and `marks/` of `programs/src/`, which the walk uses too.
- `comparison/` runs two builds of the programs of the `Job`s on copies of an
  invented library, with stand-ins for the providers, `ffprobe`, and
  `ffmpeg`, and it compares everything that they leave. It is a Go module of
  its own, because it needs SQLite and the operator doesn't. `make test-comparison`
  runs the programs of this checkout against the recording of what they did
  before. After a change of what they do, `make record-comparison` writes the
  recording again. In a worktree of `2be13b968`, the same
  target records the Go program. Both targets need root. The head of `comparison/main.go` says how
  to compare one fact.
- The report of a library is JSON that the reporter writes
  (`programs/src/report/`) and the operator reads (`report.go`), so a field
  changes in both.
- `container/` is the crate that a program has its environment, its clock, the
  signal that ends it, and its log from.
- `programs/src/close/` and `programs/src/cleanup.rs` are the last container
  of a Library's `Job` and the program of a Library that goes away.
  `programs/testdata/close/` and `programs/testdata/cleanup/` have what each
  leaves of a catalog, and `programs/testdata/franchises/` has the rows of
  `franchise.yaml` files.
- `programs/src/jellyfin/` is the program of the Jellyfin pod and of its
  backfill. `programs/testdata/jellyfin/` has scenarios: what the recorder
  and Jellyfin send, and each request, message, and log line that must
  follow, in order. The plays that it publishes are rows that nothing can
  make again, so a change of a topic or of a payload there needs a reason.
- `programs/src/progress/` is the program of the recorder's pod. Nothing can
  make the watch history again, so `programs/testdata/progress/` has sequences
  of messages with the rows, the answers, the log lines, and the number of
  edits that must follow each one. An edit that changes nothing still goes to
  every node, which is why the number counts. `PROGRESS_SEQUENCES` names
  another file for `cargo test progress::replay -- --ignored`.
- `programs/src/catalog.rs` is the catalog in the SQLite file that
  `sqlite-operator` keeps on the machine. A writer gives each statement one
  text for all rows, because a statement is slow only the first time.
  A program that needs a write on another machine before it goes on waits
  with `until_durable` of the store. Its transaction must be safe to repeat,
  and the repeat also writes rows with equal contents. `same_copy` is how the
  containers of a `Job` know that they all write into one copy, and `paced`
  is how a walk leaves room for other writers. `programs/src/report/turns.rs`
  says when the reporter builds a report. SQLite runs inside each of these
  programs, so its memory counts for their containers.
- The Rust crate `volume/` is the only code that writes to a media volume. The
  ledgers in `.liken/` have hours of computation and the edits of people, so
  it never changes a ledger that has a field it doesn't know, and its tests
  hold the exact bytes of each file (`volume/testdata/`).
- `work/` is the crate that the workers of the heavy facts share: the video
  from the bus, the decision to pass over it, the attempt in the ledger, and
  the rescan. `trickplay/`, `appearances/`, and `titles/` are the workers,
  one program each, and the fit of the titles model is `titles fit`. A pass
  that loads OpenVINO runs as a child of the worker (`work/src/tool.rs`), so
  a hang or a crash in the library becomes an attempt in the ledger. The
  operator names the command of each in `factworkers.go` and
  `titlesfitjob.go`. Their `testdata/worker.json` has runs of a worker with
  the files before and after.
- The version of the tone mapping is in `programs/src/walk/ledgers.rs` and in
  `trickplay/src/tones.rs`. Change both together, or the gap never closes.
- `cli/facts.go` has a copy of the operator's `factVocabulary`, so
  when you add a fact to the operator, add it there too.
- The browser marks the subtitle track that a film will show. It and
  `media-operator`'s command sidecar choose with the same rule, in
  `media-screen/src/tracks/choice.rs`. The browser and `media-operator`'s
  display both get their track roles, language names, and format labels
  from `media-screen`.
