---
name: writeable
description: "Give an application a git repository as a writeable volume that the driver commits and pushes, all of it or only its paths. Use when an application writes files that must go into git, when upstream moves, when several writers share one repository, when a write outside the paths is skipped, or to restore a volume."
---

This skill is the guide at https://liken.sh/git/docs/guides/writeable/, emitted for agents. Before the first command that reaches a cluster, run `kubectl config current-context` and confirm that it names the cluster the person means. A `liken` command that takes a deployment directory reaches that directory's cluster, whatever the context is.

# Give an application a repository to write

A writeable volume lets an application keep its files in a git
repository. It takes three objects: a `PersistentVolume` that names the
repository, a `PersistentVolumeClaim` that binds it, and a
`VolumeAttributesClass` that sets how the driver commits and pushes. The
application sees a plain directory and writes to it as usual. The driver
commits what the application wrote and pushes the commits.

## The volume

The `PersistentVolume` sets the repository, the ref, and the
credentials. Its `csi` block cannot change after you create it, so the
settings that you may want to change later go in the class, below.

```yaml
apiVersion: v1
kind: PersistentVolume
metadata:
  name: homeassistant-config
spec:
  capacity: {storage: 1Gi}
  accessModes: [ReadWriteOncePod]
  persistentVolumeReclaimPolicy: Retain
  csi:
    driver: git.liken.sh
    volumeHandle: homeassistant-config
    volumeAttributes:
      url: git@code.example.com:home/homeassistant.git
      ref: main
    nodeStageSecretRef:
      name: homeassistant-deploy-key
      namespace: home
    nodePublishSecretRef:
      name: homeassistant-deploy-key
      namespace: home
```

The Kubernetes API requires `capacity`, and the driver ignores it.
With `Retain`, the node keeps its work tree when you delete the
`PersistentVolume`. With `Delete`, the node removes it. [Work trees the
node keeps](#work-trees-the-node-keeps) says when to choose each. The
access mode must be `ReadWriteOncePod`. The driver refuses
`ReadWriteOnce`, because it lets two pods on one node write the same
tree.

A private repository needs the same `Secret` in both references.
[The credential](#the-credential) gives the reason.

## The claim

The claim names the volume in `volumeName`. Until the claim also names
a class, the volume is unarmed: the driver watches the tree and reports
what it would commit, and commits nothing. Add the repository's
`.gitignore` now, before the first commit can include a token or a
database.

```yaml
apiVersion: v1
kind: PersistentVolumeClaim
metadata:
  name: config
  namespace: home
spec:
  volumeName: homeassistant-config
  accessModes: [ReadWriteOncePod]
  resources: {requests: {storage: 1Gi}}
```

Mount the claim in the application's pod like any other claim. Set
`strategy: Recreate` on a `Deployment`. A rolling update starts the new
pod before it stops the old one, and `ReadWriteOncePod` does not let
the new pod start while the old pod uses the claim, so the update never
finishes.

## The class

A `VolumeAttributesClass` sets the commit and push policy of a volume.
Name it in the claim to arm the volume: an armed volume is one that
the driver commits and pushes. Because the claim's class is
mutable, you can change the policy without restarting the application.

```yaml
apiVersion: storage.k8s.io/v1
kind: VolumeAttributesClass
metadata:
  name: config-eager
driverName: git.liken.sh
parameters:
  push.quiesce: 30s
  push.maxLatency: 5m
  commit.maxFileSize: 1Mi
  commit.author: Home Assistant <homeassistant@home.example>
  ignore: ".storage/,*.db*,*.log"
```

```console
kubectl patch pvc config -n home -p '{"spec":{"volumeAttributesClassName":"config-eager"}}'
```

Set the class after the claim is bound. Kubernetes binds a claim to a
static volume only when both name the same class. So a claim that names
a class before it binds needs the same `volumeAttributesClassName` on
the `PersistentVolume`. A claim that is already bound accepts a class
change without that.

The [class reference](https://liken.sh/git/docs/reference/classes/) lists every parameter,
its values, and its default.

## The credential

The kubelet reads the volume's `Secret` and sends it to the driver. The
stage call sends `nodeStageSecretRef`, and the driver fetches the ref
with it before the pod starts. Each publish call sends
`nodePublishSecretRef`, and the kubelet calls publish again for every
mounted volume on each pod sync, about once a minute. The driver keeps
the credential in memory and writes it to a file on the node only while
a git command runs.

So after the driver restarts, for example in an upgrade, it has no
credential until the next publish call. Then it pushes the commits in
the tree, and the application does not restart. Until then, the
volume's report and the gauge `git_csi_volume_abnormal` show that the
volume is waiting for its credential.

A rotated `Secret` reaches the driver at the next publish call, and the
driver pushes every unpushed commit with the new key at once, instead
of waiting for the next timed push. The driver refuses a publish whose
`Secret` differs from the stage's, and posts `GitVolumeRefused`, because
one volume cannot use two credentials.

A `PersistentVolume` that has `nodeStageSecretRef` and no
`nodePublishSecretRef` works until the driver restarts. After that, the
driver cannot push for it until the pod is deleted and started again.
The driver posts `GitVolumeNoPublishSecret` on the pod and the claim
when it publishes such a volume. The `csi` block cannot change, so
replace the `PersistentVolume`, and do it before you upgrade the
driver, because an upgrade restarts it:

1. Scale the application to zero. The driver pushes the commits in the
   tree when the pod stops.
2. Delete the claim and then the `PersistentVolume`. With
   `persistentVolumeReclaimPolicy: Retain`, the repository and the
   node's work tree are kept.
3. Create the `PersistentVolume` again with the same `volumeHandle` and
   both references, and create the claim again.
4. Scale the application up. When the pod runs on the same node, the
   stage starts from the work tree that the node kept.

If the driver has already restarted, it has no credential at step 1,
so it cannot push when the pod stops, and it posts
`GitVolumePushFailed`. The commits stay in the node's work tree until
the volume is staged on the same node again.

## What happens after a write

The driver waits until the tree has had no writes for `push.quiesce`.
Then it commits every changed path that is not ignored and not larger
than `commit.maxFileSize`. It pushes when `push.quiesce` passes with no
new write, when the oldest unpushed commit is older than
`push.maxLatency`, and when the pod stops. A write made while the driver
was not running, for example during an upgrade, produces no file event
for the driver to see. So the driver also starts the wait for
`push.quiesce` when it starts to watch the tree, and commits that write
when the wait ends.

The driver records file modes, owners, and empty directories on a ref of
its own, `refs/git-csi/metadata`. That ref is not part of the tree and
does not show in the forge's file view.

## Part of a repository

Set `paths` on the `PersistentVolume` to check out only some
directories and files of the repository. The driver then uses git's
sparse checkout, so the node writes only the files of those entries,
and the driver commits only changes inside them:

```yaml
    volumeAttributes:
      url: git@code.example.com:home/configuration.git
      ref: main
      paths: assistant/configuration
```

Each entry keeps its place in the repository, so this volume's root
contains `assistant/configuration/`. To mount that directory at the
container's `mountPath`, also set `subPath` on the `volumeMount`.
[Give many applications one repository](https://liken.sh/git/docs/guides/one-repository-many-apps/)
uses both. The [attributes
reference](https://liken.sh/git/docs/reference/attributes/#the-paths-attribute) has the
rules for an entry and the values that the driver refuses.

When upstream moves, the driver writes into the tree only the upstream
changes inside the entries, at stage and after a rejected push. A
commit that changes files outside the entries changes no file in the
tree.

### Writes outside the paths

A pod that mounts the root of the volume can write a file outside the
entries. The driver never commits such a file, and the file stays in
the node's work tree only. It is not a pending change, so it does not
count in `git_csi_pending_paths`. It does not delay a commit either,
because only a write inside the entries starts the wait for
`push.quiesce` again. So a pod that writes a log outside its paths all
the time still commits.

The first time the pod writes each such file, the driver posts a
`GitVolumeFileSkipped` warning on the pod and the claim. The file
counts in `git_csi_skipped_files` while it stays in the tree, and it
does not make the volume abnormal. The driver sees these writes only
through its inotify watch of the tree. For a write that the watch did
not see, such as a write made while the driver was not running, the
driver posts no event and counts no file. When the pod deletes the
file and writes it again, the driver posts the event again.

### An entry that the repository lacks

A writeable volume stages when its commit has no file or directory at
an entry, and checks out nothing for that entry. A new application
has no directory in the repository until its first commit. The pod
creates the directory when it writes, or the kubelet creates it for a
`subPath` mount, and the driver commits the files that the pod writes
in it. A pod that deletes every file of its entry commits the deletes,
and its next stage still succeeds.

### Other paths for a kept work tree

The `csi` block of a `PersistentVolume` cannot change, so you change
the `paths` of a volume by creating its `PersistentVolume` again.
Scale the application to zero, delete the claim and the
`PersistentVolume`, and create both again with the same
`volumeHandle` and the new `paths`. Under `Retain`, the node keeps the
work tree, and the next stage on that node changes the tree to the
new entries. On a node with no work tree, the stage clones as usual.

At that stage, the driver compares the new entries with the entries
that the tree checks out. When the tree has no uncommitted change
inside the old entries, the driver checks out the files of the new
entries and removes the files of the old entries. When it has one, the
driver leaves the tree as it is and refuses the stage with
`FailedPrecondition`, because under the new paths it would never
commit that change. The kubelet shows the message, with both lists of
entries and the number of uncommitted paths, in a `FailedMount` event
on the pod. To keep the change, create the `PersistentVolume` again
with the old `paths`, start the pod with a class on the claim, and
wait until `git_csi_pending_paths` and `git_csi_unpushed_commits` are
0. Then change the `paths`.

## When upstream moves

The driver brings in upstream commits at stage, before the pod starts.
While the pod runs, it changes the tree's files only after a rejected
push, described after this list. At stage, the driver compares the tree
with the ref:

- **Behind.** The tree has no commits that upstream lacks, and upstream
  has new commits. The driver updates the tree to upstream.
- **Ahead.** The tree has commits that upstream lacks. Nothing changes,
  and the next push sends the commits.
- **Diverged.** Both have commits that the other lacks. The driver
  rebases the tree's commits onto upstream. When the rebase conflicts,
  the driver aborts it and moves the volume to a side branch.

Before a reset or rebase at stage, the driver runs `git status`. If
the command fails, the driver leaves the tree in place and fails the
stage. The kubelet retries. Check the pod's events for the Git error.

If Git reports uncommitted changes in the volume's paths, the pod can
start with those files. The driver defers the update and reports
`GitVolumeUpstreamMoved` on the claim. The gauge
`git_csi_volume_abnormal` rises to 1. This check covers only changes
Git reports. It misses changes to ownership and empty directories.

When another writer advances the ref before a push, the driver fetches
the new commits and rebases in a scratch copy of the tree. It applies
the changes to the mounted tree and tries the push again. It repeats
this up to three times. A successful push after a rebase posts
`GitVolumeRebased` on the claim.

If the connection drops, the forge refuses the push by policy, or Git
cannot finish the retry, the driver keeps the commits on the node.
Check `GitVolumePushFailed` on the claim for the cause. The driver
fetches again before the next push to the ref. If the forge refused
the push, check the branch rules before retrying.

The driver switches to `<ref>.<volumeHandle>` if the ref keeps moving
through all three retries, the rebase conflicts, or applying the rebase
would overwrite a file the application changed.
Every push goes to that branch until a person merges it into the ref on
the forge. The driver keeps committing. The events and the log name
both branches.

After the merge, the driver checks for a return to the ref at the
next push or stage. If Git reports uncommitted changes at stage, the
volume stays on its side branch. Look for `GitVolumeHealed` on the
claim to confirm that the volume has returned to its ref.

## Many writers on one repository

One repository can hold the configuration of many applications. Each
application has its own writeable volume, which checks out only the
application's directory with `paths` and mounts it with `subPath`. [Give many applications one
repository](https://liken.sh/git/docs/guides/one-repository-many-apps/) has the manifests and the
rules.

## Restore

To restore a volume, delete the claim, create a `PersistentVolume` with
the same URL, and bind a new claim to it. The pod starts on any node
from the last push, and the driver restores the file modes and empty
directories from `refs/git-csi/metadata`.

## Work trees the node keeps

The driver builds the first checkout in a temporary directory. It
records the final path in Git before it moves the checkout there.
If either step fails, the kubelet can retry the stage.
If the driver finds a damaged checkout that might hold application
writes, it leaves the files in place and fails the stage. Check the
pod's events and preserve the local files before repairing the tree.

The work tree stays on the node after the pod stops, so the next stage
on the same node does not clone the repository again. When you delete
the volume, the `persistentVolumeReclaimPolicy` of the `PersistentVolume`
decides what happens to the tree on each node that staged it. A
`PersistentVolume` that you create has `Retain` unless you set another
policy.

- **`Retain`** keeps each tree. A new `PersistentVolume` with the same
  `volumeHandle` stages from the tree on the same node, and its next
  push sends any commit that the last unstage could not push.
  [Restore](#restore) and [the credential](#the-credential) depend on
  this. Before removing a tree, the driver asks the API server for a
  volume with the same handle, and checks again for a change from
  `Delete` to `Retain`.
- **`Delete`** removes each tree, including any commit in it that no
  push sent. When you delete the claim, the `external-provisioner`
  deletes the released `PersistentVolume`, and the node plugin on each
  node removes its own tree. If the deletion arrives during staging,
  the driver waits for the stage to fail or for the volume to unstage
  and finish its final push. You can also delete the `PersistentVolume`
  first. A node plugin that is down at that time removes its tree when
  it starts again. A node plugin that cannot confirm with the API server
  that the `PersistentVolume` is gone keeps its tree, logs a warning,
  and tries again within an hour.

To keep the trees of a volume that has `Delete`, change its policy to
`Retain`, and wait until every node that staged the volume has recorded
the change before you delete anything. A node that has not seen `Retain`
when the `PersistentVolume` goes away still removes its tree. That can
happen while its node plugin is down or has lost its connection to the
API server. Each node plugin logs a line when it records a policy:

```sh
kubectl --namespace liken-system logs --prefix --tail=-1 \
  --selector app=git-csi-driver-node --container driver \
  | grep "Recorded the reclaim policy"
```

On each of those nodes, the last line with the volume's handle has to
say `policy=Retain`. A node plugin also logs the policies that it has
recorded each time it starts, so the pod of a plugin that restarted or
was replaced has a line too.

A node keeps a tree when it cannot tell that `Delete` belongs to the
volume that wrote it. This can happen when two `PersistentVolume`s have
the same `volumeHandle`, or when the API server doesn't answer from the
stage of a volume to its unstage. The tree then stays after the volumes
with that handle are deleted. To remove such a tree,
stage a `PersistentVolume` with that handle and `Delete` on the node,
and delete it again.

The driver never deletes the remote repository, under either policy.
The pod's unstage pushes before the volume leaves the node, so `Delete`
loses only a commit whose push failed. The node plugin's log names each
tree that it removes, and says whether the tree held an unpushed commit
or a side branch.

So that the node's store does not grow with every ref a volume once
used, the driver cleans it once an hour and after each tree that it
removes. It also deletes any files that an earlier removal left behind.
A volume counts as using its repository and ref as soon
as staging or an inline mount starts. The driver deletes the refs
under `refs/git-csi/` that no volume uses,
removes each bare repository that no volume and no work tree uses, and
runs `git gc --auto` in each bare repository that remains. When the driver
cannot read the volumes in its store, it cannot tell which repository a
work tree uses, so it deletes nothing, logs a warning, and tries again
at the next cleaning.

## What the driver does not serve

A volume is a checkout of one ref of one repository. The directory of a
submodule is empty, and a Git LFS file appears as its pointer file, not
as the content that the pointer names. A writeable volume does not
accept `depth`.

## What the driver reports

The events on the pod and on the claim use these reasons:
`GitVolumeArmed`, `GitVolumeUnarmed`, `GitVolumePending`,
`GitVolumePushed`, `GitVolumePushFailed`, `GitVolumeFileSkipped`,
`GitVolumeRebased`, `GitVolumeDiverged`, `GitVolumeHealed`,
`GitVolumeNoPublishSecret`, `GitVolumeUpstreamMoved`,
`GitVolumeRefDeleted`, and `GitVolumeRefused`. The node plugin's `/metrics` listener exports
`git_csi_volume_abnormal`, which is 1 while anything is wrong with a
volume, labeled with the namespace and the volume. It also exports
`git_csi_armed`, `git_csi_pending_paths`, `git_csi_unpushed_commits`,
`git_csi_last_push_timestamp_seconds`, `git_csi_push_failures_total`,
`git_csi_skipped_files`, and `git_csi_diverged`, each labeled with the
namespace and the claim.
