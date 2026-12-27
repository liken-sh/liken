---
name: back-up-and-restore
description: "Back up a replicated SQLite database to one file while programs use it, to a workstation with kubectl liken sqlite backup or every night with VACUUM INTO in a CronJob, and bring rows back from a backup as new edits, into the same Database or a new one, after a wrong delete, a deleted Database, or the loss of a cluster. Use when a Database needs a backup, when rows were deleted or overwritten by mistake, when a Database was deleted, when restoring the disk image of a node that has copies, or when importing an existing SQLite file into a Database."
---

This skill is the guide at https://liken.sh/sqlite/docs/guides/back-up-and-restore/, emitted for agents. Before the first command that reaches a cluster, run `kubectl config current-context` and confirm that it names the cluster the person means. A `liken` command that takes a deployment directory reaches that directory's cluster, whatever the context is.

# Back up and restore

The copies on the nodes protect the data from a failed disk. They do not
protect it from a wrong `DELETE`, which reaches every node within
moments. For that, you need a backup outside the database.

A backup is one SQLite file, and any SQLite tool can read it.

## Back up to your workstation

With the [`kubectl` plugin](https://liken.sh/sqlite/docs/guides/install/#the-kubectl-plugin), one
command writes a backup to a file on your machine:

```sh
kubectl liken sqlite backup progress -n example -f progress.sqlite
```

The file has the database as it was at one moment, and programs can write
while the command reads. The plugin first asks the copy for the durable
edits of the other nodes. If that takes longer than a minute, the command
fails. To back up what the copy has now, add `--catch-up=false`.

The plugin also waits up to 3 seconds until every edit in the backup has the checksum
with which the agent [finds damage](https://liken.sh/sqlite/docs/guides/damaged-copy/#what-happens-to-a-damaged-row).
When programs write all the time, some of the last edits can lack it. The backup is
still complete, and the plugin says how many edits these are.

The plugin checks the file with `PRAGMA integrity_check` before it gives it
the name. When something fails, an older file with that name stays as it
was. Without `-f`, the backup goes to the standard output. It then has a
checksum but no integrity check, and the exit status says whether it is
complete. A pipe hides that status unless the shell has `pipefail`:

```sh
set -o pipefail
kubectl liken sqlite backup progress -n example | gzip > progress.sqlite.gz
```

A backup needs no space on the node for a second file. The write-ahead log
of that copy grows until the backup ends, so on a slow connection a
database with many writes needs some free space there.

## Back up every night

Every copy has the whole database, so a pod on any node can make the
backup. Use `VACUUM INTO`, or the backup function of the SQLite library.
Both read one state of the database while other programs write. Do not
use `cp`, because the last edits are in the write-ahead log, next to the
file.

This `CronJob` writes one file each night into the claim `backups`, and
keeps the files of 14 days. The storage of the claim should be outside the
nodes that have the copies, so that a backup survives the loss of those
nodes:

```yaml
apiVersion: v1
kind: PersistentVolumeClaim
metadata:
  name: backups
  namespace: example
spec:
  # With no storageClassName, the claim gets the default class of the
  # cluster. When that class uses the disks of the nodes, as local-path
  # does, name a class here whose storage is somewhere else.
  # storageClassName: <a class with storage outside the nodes>
  accessModes: [ReadWriteOnce]
  resources:
    requests:
      # Room for 16 files, each about as large as the database.
      storage: 10Gi
---
apiVersion: v1
kind: ConfigMap
metadata:
  name: progress-backup
  namespace: example
data:
  backup.py: |
    import datetime
    import json
    import os
    import pathlib
    import socket
    import sqlite3

    # Ask for the durable edits of the other nodes first. When too few
    # nodes are in reach, back up what this node has.
    try:
        with socket.socket(socket.AF_UNIX, socket.SOCK_STREAM) as s:
            s.settimeout(60)
            s.connect("/data/notify.sock")
            s.sendall(b'{"catchUp": {}}\n')
            for line in s.makefile("rb"):
                answer = json.loads(line)
                if "caughtUp" in answer or "error" in answer:
                    print(answer)
                    break
    except OSError as error:
        print(f"The copy did not catch up: {error}")

    today = datetime.date.today()
    target = pathlib.Path(f"/backup/progress-{today}.sqlite")
    partial = target.with_suffix(".partial")
    partial.unlink(missing_ok=True)

    source = sqlite3.connect("file:/data/database.sqlite?mode=ro", uri=True, timeout=60)
    source.execute("VACUUM INTO ?", (str(partial),))
    source.close()

    check = sqlite3.connect(partial)
    result = check.execute("PRAGMA integrity_check").fetchone()[0]
    check.close()
    if result != "ok":
        raise SystemExit(f"the backup is damaged: {result}")
    os.replace(partial, target)

    oldest = today - datetime.timedelta(days=14)
    for old in pathlib.Path("/backup").glob("progress-*.sqlite"):
        if old.stem.removeprefix("progress-") < str(oldest):
            old.unlink()
---
apiVersion: batch/v1
kind: CronJob
metadata:
  name: progress-backup
  namespace: example
spec:
  schedule: "0 3 * * *"
  concurrencyPolicy: Forbid
  jobTemplate:
    spec:
      template:
        spec:
          restartPolicy: OnFailure
          # Run where a filled copy is.
          nodeSelector:
            example.com/durable: "true"
          securityContext:
            runAsNonRoot: true
            runAsUser: 10001
            fsGroup: 10001
          containers:
            - name: backup
              image: python:3.14.11-slim-trixie
              command: [python, /app/backup.py]
              volumeMounts:
                - name: data
                  mountPath: /data
                - name: backup
                  mountPath: /backup
                - name: app
                  mountPath: /app
          volumes:
            - name: data
              csi:
                driver: sqlite.liken.sh
                volumeAttributes:
                  database: progress
                  waitForData: 2m
            - name: backup
              persistentVolumeClaim:
                claimName: backups
            - name: app
              configMap:
                name: progress-backup
```

Run it once by hand to see that it works:

```sh
kubectl -n example create job backup-now --from=cronjob/progress-backup
kubectl -n example wait job/backup-now --for=condition=Complete --timeout=5m
```

Try a restore into a second `Database` from time to time, because a
backup that nobody has read is only a hope.

The backup also contains the tables of the operator, whose names start
with `liken_`. They do no harm, and a restore ignores them.

## Do not put the old file back

An old file in the place of `database.sqlite` does not restore
anything. The other nodes have newer versions of the same rows, and they
bring them back within moments. In the worst case, edits of this node are
gone with no record. These can be durable ones too, from before and after
[the old file came back](#an-old-file-came-back-while-the-node-runs).

A restore writes the old contents as new edits. They are then the
newest version on every node. To bring back some rows,
[copy the rows into a database](#copy-the-rows-into-a-database). To bring back
everything, [restore the whole database](#restore-the-whole-database).

## Copy the rows into a database

These statements bring rows back from a backup into a running database.
Run them in one pod that mounts both the database and the claim with the
backups, with a SQLite program such as the `sqlite3` shell.

First compare, so that you know what will change:

```sql
ATTACH 'file:/backup/progress-2026-01-31.sqlite?mode=ro' AS backup;

SELECT b.id, b.position AS in_backup, p.position AS at_present,
  coalesce(s.liken_at < 0, 0) AS doubtful
FROM backup.plays AS b
LEFT JOIN main.plays AS p ON p.id = b.id
LEFT JOIN main.liken_sync_plays AS s ON s.id = b.id
WHERE p.id IS NULL OR p.position IS NOT b.position OR s.liken_at < 0;
```

Then bring back only the rows that are missing:

```sql
.timeout 10000
BEGIN IMMEDIATE;
INSERT INTO main.plays (id, position)
SELECT id, position FROM backup.plays WHERE true
ON CONFLICT (id) DO NOTHING;
COMMIT;
```

Or give the rows their old contents too:

```sql
BEGIN IMMEDIATE;
INSERT INTO main.plays (id, position)
SELECT id, position FROM backup.plays WHERE true
ON CONFLICT (id) DO UPDATE SET position = excluded.position
WHERE position IS NOT excluded.position
  OR EXISTS (SELECT 1 FROM main.liken_sync_plays AS s
    WHERE s.id = plays.id AND s.liken_at < 0);
COMMIT;
```

The last `WHERE` leaves a row alone when it has the same contents
already, so that only real changes travel to the other nodes. The exception is
a [doubtful row](https://liken.sh/sqlite/docs/guides/damaged-copy/#what-happens-to-a-damaged-row):
writing the same contents again confirms them. A row that
was created after the backup stays. Delete such rows yourself when they
should go.

For a large table, copy some thousand rows in each transaction, because
a write transaction blocks the other writers on that node.

Stop the programs that write to the same rows first. Run the statements
on one node only. When a program needs the result on all nodes before it
goes on, [wait until the write is safe](https://liken.sh/sqlite/docs/guides/safe-writes/).

The `sqlite3` shell understands the `file:` name in the `ATTACH`. In
another program, turn on URI file names for the connection first, such
as with `uri=True` in Python.

## Restore the whole database

To go back to the state of the backup, use a new `Database`, so that the
rows that were written since then do not mix with it:

1. Declare a second `Database`, such as `progress-restored`, with the
   `status.schema` of the first one.
2. Copy the rows of each table into it, as above.
3. Change the `database` attribute in the pods of your program to the
   new name.
4. Delete the old `Database` when you no longer need it.

After the loss of a whole cluster, do the same with the first `Database`
in the new cluster. The manifests of the `Database` objects belong in
your repository, or in a backup of the cluster's API objects.

An existing SQLite file from another program is imported in the same
way: declare a `Database` with
[a schema that the operator accepts](https://liken.sh/sqlite/docs/guides/change-the-schema/#what-a-schema-can-have),
and copy the rows.

## A database that was deleted

A `Database` that is deleted while pods use it stays in `Terminating`
until the last of them is gone, and works for them until then. A deletion
cannot be taken back, so make a [backup](#back-up-to-your-workstation)
while they run.

After that, each agent keeps the files of its copy for at least 30 days, on
the disk of the node. Only the time in which the agent runs counts, so the
files stay longer on a node that was off. The agent saves the time in
`kept.json`, next to `kept/`. A new `Database` with the same name is
another one, and starts empty. To get the old rows:

1. Find a node that had a copy, and look for the directory
   `kept/<time>.<uid>.deleted` in the directory of the operator. This is
   `/var/lib/liken/pod-storage/sqlite` unless you chose another one.
   `<time>` is when it was deleted, in seconds since 1970.
2. Copy the whole directory out of the node, for example with a pod that
   mounts it as a read-only `hostPath`. Take `database.sqlite` and the
   files `-wal` and `-shm` next to it. Leave the original alone.
3. Open the copy with a SQLite program, which reads the log, and make
   one file of it with `VACUUM INTO`.
4. Declare the `Database` again, and copy the rows into it.

Other nodes can have edits that the first one did not have. Repeat the
steps with the copy of another node when you are not sure, and compare.

The copy that you
[removed from one node](https://liken.sh/sqlite/docs/guides/place-the-copies/#remove-a-copy-from-a-node-that-stays)
is in `kept/<time>.<uid>.removed`.

When a backup tool for clusters restores the `Database` object with the
same UID while the files are there, the agents take up the kept files again.
Most such tools create a new UID.

## Restore the disk of a node

A disk image of one node contains old copies. Restore it while the machine is
off, and then start the machine as after a power cut. An agent gives each
copy a new `site` after every boot, so an old copy does no harm, and it takes
the newer rows from the other nodes.

Edits that only the replaced disk had are lost. So check
[`SafeToRemove`](https://liken.sh/sqlite/docs/guides/place-the-copies/#before-you-erase-or-remove-a-disk)
first, when the old disk still works.

The image can have rows whose checksum the agent had not computed yet. They go back
into use as they are, and nothing shows whether their contents are damaged.

These ways bring an old file back with no boot, and the agent can miss it:

- a snapshot of a running virtual machine that is restored with its memory
- files that somebody copies by hand into the
  [directory of the copies](https://liken.sh/sqlite/docs/guides/install/#choose-the-directory-of-the-copies),
  while the agent or a program runs
- a restored disk of a node that is itself a container, as in `kind` or `k3d`,
  because a container that starts again is not a boot of the kernel

Do not use them. When a backup tool offers a snapshot with the memory of the
machine, restore only its disk, and boot the machine. To get old contents back from
a file, do not copy the file into the directory, but
[copy its rows](#copy-the-rows-into-a-database).

You can also start with no old copy. Before the machine boots, delete the
directory `copies` in the directory of the copies on the restored disk. The
agent then makes a new copy, also on a durable node, and the other nodes fill
it. Edits that only the image had are lost by this, so do it when other nodes
have a copy.

### An old file came back while the node runs

The node then uses the numbers of some edits a second time. Edits that its
programs write from now on can be lost on every node, even after a durable
answer and without a record. So can earlier edits that the old file lacks, when a
program on this node writes the same row again. When the agent or another node
notices it, the copy gets a new `site` and the `Event`
[`WentBack`](https://liken.sh/sqlite/docs/guides/damaged-copy/#the-other-events-of-a-databasecopy).
Do not wait for that, because it does not always come. Replace the copy with a
new one:

1. Stop the programs on the node that write to the database, for example with
   `kubectl drain`.
2. If the node matches `spec.durable.nodeSelector`, remove its label, and wait
   until the `Database` is `Ready`. With exactly `copies` labeled nodes, label
   another one first. Without this step, the agent keeps the copy, and the
   `Event` `NodeIsDurable` says so.
3. Wait until the column `Safe` of the `DatabaseCopy` is `True`, and
   [delete the `DatabaseCopy`](https://liken.sh/sqlite/docs/guides/place-the-copies/#remove-a-copy-from-a-node-that-stays).
   Wait for the `Event` `CopyRemoved` on the `Database`.
4. Put the label back, and uncordon the node. The next pod that mounts the
   database makes a new copy, and the other nodes fill it.
5. Compare the rows that the programs on this node wrote since the old file
   was made with what the programs know, and write the missing ones again.

If `Safe` does not become `True`, or no selector is set and every node is a
durable one, power the machine off. Delete the directory `copies/<uid>` on its
disk, where `<uid>` is the `metadata.uid` of the `Database`, and start the
machine. For durable answers, this counts as a failed disk, and the edits that
only this copy had are lost.
