# 122, The stores move to sqlite-operator

Proposed on 2026-12-24. Built on 2026-12-25. Before that day's removal of
Corrosion, the catalog and the progress store of the installations that
moved ran in `Database`s through the two annotations that this plan
describes. Release `2026.12.25-003` has no Corrosion. A testbed of one
machine and a home cluster with four screens took it on the same day, by the
[upgrade guide](../../docs/content/docs/guides/upgrade-from-corrosion.md).
Each kept every row of the watch history. The testbed's catalog filled
itself again in about seven minutes, with the same number of movies, series,
episodes, and files, and a film played there was recorded. The drills with a
power cut, a restart of each durable node, and a screen that was off, under
[How it will be proved](#how-it-will-be-proved), have not run.

These parts are built differently from the text below, or not at all:

- **The changes to the tables are not built.** The `Database`s of these
  installations exist with the earlier tables, and `sqlite-operator` cannot
  change a key or drop a table. The table `confirmations` stays, and nothing
  uses it. `runs` has no `completed` time, so the operator still decides
  from the reporter's report whether a walk is the first one, and a report
  names its `Database`. The keys that `tallies` leaves behind are
  [an open problem](../open-problems/each-run-leaves-keys-in-the-catalog-for-good.md).
- **No program copies an old catalog** into the `Database`. A walk of each
  `Library` fills it.
- **The user of the pods** has not changed, and is
  [an open problem](../open-problems/the-pods-that-write-to-the-media-run-as-root.md).
- **There is no reason `NoDurableNodes`.** The `Database` says that too few
  nodes match, and `DatabaseNotReady` has its message.
- **There is no annotation `library.liken.sh/progress-store`.** A person who
  does not need the old history deletes its claim.
- **The `Database` of the progress store has no owner**, so a deleted
  `Catalog` does not take the watch history along.
- **The annotation for the read-only media stays**, under the name
  `library.liken.sh/media-read-only`, until
  [plan 81](../81-a-library-that-only-reads.md) is built.
- **The commands `progress-import`, `progress-export`, and
  `progress-compare`** are in release `2026.12.25-002` only. A person goes
  through that release to move the progress store.

The catalog and the progress store will each be a `Database` of
[`sqlite-operator`](../../../sqlite-operator/plans/00-design.md). The
Corrosion agents, the claims that hold their files, and the code that
finds out whether two agents agree will go.

## The problem

Each pod that reads or writes a store runs a Corrosion agent of its own.
A screen runs two. The operator gives every agent a claim, a
certificate, and a peer list, and has to know which copies are behind
before it starts a `Job`. Most of that is work that a node can do once
for all of its pods.

Corrosion also cannot answer the question that this operator asks most:
is this write safe on another machine, and does this copy have the last
one? So the operator answers it by itself, with the containers
`confirmer` and `catchup`, the table `confirmations`, a target version
in each `Job`, and a hold of up to an hour. A screen that starts on a
new machine syncs for minutes and needs up to 512 MiB to do it.

`sqlite-operator` keeps one copy of a database on each node that uses
it, and all pods of the node share the file. An agent on the node
answers two requests on a socket in the volume. `wait` answers when a
write is on the disks of enough nodes. `catchUp` answers when this copy
has every edit that was durable at the time of the request.

## Two Databases

The operator will own two `Database` objects for each `Catalog`, in its
namespace, with the `Catalog` as their owner:

| `Database` | Tables | Writers | If it is lost |
|---|---|---|---|
| `<catalog>-catalog` | the 24 tables of the catalog | the one catalog `Job` of each `Library` | a walk makes it again |
| `<catalog>-progress` | the 6 tables of plays and recommendations | the recorder | it cannot be made again |

They stay two, because they need different care. The progress store is
small and can have more copies, and a person can delete and refill the
catalog without a risk to anybody's history.

The schemas will be files of the operator's build. The operator writes
them into `spec.schema`. A `Database` checks and applies the schema, so
no pod does it.

### The changes to the tables

The new files start empty, so this is the one cheap time to change a key
or drop a column. A `Database` can later only add.

| Table | Change | Reason |
|---|---|---|
| `confirmations` | goes | `wait` replaces it |
| `runs` | loses `commit_id`, `actor`, and `version`; gains `completed`, the time that this worker last finished, which a start does not clear | see [the first walk](#the-first-walk) |
| `tallies` | the key becomes library, worker, container, metric, labels, and a slot of 0 or 1; `job`, `started`, and `value` become columns | see below |
| `plays` | loses `watch` and its index | no program writes or reads it |

`sqlite-operator` keeps the key of a deleted row for the life of the
`Database`. The present key of `tallies` has the `Job` and its start in
it, so each run would leave keys behind forever. With slots, each
container writes over the older of its last two runs. The report still
sends two runs for each worker, and the operator still counts the
differences, so no metric changes.

The marks that a full walk makes on the files it saw, now the table
`seen` in the agent's file, will be a SQLite file of their own on the
`Job` pod's `emptyDir`. The walk attaches it. All libraries of a node
will share the catalog's file, and a sweep that reads marks of another
library would delete live rows. The marks are of no use after the walk.

The walks of two libraries on one node will also share one write lock,
and the node's agent takes it to merge. So every writer starts its
transactions with `BEGIN IMMEDIATE`, sets a busy timeout, and keeps the
present limit of 500 statements.

An insert into a table with the triggers of `sqlite-operator` can need a
temporary file. The images of the pod program have no `/tmp`, and a
program that is not root cannot write a file in the root directory. The
insert then fails with `disk I/O error (6410)`. So the one function that
opens a store sets `PRAGMA temp_store = MEMORY`. A mounted `/tmp` would
do the same, but every pod that is added later would need it too. The
scanner that a person supplies opens the store with its own code, so its
container gets an `emptyDir` at `/tmp`.

SQLite compiles the triggers of a table together with each statement
that writes the table, and that takes about ten times as long as the
write. A walk sends the same 16 statements for every row. So each
program writes on one connection, and compiles each statement once for
the life of that connection.

The connections use `PRAGMA synchronous = NORMAL`. The agent waits for
the disk itself before an edit leaves the node, so a `durable` answer
promises the same as with `FULL`. They also tell SQLite to keep the
write-ahead log when the last of them closes. A program that runs as
root could otherwise delete the log.

## One row, one winner

Corrosion merges each column. `sqlite-operator` merges each row: the
newest version of the whole row wins, and the loser is kept as a record
for 30 days. So two writers that change different columns of one row on
two nodes, without each other's edit, would lose one of the changes.

These tables have columns that different code owns:

| Table | Who writes which columns |
|---|---|
| `movies`, `series`, `episodes` | the scan writes the whole row; the phases for the facts then write `duration`, `added`, `body`, and `art` |
| `files` | the scan writes the whole row; the phases write the streams and chapters, `trickplay`, and `arrived` |
| `contributors` | the scan writes the whole row; the phase for people writes the dates, the biography, and the headshot |
| `runs` | the start and the finish of one worker |
| `plays` | the audience, the positions, the final status, a mark, and a play outside the cluster |

The present design counts on a merge of columns here, as [plan
34](34-every-fact-writes-its-rows.md) says: every column has
one owner. No table has to be split all the same, because the writers of
a row never work on two nodes without each other's edits:

- All containers of a `Job` are in one pod, so they write to one file.
  SQLite puts their transactions in order.
- One `Library` has at most one unfinished `Job` that writes the
  catalog, and every key begins with the library.
- A `Job` ends only after its rows are durable, and the next one starts
  with `catchUp`. So the next `Job` changes the newest version of a row,
  on any node.
- One recorder writes the progress store, and it also starts with
  `catchUp`.

This makes the two waits part of the contract, and not an improvement of
speed. Two cases remain. A node that is cut off can still run the pod of
a `Job` that the cluster has given up. Its edits can win later over rows
that the next walk had left alone. The next full walk repairs that,
because it compares each row with the volume. And a recorder on a node
that is cut off can write until the broker ends its session, which
happens when the new recorder connects with the same client id. Its last
positions can then lose, or win, against the new ones by a few seconds.

Every writer will write only what differs. An `UPDATE` with equal values
makes no new version, but a `DELETE` and an `INSERT` of the same row do.
Three writers do that today and will change: the credits of an item,
which are deleted as a set and written again, and the people and the
aliases of a play, which are written again each time the operator
publishes the audience.

## What each program waits for

| Program | Before it starts | Before it reports |
|---|---|---|
| each container of a catalog `Job` | `catchUp`, before its first read and its first write | |
| the last container of a catalog `Job` | | `wait` for all rows, then it writes the finished run, then `wait` again |
| the cleanup `Job` of a deleted `Library` | `catchUp` | `wait` for its deletes |
| the reporter | `catchUp`, before its first report, and again when it sees a finished run | |
| the recorder | `catchUp`, before it subscribes | `wait`, before it clears a mark or a recommendation, answers a request to forget a person, or publishes a `recorded` mark that has ended |
| a screen | nothing | it never writes |

A container that writes the start of a run before it has caught up, as
`close` does today, could write over the last finish. So the rule covers
the first write too.

The finished run is written after the first `wait`, so a copy that has
it can also have all rows before it. The reporter asks for them with
`catchUp`, and never reports a half of a walk as missing facts.

`catchUp` and `wait` have no time limit of their own. A `Job` gives up
after 30 minutes, fails, and is retried. The reporter and the recorder
wait as long as it takes. The report and the messages that the broker
retains stand until then.

A position is written without a wait. Only the last seconds of a film
are at stake, and the player sends the next position soon.

A `Play` keeps its finalizer until its end is durable. Today the
recorder says so when its own disk has the row.

### Rows to write again

A `wait` can answer that the rows of a program may not stay as it wrote
them. The answer is `SiteChanged`, or it names a row that was damaged or
replaced, or it counts such rows without their names. The program then
reads its rows, writes them again when it still wants their contents,
and waits for the new edit. It writes them also when they look right,
because an older version from another node can replace a damaged row that
looks right. The guide
[Wait until a write is safe](../../../sqlite-operator/docs/content/docs/guides/safe-writes.md#when-the-site-changed)
of `sqlite-operator` has the rule.

A write that finds its row already there changes nothing. Its `wait` is
for everything in the copy, and the answer can name rows of other
programs. Only a row of the program itself, or a count without names, is
a reason to write again.

A program repeats its transaction at most twice, within the time limit
of the first `wait`. After that it fails, and what it holds stays: a
message on the broker, or a `Job` that is retried. Each repeat has to be
safe:

| Write | What a repeat does |
|---|---|
| a mark, a recommendation | writes the same rows with the same key and time; a row that is newer now stays, and so does the time at which a pair was withdrawn |
| a mark or a recommendation that came once before | writes the rows as they stand, so a person who was forgotten since does not come back |
| the end of a `Play`, or a report after it | writes the same end with the same time, or the row as it stands when it has ended |
| a person to forget | deletes the rows again; a deleted row that the answer names is inserted and deleted in one transaction, because a delete of a missing row makes no edit |
| the finished run of a `Job` | writes the same row again |

The other writes of the recorder need no durable answer. The next
position comes soon, the operator publishes an audience again on every
pass, and a run of the Jellyfin sync sends a play that is missing.

The rows of a walk are too many to repeat, and each writer skips a row
with equal contents. So a `Job` does this instead:

- It notes `site` after `catchUp`. If the copy has another one at the
  end, rows of the walk can be gone, and no answer would name them. The
  container fails, and the retry walks again. The containers of a `Job`
  share the note in the file for the marks of the walk.
- After every 5,000 edits, the walk waits until they are safe, for at
  most 10 seconds. In an import of 200,000 rows without these pauses,
  one edit in a hundred of another program took 8 to 12 seconds until it
  was safe, and about 2 seconds with them. After one wait without an
  answer the walk goes on without pauses, because no edit of anybody
  gets safe then.
- It writes each row of its own library that an answer names once more as
  the row stands, with no comparison. The next full walk compares every
  row with the volume.

### The first walk

A webhook tells about the titles that a walk added, and the first walk
of a library must not tell about all of them. Today a walk is the first
when the operator's last report names no confirmed run. That report can
be older or newer than the store. In the new design, the scan decides
after `catchUp`, from its own copy: the walk is the first when the
library's row in `runs` has no `completed` time. An empty catalog then
never sends a webhook for each title, whatever the broker retains.

### The phases and the walk

The walk writes the rows of up to 512 titles, and their attempts some
steps later. A phase that reads its gap in between finds titles that
nobody asked a provider about, although their ledgers on the volume say
otherwise. With Corrosion this happens only after a catalog was lost. A
new `Database` is always empty, so every phase would ask again for a
part of the library. So the phases start when the walk has ended, and
they do nothing after a walk that failed. The next Job that fills gaps
waits for a walk that succeeds. The phases can start during the walk
again when the walk writes the attempts in the transaction of their
titles.

## Where the durable copies are

The `Catalog` will name the nodes whose copies count:

```yaml
spec:
  storage:
    copies: 2
    nodeSelector:
      matchLabels: { example.com/library: "true" }
    tolerations: []
  progress:
    copies: 2
```

- `copies` replaces `replicas`, with the default of 1 that it has now. A
  default of 2 would never be satisfied on a cluster of one machine.
- `nodeSelector` and `tolerations` are new, and have the form that they
  have in `Database.spec.durable`.
- `progress` takes the selector and the tolerations of `storage` when it
  has none.

`copies` alone is not enough. Without a selector, every node with a copy
counts as durable, and each screen has one. A `wait` could then be
satisfied by two screens. Worse, `catchUp` has to compare with all
durable copies but `copies - 1` of them, so one screen that is switched
off would hold up every `Job`.

So a `Catalog` without a selector gets one from the operator: the nodes
with the label `node-role.kubernetes.io/control-plane`, with a
toleration for the taint of that name. These machines are always on in a
home and in a larger cluster, there is an odd number of them, and a
cluster of one machine has one. A cluster that shows no such nodes gets
`Ready` as `False`, with the reason `NoDurableNodes` and a message that
says to set the selector.

The manual will recommend three durable nodes and two copies. Then both
requests need two of three nodes, and one machine can restart at any
time. With three copies on three nodes, every wait for a write lasts
until the machine that is off is back. With five durable nodes, three
copies are right for the same reason.

The reporter and the recorder become `Deployment`s of one pod with the
same selector, so that they run beside a durable copy. A catalog `Job`
prefers the durable nodes and can run elsewhere. Each node that runs one
gets a copy that stays, and the preference keeps their number small.

## The pods

| Pod | Today | After |
|---|---|---|
| catalog copies | one to N pods with an agent, a confirmer, a catch-up check, and on the first the reporter | the keepers of the `Database`, and one `Deployment` `<catalog>-reporter` |
| progress copies | one to N pods with an agent, a catch-up check, and on the first the recorder | the keepers, and one `Deployment` `<catalog>-recorder` with the strategy `Recreate` |
| catalog `Job` | an agent, and a claim for each library | the volume of the `Database` |
| screen | two agents, a catalog claim, an art claim | two read-only volumes and the art claim |

The volumes are inline volumes of the CSI driver `sqlite.liken.sh`. The
reporter and the screens mount them read-only.

## The screens

A screen reads its node's copy of both stores and does not wait for
data.

- **A new screen** mounts an empty copy, draws what is there, and fills.
  The ring of [plan 120](120-how-much-of-the-catalog-a-screen-holds.md)
  shows how much it has, from the same totals.
- **A screen that was off for a week** draws the catalog of a week ago at
  once, and the changes arrive while a person looks at it. It has no
  edits of its own that could be old.
- **Without a durable copy in reach**, a screen draws what it has.
  Playback needs the media and not the store. A position goes over the
  bus, so progress on the screens stops until the recorder is back.
- **A screen in a namespace without one single `Catalog`** gets no
  database volumes, because a volume cannot name a `Database` that does
  not exist. The browser draws an empty library, and the operator
  replaces the pod when the `Catalog` is there.

The browser follows a store through the socket. A `changed` message
wakes it, and it reads the rows with a higher `liken_seq` than it knows
from the shadow tables `liken_sync_<table>`. They also have the keys of
deleted rows, so it learns which person left a play. It reads its
counter in the same transaction as the rows. When the site is another
one, it reads everything again. The update streams over HTTP go.

The index of what is said in each video cannot be beside the catalog any
more, because that volume is read-only. It moves to the art claim. The
budget of the art cache leaves room for it, so the default of
`spec.screens.artCache.size` grows from 2Gi to 3Gi.

## When something is away

| What happens | The library |
|---|---|
| fewer than `copies` durable nodes are up | the operator starts no catalog `Job`; a running one keeps its rows and waits up to its limit; the recorder records, and keeps marks on the bus; screens go on |
| the node of a `Job` dies | the `Job` runs again elsewhere, catches up, and walks again |
| the node of the recorder dies | the pod starts on another durable node after Kubernetes gives the old one up, and catches up before it writes |
| the broker is away | as today, except that no copy of a store depends on a pod that needs the broker |
| `sqlite-operator` is not installed | `Ready` is `False` with the reason `DatabasesNotServed`, and no pod that needs a store starts |
| a durable node is gone for good | nothing changes while enough others are up; a person then deletes its `DatabaseCopy`, because until then `catchUp` counts it |
| a node's disk is full | writes there fail and the `Job` fails; the condition is on the `DatabaseCopy` |

The operator will not start a `Job` on a timer when copies are behind,
as it does now after an hour. A `Job` that cannot end its waits has no
use.

## Upgrades

The operator writes the new schema first. It replaces pods only when
`status.schema` of the `Database` has every table, column, and index
that the new pods use. A `Job` of the old release goes on, because a
schema only grows and an older program does not see the new column.

An operator that is older than the schema leaves `spec.schema` alone when
the accepted schema has all that it needs. So a person can go back one
release without a refused schema.

When the agent of a node restarts, programs go on with SQLite, connect
to the socket again, and repeat their request. The copy has another
`site` then, so a program that had no answer yet gets `SiteChanged`, and
[writes its rows again](#rows-to-write-again).

## An installation that has a store already

The catalog is copied once into the new `Database` from one old copy,
without the tables and columns that go. While the claim of an old
catalog exists, the operator runs one `Job` for that, beside the pod of
the first old copy, whose file it reads. It deletes the old pods and
starts the first `Job` of a `Library` only after the copy has succeeded.
Then each library gets a full walk, which adds what that copy lacked and
removes what it should not have. When a catalog has no old claim, the
walk fills it alone.

The progress store moves [once](#the-progress-store-moves-once), with a
release that runs both. So the release that has only
`Database`s does not start a recorder on an empty store while the claim
of an old progress store exists. `Ready` is then `False`, with the reason
`ProgressNotImported` and a message that names the claim and the guide.
A person goes through the release with both stores, or says with the
annotation `library.liken.sh/progress-store: start-empty` that the old
history is not needed. The operator deletes no claim of an old store
while the `Catalog` exists. A person does, when they no longer need a way
back.

## The kinds afterwards

**`Catalog`.** `spec.storage` and `spec.progress` have `copies`,
`nodeSelector`, and `tolerations`. These fields go: `storage.size`,
`storage.storageClassName`, `storage.claimName`, `storage.replicas`,
`progress.size`, `progress.storageClassName`, `progress.replicas`, and
`libraries.storageClassName`. `spec.screens` keeps its class and
`artCache.size`, because the art claim stays. `spec.storage` is no
longer required.

| Condition or field | After |
|---|---|
| `Ready` | `True` when both `Database`s are `Ready` and the reporter and the recorder have caught up. New reasons: `DatabaseNotReady`, with the message of the `Database`, `DatabasesNotServed`, `NoDurableNodes`, `ProgressNotImported`, `CatchingUp`. `ManyCatalogs` and the reasons of the bus client stay. `ClassNotPerNode` goes |
| `CopiesCaughtUp`, `GossipSecured` | go |
| `status.catalog`, `status.progress` | new: the name of each `Database` and its number of ready keepers |
| `status.members`, `storageSize`, `replicas`, `catalogBehind` | go |
| `status.screens[]` | loses `claim` |
| Printer columns | `Copies`, `Ready`, `Age` |

**`Library`.** `Ready` gets the reason `CatalogNotDurable` in the place of
`CatalogCopiesBehind`: the `Database` is not `Ready`, so no `Job`
starts. `spec.containers.catalog` goes, because no `Job` has an agent.
The `Event`s `StartedBehindCopies` and `StoreCopyHealed` go.

**Metrics.** `library_gossip_*`, `library_store_copy_state`, and the
`corro_*` metrics go, with the `PodMonitor`s of the two stores.
`library_browser_store_rows` and `library_browser_store_expected_rows`
stay. The manual points to the metrics of `sqlite-operator` for the
copies.

## What goes away

- The containers `catalog`, `confirmer`, and `catchup`, the repair of a
  copy, the eviction of a copy, the hold before a `Job`, and the target
  version in the environment of a `Job`.
- The catalog claims of libraries and screens, and the volumes of the
  operator for them.
- The signer of the gossip certificates with its CA, its admission
  policy, and its guide.
- The HTTP clients of Corrosion in Go and in Rust, the `Service`s and
  ports of the agents, and the image `library-operator-corrosion`.
- The fork of Corrosion, last, when nobody needs a way back.

This settles plan 56, a stub about the backup of the progress store,
because `VACUUM INTO` after `catchUp` is a complete backup and
[`sqlite-operator` documents it](../../../sqlite-operator/docs/content/docs/guides/back-up-and-restore.md#back-up-every-night).
So the backup is a recipe and no field of the `Catalog`. It settles the
open problem of the store with one copy, which lost its data when its pod
moved, because a pod that moves catches up or waits, and never works from
an empty file. [Clients that cannot run an
agent](../open-problems/clients-that-cannot-mount-the-catalog.md) stay an
open problem, with other words.

## What sqlite-operator has to add

1. **A Go package for the socket**, with a fake for tests. It imports
   only the standard library, because the pod program links no
   Kubernetes client. It connects again and repeats a request. It
   returns `SiteChanged` and the rows that were damaged or replaced as
   errors, because only the program knows what to write again. Every Go
   program that uses a `Database` needs this.
2. **A way to type SQL** into a copy, such as a `kubectl liken` command.
   Three guides of this component do that with `corrosion query` today.

Both are plans of `sqlite-operator`. A root plan is not needed, because
the contract between the two components is the public one of a
`Database`, which `sqlite-operator` documents for everybody.

## A trial before the move

A person can try the catalog in a `Database` and go back at any time.
The annotation `library.liken.sh/catalog-database-trial` on a `Catalog`
has the name of a `Database` with the tables of the catalog. The Jobs
and the screens of the namespace then use it. The Corrosion catalog and
its reporter go on, and a second reporter reports the `Database` on
topics of its own. The progress store has no
trial, and [moves once](#the-progress-store-moves-once).

A test cluster often mounts the media of another installation. The
annotation `library.liken.sh/catalog-database-trial-media-read-only`
beside the first one keeps the Jobs of the trial from writing there: a
Job has the walk and the close container and no phase, and mounts the
media read-only. No worker of a heavy fact starts. A setting for every
`Library`, with or without a trial, is [plan 81](../81-a-library-that-only-reads.md).

SQLite runs inside each program that opens the `Database`, and no longer
in the container of an agent. So each container of a trial has more
memory than the build gives it, unless the `Library` names a number. The
reporter counts the gaps itself, which the Corrosion agent did for it. It
builds one report at a time, and rests longer after a longer one.

The operator builds each pod as before and then changes it, so a
`Catalog` without the annotation gets the same pods, byte for byte. The
annotation and its code go away when the catalog moves.

## The progress store moves once

A walk makes the catalog again, and nothing makes the progress store
again. It moves in one short pause, in which nobody watches and nothing is
recorded:

1. The annotation `library.liken.sh/progress-database` on the `Catalog`
   names a new `Database`. The recorder's pod gets its volume, and the
   agent of Corrosion stays beside the recorder. So nothing writes to
   Corrosion from then on, and the store can be read.
2. `progress-compare` over all copies of Corrosion answers that they are
   equal, and a person backs them up.
3. `progress-import` in the recorder's pod writes all rows into the
   `Database` in one transaction, and waits until other machines have them.
4. `progress-compare` over a copy of Corrosion and the copies of the
   `Database` answers that they are equal.

The recorder takes no message while the `Database` has no play. The broker
keeps the marks and recommendations that somebody sends in the pause. The
plays of Jellyfin are not retained, and its role reads all positions again
when the recorder is online. A `Database` with a play has every row,
because they arrived in one transaction, with the plays last. So the first
play is the sign to start, and the schema needs no table for it. The
recorder waits for `catchUp` before it looks, because a copy that is new
on its node has no rows either.

The import refuses a copy of Corrosion with a fault, one that knows of
changes that it lacks, and one without a play, because an agent on a new
disk is empty. It refuses a `Database` with other rows. When it stopped
after its transaction, the next run finds the same rows and waits again.

The screens change when the recorder reports that the rows are there. The
pods and volumes of Corrosion stay as they are, so a person goes back when
they remove the annotation. `progress-export` prints what was recorded
since the move as a body for Corrosion's write API, with the rows that were
deleted. A row that the `Database` never had is not deleted in Corrosion.
Nothing copies in this direction by itself.

### The comparison of all copies

Two copies of Corrosion can differ although neither reports a gap. The
command `progress-compare` of the operator's program reads copies of
both kinds: the API of an agent, a file or a backup, and the volume of a
`Database`. It unites the change records of Corrosion by the rule by
which the agents merge. For each row the greatest causal length wins,
and for each column the greatest version. Then it compares every copy
with the union, and prints the number of rows and a checksum for each
table.

It names the rows that a person has to look at: those that only one copy
has, and those that one copy has after another one deleted them. It
fails when the change records of a copy do not agree with its rows, or
when two copies have different values with one version. It writes to no
copy. It names rows by a hash, because their keys have titles and names
of people, but a hash does not hide a title from somebody who guesses it.
It reads all copies at once, within a time that a person can set, and it
compares nothing when one of them did not answer whole.

A difference between the old copies is repaired in the old store, before
the import. The old store is then a complete fallback, and one copy is
enough to fill the new one.

An agent asks for no change of a version that it believes to have, so a
copy that lost rows without a gap stays short. `progress-compare
--repair=N` prints the changes that copy N lacks, as inserts into
`crsql_changes` with the version, the writer, and the time of the first
write. A person reads them and gives them to the agent of that copy. No
copy then sees a new change. A plain `INSERT` of the row would be a
second change beside the first one. The command leaves out a change of a
version that the copy has not reached, because the insert would raise
the newest version of the copy, and its agent would not ask for the
versions before that one. Each insert checks this again when it runs,
because the copy can be on a new disk by then.

## The user of the pods

The pods that write to a media volume run as root without capabilities.
A release of its own, after Corrosion is gone, will change that: a user
and a group for each `Library`, with a fixed default that is not root. An
installation can name root to stay as it is. Nothing changes the owner of
present files by itself.

## Set aside

- **Two progress stores that one recorder keeps equal for some days.** A
  person could have turned back at any time without the loss of a play.
  It was built and tried on real agents on 2026-12-25. Nearly all serious
  mistakes were in the rules for it: which store leads, what a copy may
  overwrite, what an agent with missing versions must not copy, and how a
  person decides after a stop. Each rule protects a play from the second
  store, which a single move does not have.
- **One `Database` for both stores.** A mistake in the catalog could then
  not be repaired by starting again with an empty one.
- **A `Database` for each library.** The browser reads across libraries
  in most of its queries, and would have to attach each file.
- **A `Database` that a person makes**, which the `Catalog` names. Its
  schema belongs to the operator's release, and a person would have to
  change it at each upgrade.
- **Split tables, with one writer for each.** The waits already keep two
  writers of a row apart. A split costs a join in each query of the
  browser.
- **`waitForData` on the screens.** A TV would show nothing for minutes,
  where it can show a part of the library.
- **Marks and positions written by the screen into its own copy.** Two
  screens could then write one row on two nodes. The bus and one
  recorder already put them in order.
- **Keeping Corrosion behind an interface as a second choice.** Every
  change of a table would have to be built and tested twice.

## How it will be proved

In tests, with real SQLite files and the fake of the socket:

- each writer runs twice over the same input, and the second run raises
  no `liken_seq`;
- a container writes nothing before `catchUp` answers, and a mark stays
  on the bus until `wait` answers;
- two libraries walk in one file, and neither sweeps a row of the other;
- a walk of an empty catalog sends no webhook, although the broker
  retains the report of a finished one;
- a hundred runs add no key to `tallies`;
- a follower in the browser sees each insert, change, and delete, and a
  new site, exactly as a full read does;
- the union of three copies that each lack other rows is what Corrosion
  makes of them, in any order of the copies;
- an import brings every row, and writes nothing into a filled `Database`
  or from a copy that is empty or behind;
- a recorder takes no message before the import, and records a press of the
  pause after it.

On the lab fleet and the testbed, because a test cannot show it:

- the first fill of a screen of 1 GiB, with the memory of its node's
  agent and the time to the full catalog;
- the browser on a real read-only mount;
- a power cut of the node of a `Job` between its two waits, and of the
  node of the recorder while a film plays;
- a restart of each durable node in turn during a walk;
- a screen that was off while a walk added and removed titles.
