---
name: catalog
description: "The Catalog resource: the two SQLite databases of a namespace, the catalog and the watch history, which sqlite-operator keeps on the nodes. Choose how many durable copies they have and on which nodes, see the copies, read rows by hand, back up the watch history, and learn what happens when a node is away. Use when declaring a Catalog, when choosing copies, nodeSelector, or tolerations, when a node with a copy goes down or is removed, when the watch history needs a backup or was deleted, or when reading the catalog by hand."
---

This skill is the guide at https://liken.sh/library/docs/guides/catalog/, emitted for agents. Before the first command that reaches a cluster, run `kubectl config current-context` and confirm that it names the cluster the person means. A `liken` command that takes a deployment directory reaches that directory's cluster, whatever the context is.

# The catalog

Scans write to the catalog, and every screen reads from it. The operator
also records who watched what, and where they stopped. Both are SQLite
databases, and [`sqlite-operator`](https://liken.sh/sqlite/) keeps their
copies on the nodes. This guide describes the `Catalog` resource, the
copies, and what happens when a node is away.

## The Catalog resource

Declare one `Catalog` in each namespace that has a `Library`:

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
      screens:
        storageClassName: local-path
        artCache:
          size: 3Gi

`spec.storage` is for the catalog, and `spec.progress` is for the watch
history. [Catalog](https://liken.sh/library/docs/reference/catalogs/) describes every field.

The listing shows how many durable copies of the catalog are ready, and
whether the `Catalog` is:

    $ kubectl -n media get catalogs
    NAME    COPIES   READY   AGE
    media   2        True    3d

## The two Databases

The operator makes two [`Database`](https://liken.sh/sqlite/docs/reference/databases/)
objects for the `Catalog`, in the same namespace:

| `Database` | What it has | If it is lost |
|---|---|---|
| `<catalog>-catalog` | the films, series, episodes, files, and people of every `Library` | a walk of each `Library` makes it again |
| `<catalog>-progress` | the watch history: each person's plays, positions, and marks, and what people recommended to each other | nothing can make it again |

So [back up the watch history](#back-up-the-watch-history).

Set the copies on the `Catalog`, and not on the `Database`s. The operator
writes them to both objects, and changes back what differs. What the
`Catalog` does not name stays as the `Database` has it. So when you remove
`nodeSelector` from the `Catalog`, the copies stay on their nodes. If a
`Database` with one of these names is already there, the operator takes it
over, with its rows. It never deletes a `Database`.

The catalog's `Database` goes with its `Catalog`, because the `Catalog` is
its owner. The watch history has no owner and stays. A new `Catalog` with
the same name uses it again. To delete the watch history for good, delete
the `Database` yourself, after a backup:

    kubectl -n media delete databases.sqlite.liken.sh media-progress

A film saves its position every second, on every copy of the watch history.
So the operator sets `pageSize` of that `Database` to 1024, and each save
writes less to the disks.
[Choose the size of the pages](https://liken.sh/sqlite/docs/guides/add-a-database/#choose-the-size-of-the-pages)
says when an existing copy changes. The catalog keeps the default.
**Upgrade `sqlite-operator` before `library-operator`**, because an earlier
`sqlite-operator` does not know the field, and the API server then refuses the
`Database`.

## Copies

Every node where a pod uses a database has a whole copy of it, and all
pods of the node share that copy. So each screen reads from the disk of
its own machine, and a `Job` writes to the disk of the node where it runs.
The agent of `sqlite-operator` on each node sends every change to the
other nodes.

The *durable* copies are the ones that you plan. `sqlite-operator` keeps a
small pod, a keeper, on as many nodes as `copies` says. A write is
*durable* when that many of the durable nodes have it on their disks. The
operator goes by this:

- A `Job` completes only when its rows are durable.
- The recorder takes a mark, such as Mark watched, off the bus only when it
  is durable.

### Choose the nodes

`nodeSelector` names the nodes whose copies count as durable:

    spec:
      storage:
        copies: 2
        nodeSelector:
          matchLabels:
            example.com/library: "true"
      progress:
        copies: 2

Label the nodes first:

    kubectl label node node-1 node-2 node-3 example.com/library=true

Without a `nodeSelector`, the durable nodes are those with the label
`node-role.kubernetes.io/control-plane`, and the operator adds a toleration
for the taint of that name. A cluster with one machine has one such node.
`spec.storage.tolerations` names other taints that the keepers may ignore.
`spec.progress` uses the selector and the tolerations of `spec.storage`
when it has none of its own.

Choose machines that are always on. A machine with a screen is a poor
choice when somebody switches it off.

**Have three durable nodes and two copies.** One disk can then fail and no
durable write is lost, and one of the machines can be off. With as many
copies as durable nodes, nothing becomes durable while one of them is off.
With five durable nodes, three copies are right for the same reason.
On a cluster with one machine, keep the default of one copy.
[Place the durable copies](https://liken.sh/sqlite/docs/guides/place-the-copies/)
has the details, and tells how to move a copy to another node.

### See the copies

    kubectl -n media get databases.sqlite.liken.sh
    kubectl -n media get databasecopies.sqlite.liken.sh

A `Database` is `Ready` when it has as many keepers as `copies` says and
they are all ready. A `DatabaseCopy` is the copy of one node. `Ready` says
whether it has caught up with the others, and `Unsent` is the number of
changes that no other node has yet. A new screen adds a `DatabaseCopy` to
each list.

### What happens when a node is away

| What happens | What you see |
|---|---|
| A durable node with no keeper is off | Nothing stops. |
| A durable node with a keeper is off | The screens and the recorder go on. The `Catalog` is not `Ready`, and no new `Job` starts, until the node is back. If it stays away for 30 minutes, Kubernetes moves the keeper to another durable node, and the `Job`s start again when the copy there is filled. |
| Fewer durable nodes than `copies` are on | No `Job` starts. A `Job` that runs waits for up to 30 minutes, then fails, and Kubernetes tries it again. The recorder goes on, and the bus keeps marks and recommendations until they are durable. The screens go on. |
| The node of a `Job` fails | The `Job` runs again on another node. It first waits until its copy there has every durable row. |
| The node of the recorder or the reporter fails | The operator starts the pod on another durable node after 10 minutes. Films go on in the meantime, but their positions are not recorded. |
| A screen was off for a week | It draws the catalog of a week ago at once, and the changes arrive while it runs. |
| A durable node is gone for good | Follow [A machine that is gone for good](https://liken.sh/sqlite/docs/guides/place-the-copies/#a-machine-that-is-gone-for-good). Until you do, a `Job` can wait for its copy. |

Before you drain or reinstall a node, read
[Drain a node for maintenance](https://liken.sh/sqlite/docs/guides/place-the-copies/#drain-a-node-for-maintenance).

## The pods

Two pods run all the time for a `Catalog`, each on one of the durable
nodes:

- `<catalog>-reporter` reads the catalog and publishes one report for each
  `Library` on the bus. The counts, gaps, and runs in a `Library`'s status
  come from these reports. It counts each gap with the `Library`'s
  `spec.refresh` and `spec.retry` times, so an edit of either field changes
  the gaps with no restart. It never writes to the catalog.
- `<catalog>-recorder` writes the watch history: the position of each
  `Play`, the marks, and the recommendations that arrive on the bus. Only
  one runs at a time.

The operator creates both again after a failure or a change. When their node
is not `Ready` for 10 minutes, it deletes them there, creates them on another
durable node, and posts a `StrandedPodDeleted` `Event` on the `Catalog`.

Both wait until their copy has every durable row before they start their
work. Neither has a Kubernetes credential. The operator alone writes
status.

## Is the Catalog ready?

`Ready` is `True` when both `Database`s are `Ready` and the reporter and
the recorder have caught up. Otherwise the reason says why:

| Reason | Meaning |
|---|---|
| `ManyCatalogs` | The namespace has more than one `Catalog`. Delete all but one. |
| `DatabasesNotServed` | The cluster has no `Database` resource. [Install `sqlite-operator`](https://liken.sh/sqlite/docs/guides/install/). |
| `DatabaseNotReady` | One of the two `Database`s is not `Ready`. The message has the `Database`'s own words. |
| `ProgressNotImported` | The watch history of an older release is not in the `Database` yet, and nothing is recorded. See [Upgrade from a release with Corrosion](https://liken.sh/library/docs/guides/upgrade-from-corrosion/). |
| `CatchingUp` | The reporter or the recorder waits for rows from other nodes. |
| `PodPending` | The pod of the reporter or the recorder has not started. The message says which, and why. |
| `PodFailed` | The kubelet ended one of the two pods, and its replacement is not ready yet. |

`BrokerUnavailable`, `NameInUse`, and `ServiceAccountNotCreated` are about
[the connection to the bus](https://liken.sh/library/docs/guides/install/#4-confirm-it-runs).
[Troubleshoot](https://liken.sh/library/docs/guides/troubleshoot/) says what to do for each
reason.

A screen that is off does not change `Ready`. `status.screens` lists each
screen with its node and phase. Each change of the condition posts an
`Event` on the `Catalog`.

## Jobs and the catalog

A `Job` of a `Library` can run on any node. Before its first read, each of
its containers waits until the node's copy has every durable row, so a
`Job` on a node that never had a copy works with the whole catalog.
`SYNC_TIMEOUT` limits this wait to 30 minutes. At the end, the `close`
container waits until the `Job`'s rows are durable, for up to 30 minutes.
When one of the waits runs out, the pod fails, and Kubernetes tries the
`Job` again. The rows that it wrote stay in the copy of its node.

While the catalog's `Database` is not `Ready`, the operator starts no `Job`
that uses the catalog, and `Ready` of each `Library` is `False` with the
reason `CatalogNotDurable`. A `Job` that only fills gaps also waits for a
walk that ended without an error and whose rows are durable.

The rows of all libraries are in one database. Every table has the library
as the first part of its key, so two libraries never share a row.

## Screens

A screen mounts both databases read-only from the disk of its machine, and
never writes to them. It does not wait for the rows. On a new machine it
draws what has arrived, and
[a mark in the strip](https://liken.sh/library/docs/guides/browser/#when-the-catalog-is-still-arriving)
shows how much of the catalog is there.

A screen has one claim, `<player>-media-browser-art`, for the art that the
browser scaled and for the index of
[what is said in each video](https://liken.sh/library/docs/guides/browser/#searching-for-a-line).
`spec.screens.storageClassName` is its class, and
`spec.screens.artCache.size` is its size, `3Gi` by default. The browser
keeps 1 GiB of it free for the index, or half of a claim that is smaller
than `2Gi`. A screen always runs on the machine of its display, so a class
with node-local storage, such as `local-path`, fits.

The operator creates the claim once and never changes it. To give a screen
that exists another size, change the field, and delete the claim and the
pod of the screen. The operator creates both again, and the browser scales
the art and reads the subtitles again.

    kubectl -n media delete pvc living-room-media-browser-art --wait=false
    kubectl -n media delete pod living-room-media-browser

When a display moves to another machine, a claim on node-local storage
keeps the pod from starting there. After five minutes, the operator
deletes the claim and creates it again on the new machine.

## Back up the watch history

The copies protect the watch history from a failed disk. They do not
protect it from a wrong delete, which reaches every copy at once. With the
[`kubectl` plugin of `sqlite-operator`](https://liken.sh/sqlite/docs/guides/install/#the-kubectl-plugin),
one command writes a backup to your workstation:

    kubectl liken sqlite backup media-progress -n media -f media-progress.sqlite

The file has names of people and titles, so keep it private.

For a backup every night, use the `CronJob` in
[Back up every night](https://liken.sh/sqlite/docs/guides/back-up-and-restore/#back-up-every-night).
Set its namespace to that of the `Catalog`, its `database` to
`media-progress`, and its `nodeSelector` to your durable nodes.

To restore, [copy the rows from the backup](https://liken.sh/sqlite/docs/guides/back-up-and-restore/#copy-the-rows-into-a-database)
into `media-progress` while nobody watches. Do not put the old file in the
place of the present one, because the other nodes then replace its rows.
Do not make a second `Database` for the restored rows either, because the
operator uses only the one with the name `<catalog>-progress`.

The catalog needs no backup, because the files on the volume are its
source.

## Reading the catalog by hand

`kubectl liken sqlite query` runs one statement that reads:

    kubectl liken sqlite query media-catalog -n media "SELECT COUNT(*) FROM movies"
    kubectl liken sqlite query media-progress -n media "SELECT COUNT(*) FROM plays"

`-o json` and `-o csv` print the rows for another program. To look at the
copy of one node, such as that of a screen, add `--node <node>`.
[The `kubectl` plugin](https://liken.sh/sqlite/docs/guides/install/#the-kubectl-plugin)
says how to install it and which permissions it needs.

The tables are in the repository in
[`catalog.sql`](https://github.com/liken-sh/liken/blob/main/library-operator/schema/catalog.sql)
and
[`progress.sql`](https://github.com/liken-sh/liken/blob/main/library-operator/schema/progress.sql),
with a comment on each.

Do not write to either database by hand. The catalog is an index of the
files on the volume, and the next walk replaces what differs. To correct a
title, [edit its `.nfo` file](https://liken.sh/library/docs/guides/enrichment/).

## Seasons and subgenres

Two lists in the `Catalog` choose strips of the home page. `spec.seasons`
has the seasons, such as Christmas, and the days of each.
`spec.subgenres` has the subgenres, such as Heists, and the rule that puts
a title in each: its tags, its pictures, or its length. A new `Catalog`
has four seasons and no subgenre, so the home page has no strip of a
subgenre, and no row of all of them, until you list some.
[Seasons and subgenres](https://liken.sh/library/docs/guides/seasons-and-subgenres/) describes
both, and has a file of examples for each.

## Keep the operator from writing to the media

When another cluster writes the `.nfo` files and the art on the same
volume, this one can catalog them without a change to the volume. Set the
annotation on the `Catalog`:

    kubectl -n media annotate catalog media library.liken.sh/media-read-only=true

Each `Job` of the namespace then only walks. It mounts the media read-only
and asks no provider, and no worker starts. Every value but `false` turns
this on.
