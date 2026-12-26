---
name: progress-database
description: "Move the watch history of a namespace, its progress store, from Corrosion to a Database of sqlite-operator: stop recording, compare the copies, import with progress-import, compare again, and go back with progress-export. Use when a Catalog should get the annotation library.liken.sh/progress-database, when ProgressInDatabase is False with ImportNeeded, or when an import is refused."
---

This skill is the guide at https://liken.sh/library/docs/guides/progress-database/, emitted for agents. Before the first command that reaches a cluster, run `kubectl config current-context` and confirm that it names the cluster the person means. A `liken` command that takes a deployment directory reaches that directory's cluster, whatever the context is.

# Move the watch history to a Database

The progress store has who watched what, and where they stopped. A walk
cannot make it again. This guide moves it from Corrosion to a `Database`
of [sqlite-operator](https://liken.sh/sqlite/). Nobody can watch during
the move. The import takes seconds, and the comparisons take most of the
time.

The commands use the `Catalog` `media` in the namespace `media`, and the
`Database` `media-progress`.

## Before the move

1. Create the `Database`. Its `spec.schema` is the whole file
   [`progress.sql`](https://github.com/liken-sh/liken/blob/main/library-operator/corrosion/progress-schema/progress.sql).
   [sqlite-operator's guide](https://liken.sh/sqlite/docs/guides/add-a-database/)
   has the other fields. Wait until it is `Ready`:

        kubectl -n media wait database media-progress --for=condition=Ready

2. Set up a nightly backup of it with
   [sqlite-operator's guide](https://liken.sh/sqlite/docs/guides/back-up-and-restore/).

## Move

1. End every film. Then stop the recorder:

        kubectl -n media annotate catalog media library.liken.sh/progress-database=media-progress

   The operator replaces the pod `media-progress-0`, and nothing is
   recorded from then on. The pods of Corrosion stay. Wait until the
   condition `ProgressInDatabase` is `False` with the reason
   `ImportNeeded`:

        kubectl -n media describe catalog media

2. Compare all copies of Corrosion. Each pod `media-progress-N` has one,
   and each screen's pod has one. An agent answers only inside its pod, so
   forward a port to each, and run the image of your release:

        kubectl -n media port-forward pod/media-progress-0 18081:8081 &
        kubectl -n media port-forward pod/media-progress-1 18082:8081 &
        docker run --rm --network host ghcr.io/liken-sh/library-operator:VERSION \
          progress-compare http://127.0.0.1:18081 http://127.0.0.1:18082

   Go on only when it says that the copies are equal, which is the exit
   code 0. `progress-compare` without an argument explains how to repair a
   copy that lacks rows.

3. Back up the store in Corrosion. This writes a whole copy beside the
   store, on the volume of the pod:

        kubectl -n media exec media-progress-0 -c progress -- \
          /corrosion --config /etc/corrosion/progress.toml backup /var/lib/progress/backup.db

   Do not copy the file `state.db` in its place. The newest rows are not
   in that file while its agent runs. Copy `backup.db` from the volume to
   another machine, and compare it there with an address of step 2:
   `progress-compare` takes the name of a file too.

4. Import. The command writes all rows in one transaction, and then waits
   until other machines have them. When it stops before it says
   `imported`, run it again:

        kubectl -n media exec media-progress-0 -c recorder -- /library-operator-pod progress-import

5. Compare the store in Corrosion with the `Database`:

        kubectl -n media exec media-progress-0 -c recorder -- /library-operator-pod \
          progress-compare http://127.0.0.1:8081 /var/lib/library-progress

   The recorder starts as soon as the rows are there. When somebody marked
   a title during the move, it records that now, and the comparison names
   this one play. For another copy of the `Database`, run
   `progress-compare` with the directory of the volume in a pod that mounts
   it, and compare the checksums. On a node that had no copy, the pod
   itself starts one, and it has only a part of the rows until it is full.
   So when rows are missing there, run the comparison once more.

`ProgressInDatabase` is now `True`, and the screens restart once and read
the `Database`. An import never writes into a `Database` that has other
rows.

## Go back

The pods and the volumes of Corrosion stay, and nothing writes to them. So
Corrosion has nothing of what was recorded since the move, until you copy
it. Do that before you remove the annotation:

1. End every film, and keep everybody from marking a title until the last
   step.

2. Write what changed since the move to a file. This includes rows that
   were deleted, such as those of a person who was forgotten. The file has
   the names of titles and people, so do not share it:

        kubectl -n media exec media-progress-0 -c recorder -- \
          /library-operator-pod progress-export > since-the-move.json

   It has `[` and `]` alone when nothing changed. Then go on with step 5.

3. Send the file to an agent of Corrosion:

        kubectl -n media port-forward pod/media-progress-0 18081:8081 &
        curl --fail-with-body -H 'Content-Type: application/json' \
          --data-binary @since-the-move.json http://127.0.0.1:18081/v1/transactions

4. Compare the two stores as in step 5 of the move. Go on only when they
   are equal. Then delete the file.

5. Remove the annotation:

        kubectl -n media annotate catalog media library.liken.sh/progress-database-

The recorder and the screens then use Corrosion again.

A release from before this annotation ignores it. It records into
Corrosion, and the `Database` gets nothing of that.

To move once more after a way back, make a new `Database`, and name it in
the annotation. Never name the old one again. The recorder starts at once
on a `Database` that has a play, and `ProgressInDatabase` is `True` without
an import. Everything that Corrosion recorded since the way back is then
missing.
