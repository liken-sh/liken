# 126, The library programs in Rust

Proposed on 2027-01-02. Partly built: the shared crates exist, the modes `progress`, `jellyfin`, and
`jellyfin-backfill` run in pods from the image `library-operator-programs`, and the workers of the
heavy facts are programs of their own. The modes `report` and `titles-place` are there too, and wait
for the other programs that write the catalog. This is the part of `library-operator` in [root plan
112](../../plans/112-go-for-the-operators-and-rust-for-their-programs.md).

## The problem

`/library-operator-pod` is a Go program with a mode for each pod that isn't the operator: the walk,
the facts, `close`, `cleanup`, the reporter, the recorder of progress, `jellyfin`, and the workers.
None of them calls the Kubernetes API. The tools for appearances and titles and the media browser
are in Rust, so both languages have the client of the store, the ledgers, and the rules for what is
watched.

The `Job` of a `Library` has a container for each phase, and most of them wait for another phase. So
what a program needs while it waits counts many times. On 2027-01-02, on a workstation:

| | Go | Rust |
| --- | --- | --- |
| A process that waits, memory of its own | 3.8 MB | 0.5 MB |
| The same after it read the gap of 3,000 invented films | 6.0 to 8.8 MB | 1.6 to 3.3 MB |
| 13 such reads, one after another | 174 ms | 55 ms |

Nobody has measured the Rust programs with a large library yet.

## Crates

| Crate | What it does | Who uses it |
| --- | --- | --- |
| `sqlite-operator/client/` | The client of `notify.sock`; opens a copy with the right settings; writes, waits until the rows are safe on other machines, and writes again | The programs here, and the media browser |
| `library-operator/volume/` | The only way to write to a media volume: a temporary file and a rename, the owner, the locks, the ledgers in `.liken/` | The programs, `trickplay`, `appearances`, `titles` |
| `library-operator/nfo/` | Reads and edits `.nfo` files | The programs |
| `library-operator/progress/` | The messages of plays, marks, and recommendations, and the rule for what is watched | The recorder, `jellyfin`, the media browser |
| `library-operator/work/` | One item of an indexed `Job`: reads it from the bus, decides to pass over it, runs a pass as a process with a time limit, notes the attempt, and asks for the rescan | `trickplay`, `appearances`, `titles` |
| `library-operator/trickplay/` | The worker that makes the thumbnails, as a program of its own: it needs no store and no `.nfo` file | |
| `library-operator/programs/` | The program, with a mode for each role | |

The client of the bus is `mqtt-client`, which [`media-operator` plan
55](../../media-operator/plans/55-the-programs-of-a-player-in-rust.md) designs. The order of two
positions is `progress-clock`'s, and `progress` uses it.

**One program with modes.** The walk and the facts share most of their code, so a program for each
would store it many times. What a mode doesn't run is never read into memory.

## Images

| Image | What it has |
| --- | --- |
| `library-operator` | The operator alone |
| `library-operator-programs`, new | The program, on `scratch`: for the recorder, `jellyfin`, the reporter, the walk, and most phases |
| `library-operator-ffmpeg` | ffmpeg, the same program for `probe` and `trailer-files`, and `trickplay` |
| `library-operator-appearances` | `appearances`: the worker, and the tool that it runs |
| `library-operator-titles` | `titles`: the worker, the tool that it runs, and `titles-fit`. And the program for `titles-place`, which writes the catalog |

**A model runs in a process of its own.** The worker of `appearances` and that of `titles` start
their own program again for each pass that loads OpenVINO. An inference can hang, and OpenVINO can
crash. The worker has no other way to end a pass after its time, or to record a crash in the ledger.
Without a record, the same video would come first in each later list. The worker itself keeps less
than 1 MB of its own beside the model.

Until `titles-place` is a mode of the program, the titles image has the Go pod program for it. The
change that moves `titles-place` takes the Go program out of `Dockerfile.titles`.

With an image of its own, a machine that only runs a phase doesn't pull the operator. The operator
finds each image by its own tag, as it does now.

## What has to stay the same

- **The ids of titles.** The id of a title without a provider's id comes from its folder's name. The
  program lowers a name one character at a time, with a table that Go wrote, because Rust's
  `to_lowercase` turns `İ` into two characters. Another id breaks links, attempts, and the members
  of a franchise.
- **The bytes of an `.nfo` file that we don't own.** An edit replaces one group and leaves all else
  as it was. A ledger has the hash of the group that we wrote, so both languages have to choose the
  same bytes. With another choice, a fact takes its own group for a person's edit, or the other way
  around.
- **The ledgers in `.liken/`.** They hold long computations that a new scan doesn't repeat. No field
  gets another name or is added. A program refuses a ledger with a field that it doesn't know, and
  changes nothing. The order and the quotes in the YAML can differ.
- **The messages on the bus between the programs and the operator.** Both test suites read one file
  of examples.
- **The watch history:** plays, marks, recommendations, and positions. The port changes no schema of
  the progress store and runs no migration on it. A position is saved every second.

**`nfo` has a small tokenizer of our own.** In a trial of 20 hard documents on 2027-01-02,
`quick-xml` chose other bytes than Go in 9 with its defaults, and in 7 with its most lenient
setting. With a byte order mark at the start, its offsets are three too small, and an edit would cut
in the wrong place. It also reads on in a broken document, where Go leaves the file alone. The
tokenizer follows Go's rules, and it reads and edits.

## What may differ

**The JSON in the column `body`.** Go writes `&` as an escape and `7` where Rust writes `&` and
`7.0`. To write Go's bytes would take a formatter of our own for good. So the program writes plain
`serde_json`, and the first walk writes each title's row once more. That's safe only if no Go
program writes the catalog any more:

**All programs that write the catalog move together, and the reporter with them.** The walk, the
facts, `close`, `cleanup`, and `titles-place` can write the same row. With one language for each
half, the two would write it in turn on every node, without an end. The reporter reads the same gaps
as the facts. If two copies of those queries disagree, a `Job` starts again and again for a gap that
the other side takes as filled.

A second walk over the same files changes no row. So maps are in a fixed order, an empty field is
left out, and a float that is read and written keeps its last digit.

## The containers of the `Job`

**Each phase keeps its container.** One container for all of them would save a few megabytes now,
and it would lose:

- a log for each phase, as the guides show it
- the limits: a large picture ends `art` alone, and a long video ends `probe` alone
- the mounts: the walk reads the media and can't write it, and only `nfo` has the IMDb data
- the images: only two phases need ffmpeg

The requests go down. The `Job` of a library of movies requests 672Mi today. 32Mi for the walk and
for `probe` and 16Mi for each other container come to 240Mi, which a measurement with a large
library has to confirm. The limits stay, because they're there for large pictures and not for the
language. A phase opens one reader of the store in place of four.

**The operator passes every fact about the phases to the program,** in the environment as now. So
the program has no table of phases that can disagree with the operator's.

## What stays in Go

The webhook server, the checks of the providers, and the requests to play stay in the operator. Each
ends in a `Job`, a condition, or a `Play`, and a process for each would cost more than it saves.

## Proof

- **The same library twice.** A generator with a fixed seed makes a library of invented titles:
  movies, series, sets, broken and foreign `.nfo` files, names in many scripts and some that aren't
  UTF-8, ledgers of each kind, and videos that are gone. Go runs on one copy and Rust on the other,
  with the same clock and a server of recorded answers for the providers. `make compare` does it by
  hand (`comparison/`). CI runs the small library against a recording of what Go did, which still
  works when the Go programs are gone.
- **A difference that we want is in a list,** `comparison/testdata/intended.json`, with the exact row
  or file and the reason. Any other one is a failure, and so is an entry that no longer occurs.
- **Three things are compared:** each table by its key, with the bytes of JSON apart from its value,
  because other bytes write the row again in every copy of the catalog; the files, with names,
  owners, modes, and bytes; and the requests to the providers, in their order.
- **A second run** changes no row and no file.
- **Each container alone,** on the catalog that a complete `Job` left. A later container can make
  again what an earlier one took away, and then the end of the `Job` doesn't show it.
- **Rust after Go, and Go after Rust,** on the same files. Each has to read what the other left.
- **The watch history** is compared with its backup: no play, mark, person, or recommendation is
  missing, and no position is older. **Two recorders never write to one `Database`.**
- **The walk reads a real library** without a right to write to it. Each program starts from its own
  copy of the live catalog, and the two copies are compared (`comparison/shadow.go`). The report has
  only counts.

Only a real cluster shows the wait until rows are safe, a lock and a container that the kernel ends
for its memory, the owners on a network share, ffmpeg on a GPU, and the memory at full size.

## Traps

- **A volume that isn't there must not empty the library.** The walk counts the titles first, and no
  row goes away for a folder that can't be read.
- No `unwrap` on anything from a file or a provider, because a panic ends the walk. Its temporary
  files stay until `close` removes them.
- A store is opened without the right to create one. Otherwise a wrong path gives an empty library.
- `\w`, `\d`, `\s`, and `\b` are ASCII in Go and Unicode in Rust's `regex`.
- Another decoder of JPEG gives slightly other pixels. That alone must not open the gap for the
  colors again.
- A log has no title and no key of a provider. The address of a request can contain the key.

## What we set aside

- **One phase after another.** The steps would be smaller, but both languages would write the
  catalog for that whole time.
- **The recorder, the reporter, and `jellyfin` in one process.** It saves a few megabytes, and a
  fault of the reporter could stop the recording.
- **Other users for the pods that write to the media.** A change of owners and a change of language
  shouldn't come together. It has its [open
  problem](open-problems/the-pods-that-write-to-the-media-run-as-root.md).
