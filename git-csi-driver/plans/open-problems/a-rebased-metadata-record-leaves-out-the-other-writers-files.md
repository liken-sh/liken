# A rebased metadata record leaves out the other writer's files

Open bug, recorded on 2026-11-18. A review of the comments against the
code found it, and a unit test reproduced it on 2026-11-19.

Since [plan 17](../completed/17-a-volume-checks-out-only-its-paths.md)
on 2026-11-21, a volume with `paths` keeps the remote's metadata
outside those paths. The problem remains for a full checkout and
for changes that another writer makes inside the volume's paths.

After a rejected push, `rebaseAndRetry` in `push.go` rebases the
volume's commits onto the remote's ref and then calls
`reparentMetadata` in `metadata.go`. For a full checkout it commits
the volume's own record tree again, with the remote's record commit
as its parent. For a sparse checkout, `mergeRemoteMetadata` keeps
the volume's own records inside its paths.

The volume's record lists the tree as it was when the driver last
committed, before the rebase. The rebase adds the other writer's
commits, and `restoreChangedMetadata` in `reconcile.go` sets their
modes in the checkout from the remote's record. The record that the
push then sends still describes the checked-out paths as they were
before the rebase. A file the other writer added there with mode
`0600` has no line in it, and a mode the other writer changed has
the volume's old value.

`recordMetadata` walks the tree again at the next commit and writes a
correct record. Until then, a stage on another node replays the
pushed record, and that file gets the default mode of a checkout.

## The reproduction

A test gave an armed volume a commit and a metadata record, then
pushed a commit that adds `secret.yaml` to the remote, with a record
that gives the file the mode `0600`. Then the volume pushed: the
remote refused the first push, and the retry rebased and pushed. The
test wanted the remote's record to keep the line for `secret.yaml`,
and failed with:

```
the remote's record after the rebase is "0664 1000 1000 a.txt\n0600 1000 1000 one.yaml\n", want the line "0600 1000 1000 secret.yaml" that the other writer recorded
```

The record lists empty directories and paths with a non-default
mode or owner (`walkTreeMetadata` in `metadata.go`).

The test is not in the tree, because a failing test cannot land on
`main`.

## What a fix has to decide

After a rebase, should the driver record the modes again from the
checkout, or merge the other writer's record into its own?

Whether `reparentMetadata` walks the rebased checkout with
`walkTreeMetadata` in place of reusing the old record tree, or merges
the remote's entries for the changed paths into the volume's record.
