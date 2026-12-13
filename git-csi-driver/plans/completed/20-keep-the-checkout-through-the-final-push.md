# 20, Keep the checkout through the final push

Proposed and built on 2026-12-13.

The repository sweep and the reclaim policy answer different
questions. The sweep checks whether any volume uses a repository
or ref. Reclaim checks whether a deleted PersistentVolume lets the
node remove one checkout. Both can mistake a volume for unused
while the node stages it. Reclaim can also remove the files while
the last push waits for the repository lock.

The node reserves a handle for each stage, publish, unpublish and
unstage. The sweep counts the repository and ref as in use from the
start of checkout through registration. A second CSI call that needs
the same directory gets `Aborted` and can retry. The watch saves a
delete with its policy even if the first checkout has yet to create
the directory. When the call finishes, the node checks for another
PersistentVolume with that handle before removing the tree.

Holding the repository lock through a bind would block every other
volume of the repository. A sweep can also hold that lock while it
waits for the node to stop a watcher. Cancelling the watcher has to
interrupt its wait for the lock so that unpublish can finish.

The node builds the first writeable checkout under a temporary name.
`git init` writes `HEAD` before the checkout has any files, and a
damaged checkout can lose its index. Neither tells us whether a pod
has written to the tree. The rename after checkout distinguishes a
tree the node can discard on retry from one a pod may have used.
For volumes from earlier drivers the node can retry an empty tree
left by `git init` when it has neither refs nor an index.

## What the tests showed

Tests delivered a delete during the first stage, a restage, a failed
restage and the last push. The last write reached the forge before
the node removed the tree. A sweep during a bind kept both refs of
a shared repository. A change to `Retain` preserved an unsaved edit
even after the tree lost its index.

In the QEMU lab two readers kept following the same volume across
a driver restart. Two writers pushed to the same repository, and
after a conflict the writer returned to the original branch when
the forge merged its side branch. After a fresh install on blank
disks, the pod read the last write from the forge. The driver also
restored a file with mode `0600` and an empty directory.
