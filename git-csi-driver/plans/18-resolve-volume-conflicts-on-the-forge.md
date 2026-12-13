# 18, Resolve volume conflicts on the forge

Proposed on 2026-12-13. The forge workflow is still open.

One writer adds `secret.yaml` with mode `0600`. The next writer
rebases and pushes a record that omits its mode. The mounted file
still has mode `0600`, but a fresh checkout restores it with the
default permissions. The
[reproduction](open-problems/a-rebased-metadata-record-leaves-out-the-other-writers-files.md)
covers a full checkout. The same bug affects writers whose sparse
checkouts overlap.

The driver will combine independent changes to permissions, owners
and empty directories. When two writers disagree, a person will
resolve the conflict on the forge while the pod keeps writing.

## Merge the recorded changes

At stage and after a rejected push, the driver will keep the volume's
file and metadata commits intact and fetch upstream into separate
refs. It will retain the pair of commits the volume started from
as the base for a three-way merge, even when only the shared
`refs/git-csi/metadata` moved. If two writers both saw that ref
absent and created independent first records, their common base
will be empty. A failed fetch or a missing history the driver
previously recorded will stop the attempt.

The driver will rebase files in a scratch tree as in
[`git-csi-driver` plan 09](completed/09-rebase-before-push.md).
Alongside that rebase it will compare the base, upstream and volume
records for each path. Outside the volume's `paths` it will keep
upstream's records unchanged. Inside them, or throughout a full
checkout, it will apply these rules.

- For a path present in the corresponding Git tree, an omitted
  record means checkout defaults, including the executable bit and
  the driver's user and group. Returning to defaults counts as a
  change. A directory record can describe an empty directory that
  Git omits entirely.
- For each of mode, UID and GID, take a change on one side or the
  same change on both. A new mode and a new owner will combine.
  Different changes to one field will need a decision.
- Take an uncontested deletion or change of type. If the other
  writer changed metadata on the old object, ask before dropping
  it. Check the decision against the final file tree. Never apply
  the old object's attributes to its replacement or follow a
  symlink. Resolve the presence of an empty directory in the
  record itself.

A rescan of the mounted tree after rebase would mix later writes
into the result and miss upstream changes to metadata on files Git
never rewrote. The driver will commit the merged record with both
histories as parents when they diverge. It will apply the result
inside the checkout, including changes to metadata alone, removals
and returns to defaults. A fresh restore will see the same result.

## Keep both versions on the forge

While the volume is diverged, the driver will push its files
to `<ref>.<volumeHandle>` and its record to a separate ref,
`refs/git-csi/side/<volumeHandle>/metadata`. It will leave the
shared record alone. The `GitVolumeDiverged` warning on the claim
and pod will name the affected branches and say which steps remain.
For a permissions conflict it will name the path and both proposed
values. While the conflict lasts, the volume's health message will
keep the branch names available after the warning expires.

- For files, merge the file side branch into the application branch
  on the forge as today. Upstream must contain the commit that
  caused the conflict. A squash or deletion alone won't count.
  From the last side commit that upstream contains, the driver
  will replay later commits, even those already pushed to the side
  branch. Only another conflict will require a second merge.
- For metadata, edit `conflicts.yaml` and commit directly to the
  temporary branch `git-csi/resolve/<volumeHandle>`. Never merge
  this branch into the application. If the files rebase cleanly,
  the driver will replay them itself. No file merge will be needed.
- When both conflict, complete both steps. The driver will check
  the merged files before accepting the metadata choices.

Only a metadata conflict will create a resolution branch. It will
have its own history, separate from the application. Its `README.md`
will identify the volume and application branch, explain the steps
and link to the conflict guide. The forge's editor will suffice.
A dedicated CLI would require installing another tool to edit a
few values.

The driver will leave each `resolved` value null. For example, a
person could choose a third mode for a file.

```yaml
conflicts:
  - path: settings.yaml
    field: mode
    base: "0644"
    upstream: "0600"
    volume: "0640"
    resolved: "0660"
```

Only `resolved` may change for each requested path and field.
Modes will be quoted octal permissions from `"0000"` through
`"0777"`. Both `uid` and `gid` will accept any valid numeric
Linux ID. If a chosen mode changes the executable bit, the
driver will also commit that bit to the file branch so Git will
see a clean checkout. For a deletion or change of type the choice
will identify the surviving kind or `absent`. Restoring file
contents will require a file commit.

The driver will reject missing, extra or duplicate pairs of path
and field, unsafe paths or paths outside the volume's scope,
changed inputs, invalid values and incomplete answers. A warning
`Event` will name the branch, offending entry and correction.

The driver will retain the commits behind the request and recompute
the conflicts from those histories and the latest tips. It will
never trust the inputs printed in YAML. If the pod or upstream
changes a disputed value or path kind, the driver will refresh the
request in a descendant commit, keeping answers for unchanged
conflicts. Unrelated writes won't invalidate an answer or produce
another request. A concurrent edit will require fetching the new
tip before updating the branch.

## Return to the application branch

The driver will persist the bases, outstanding requests, side refs
and last acknowledged file and metadata commits for each volume.
It will reload them before starting the watcher after a restart.
Each history will advance its base only when the volume has
integrated the corresponding upstream changes. A metadata commit
alone will qualify for the usual push policy and final push.
`metadata: false` will keep recording off. A push to a side ref
will acknowledge only that destination.

At the next push or stage, the driver will check for a resolution
even with no new file commits. An idle volume can be unstaged and
staged again. The driver won't poll the forge. It will rebase any
later commits and check for new conflicts before returning.

At stage, the driver already defers a rewrite when Git reports
uncommitted changes, including after a side branch merges.
If `git status` fails, staging fails so the kubelet can retry.
The forge workflow must extend that protection
to metadata changes Git cannot see and to writes during resolution.

In a local Git test on 2026-12-13, a push advanced `main` alone
when the remote rejected stale metadata. With `git push --atomic`
neither ref moved. The driver will require an atomic push when
both refs change and condition each update on the expected tip.
It will create side refs and the temporary branch only if absent,
refusing to take over an unrelated branch. If the forge lacks
atomic pushes, the driver will keep the commits locally and
post `GitVolumePushFailed`.

The driver already keeps commits pending when a push retry loses
its connection or Git cannot complete the retry. It fetches again
before the next push to the ref. The forge workflow must check both
histories before acknowledging an uncertain push.

Before cleanup the driver will verify publication of both histories
and recheck all side and resolution tips. If one moved, it will
reconcile again. It will guard each deletion with the expected tip
in case a writer raced that check. It will report cleanup failures
separately. Only after applying the result and accounting for every
write will it report `GitVolumeHealed` and resume ordinary pushes.

## How we will verify it

We will restore the failing test from the open problem and repeat
it inside overlapping `paths`. Tests with local Git repositories
will cover concurrent first records, disjoint paths, independent
fields, defaults, setting and clearing the executable bit, deletions,
type changes and empty directories. We will test invalid and stale
answers, writes during resolution, dirty trees, interrupted pushes,
restart and races during cleanup. We will run `make test` in
`git-csi-driver`.

The guide “Resolve volume conflicts on the forge” will generate
the `resolve-conflicts` skill. It will start from the claim's
`Event`s and cover conflicts in files, metadata or both. It will
explain how to preserve uncommitted writes, retry rejected pushes,
correct invalid answers and verify the result.

In `lab/` we will use two writers and a Git client against
`git daemon` to reproduce the commits a forge editor would make.
We will exercise both push and idle restage, then check the refs,
`Event`s, `git_csi_diverged` and a fresh restore of files and
metadata. We will check the editing steps separately in a forge's
web interface.
