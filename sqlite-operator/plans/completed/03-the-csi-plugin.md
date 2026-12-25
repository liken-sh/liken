# 03, The CSI plugin

Proposed and built on 2026-12-24. The lab mount and drain drills
have not run.

## A directory for one pod

[The design](../00-design.md) lets a pod open a local SQLite file.
The agent owns the copy and knows when it is safe to open. Only the
plugin needs mount privileges. Both use `/var/lib/sqlite-operator`.
They exchange JSON over `/run/sqlite-operator/mounts.sock` in a
private emptyDir. Each body is limited to 16 KiB. The agent sets
header limits on the HTTP server and honors request cancellation.

The driver `sqlite.liken.sh` needs `Ephemeral`, `podInfoOnMount`
and no attach. The plugin listens on `/csi/csi.sock` and needs
bidirectional mount propagation at `/var/lib/kubelet/pods`. It
needs permission to get its Node and create and patch Events.

The kubelet supplies the pod name, UID and namespace. The plugin
checks the UID against the target path. A pod can specify `database`
and an optional `waitForData` duration. POST `/v1/mount` asks the
agent for that Database in that namespace. A retry gets the time
left until the original data deadline, rounded up to whole seconds.
An agent outage returns `Unavailable` so the kubelet retries. A
Warning Event on the pod says where to look.

The plugin checks the returned directory against `copies/<Database UID>`
and opens the source and target without following links. A detached
bind lets Linux apply nosuid, nodev, noexec and any read-only
restriction before a pod can see it. A bind followed by a remount
would briefly give a reader write access. Calls for different
targets can proceed together. An overlapping publish at the same
target gets `Aborted`. A later retry checks the device, inode and
flags of the mount before reusing the record.

## Keeping the log open

A bind survives a plugin restart. The plugin saves a record for
each target under `mounts/` before attaching the directory. It
opens one connection per mounted copy and recovers those connections
before accepting kubelet calls. It sets `SQLITE_FCNTL_PERSIST_WAL` and
`SQLITE_DBCONFIG_NO_CKPT_ON_CLOSE` before it reads anything, because its
connection can be the last one that closes. SQLite would then move the log into
the database and delete it, and with a damaged file that loses edits. Then it
finishes a read of the schema version. An unused connection
can leave the log unopened. A read transaction left open can
prevent a checkpoint from finishing.

The process tests start a writer with log persistence deliberately
off. Once the plugin holds the log, the writer closes normally or
is killed. A separate reader opens the file and reads a committed
row in each case. The restart test stops the writer after recovery
and before another CSI call. A truncating checkpoint also succeeds
while the plugin holds the log.

For the read-only check, the tests set the directory to 0555 and
the database, -wal and -shm files to 0444. In a separate process
`modernc.org/sqlite` reads the row with `mode=ro`, without
`immutable`, which would ignore ongoing changes. This ran as a
non-root user. The same experiment with `ncruces/go-sqlite3`
v0.39.0 and `OPEN_READONLY` failed to open the database with
non-writable sidecars. A read-only application needs a library
that supports that case. The plugin opens the writable host copy.

## Leaving a node

The plugin records a four-minute deadline before unmount so that a
crash immediately after unmount cannot reset the wait. Then it reads
the Node once. A watch could be stale or still starting. If the read
fails or takes five seconds, the edits stay on disk. Only a cordoned
node asks for POST `/v1/release`. The saved UID suffices even if a
force deletion removed the Pod or the Database has gone away.
A cordon alone cannot tell whether a particular pod was evicted.

The release continues across an RPC timeout. Retries join the
same wait and a restart resumes it with the remaining time.
The plugin returns success after release, agent failure or expiry.
A damaged record or a full disk that prevents saving the deadline
skips the wait. None of these outcomes proves the disk is safe to
remove. Check `SafeToRemove` on the DatabaseCopy.

Fake-clock tests cover concurrent volumes, RPC expiry, a restart
halfway through release, early confirmation and an unavailable
API server. The lab still needs to check propagation and flags on
a real bind, read the live log through that bind, and drain with a
peer offline. A force deletion can remove the Pod from the API
before the kubelet has finished unmounting it.
