---
name: upgrade-from-corrosion
description: "Upgrade library-operator from release 2026.12.25-002 or an older one, which keep the catalog and the watch history in Corrosion, to a release that keeps both in Databases of sqlite-operator: move the watch history first, change the fields of the Catalog, wait until the catalog has filled itself, and delete the old claims at the end. Use before upgrading from release 2026.12.25-002 or older, when a Catalog is not Ready with the reason ProgressNotImported, when nothing is recorded after an upgrade, when kubectl refuses spec.storage.size, spec.storage.replicas, or spec.libraries of a Catalog as an unknown field, or when deciding which old claims can go."
---

This skill is the guide at https://liken.sh/library/docs/guides/upgrade-from-corrosion/, emitted for agents. Before the first command that reaches a cluster, run `kubectl config current-context` and confirm that it names the cluster the person means. A `liken` command that takes a deployment directory reaches that directory's cluster, whatever the context is.

# Upgrade from a release with Corrosion

Up to release `2026.12.25-002`, `library-operator` kept the catalog and the
watch history in Corrosion. The releases after it keep both in two
`Database`s of [`sqlite-operator`](https://liken.sh/sqlite/). The catalog
fills itself again. The watch history does not, so you move it before the
upgrade.

**Go through release `2026.12.25-002` first.** It is the only release that
can move the watch history, because it has both stores and the commands
that copy and compare them. No later release can read the old store.

The commands use the `Catalog` `media` in the namespace `media`.

## 1. Move the watch history

1. [Install `sqlite-operator`](https://liken.sh/sqlite/docs/guides/install/).

2. Upgrade `library-operator` to release `2026.12.25-002`, and wait until
   each `Catalog` is `Ready`. From a release before `2026.12.03-001`, first
   follow [the two steps for mutual TLS](https://github.com/liken-sh/liken/blob/2026.12.25-002/library-operator/docs/content/docs/guides/catalog.md#upgrading-from-an-operator-without-mutual-tls).

3. Follow
   [the guide of that release](https://github.com/liken-sh/liken/blob/2026.12.25-002/library-operator/docs/content/docs/guides/progress-database.md)
   for each `Catalog`. **Name the `Database` `<catalog>-progress`**, as in
   `media-progress`. The next release uses this name and no other. Take
   its schema from
   [`progress.sql` of that release](https://github.com/liken-sh/liken/blob/2026.12.25-002/library-operator/corrosion/progress-schema/progress.sql),
   because the guide's own link names a file that has moved.

4. Check that the condition `ProgressInDatabase` is `True`:

        kubectl -n media wait catalog media --for=condition=ProgressInDatabase

5. [Back up the new `Database`](https://liken.sh/library/docs/guides/catalog/#back-up-the-watch-history),
   and keep the backup of the old store that you made in step 3.

If you do not need the old watch history, skip this part. See
[Start with an empty watch history](#start-with-an-empty-watch-history).

## 2. Change the Catalog

Change these fields in your manifest of the `Catalog`:

| Old field | What to do |
|---|---|
| `storage.replicas` | Write `storage.copies`. |
| `progress.replicas` | Write `progress.copies`. |
| `storage.size`, `storage.storageClassName`, `storage.claimName` | Remove them. |
| `progress.size`, `progress.storageClassName` | Remove them. |
| `libraries.storageClassName` | Remove it. |
| `screens.artCache.size` | Raise a value below `3Gi`, because the index of what is said in each video is on this claim now. |

[Choose the nodes](https://liken.sh/library/docs/guides/catalog/#choose-the-nodes) of the durable
copies with `storage.nodeSelector`. For a `Database` that you made
yourself, copy `copies`, `nodeSelector`, and `tolerations` from its
`spec.durable` to `progress` of the `Catalog`. The operator sets them from
there now.

In each `Library`, remove `spec.containers.catalog`. In your kustomization,
remove patches of the variables whose names start with `GOSSIP_`.

If your repository has the manifest of `media-progress`, take it out
without a delete of the object, because a delete takes the watch history
along. With Flux, first give the `Database` the annotation
`kustomize.toolkit.fluxcd.io/prune: disabled`, and wait until the cluster
has it.

## 3. Upgrade

Apply the new release and the changed `Catalog` together. The new
definition of the `Catalog` does not have the old fields, so `kubectl`
refuses a manifest that still has one. **Do not delete the `Catalog`** to
get there. The claim with the old watch history goes with it.

The operator then:

1. takes over `media-progress`, with its rows, and makes the `Database`
   `media-catalog`;
2. starts the pods `media-reporter` and `media-recorder`, and changes the
   screens;
3. deletes the pods of the old store. It deletes no claim.

Leave the annotation `library.liken.sh/progress-database` on the `Catalog`
until the end. This release ignores it, and you need it to go back.

**The catalog fills itself.** The operator starts a walk of each `Library`,
which reads the files on the volume and writes the catalog again. You do
nothing for it. Until the walks end, the screens show the part that is
there. The facts beside the media stay, so no provider is asked for them
again. This first walk posts nothing to `spec.webhooks`.

Each screen keeps the art that it scaled, and builds the index of what is
said in each video again.

    kubectl -n media get catalogs,libraries

The upgrade is complete when the `Catalog` is `Ready`, each `Library` has
its titles again, and a film that you started before has its place on a
screen. To compare the number of plays with the backup:

    kubectl liken sqlite query media-progress -n media "SELECT COUNT(*) FROM plays"

## `ProgressNotImported`

`Ready` of the `Catalog` is `False` with this reason when the claim
`<catalog>-progress` of the old store is there, and the `Database` has no
play. The operator then does not know whether you still want the old watch
history. Nothing is recorded in the meantime. The bus keeps marks and
recommendations, but the positions of films are lost. The catalog and the
screens work.

To bring the old watch history along, go back to release `2026.12.25-002`
with the old fields of the `Catalog`. The old store is still on its claim.
Then start with [part 1](#1-move-the-watch-history).

### Start with an empty watch history

**This deletes the old watch history for good.** Make a backup first, with
step 3 under "Move" in
[the guide of release `2026.12.25-002`](https://github.com/liken-sh/liken/blob/2026.12.25-002/library-operator/docs/content/docs/guides/progress-database.md).
It needs the old release, because it reads the store in the old pod. Then
delete the claim:

    kubectl -n media delete pvc media-progress

The recorder starts when the claim is gone.

## Go back

While the old claims are there, you can go back to release `2026.12.25-002`.
Apply it with the old fields of the `Catalog`. With the annotation
`library.liken.sh/progress-database`, it goes on in the same `Database`, and
no play is lost. Its catalog is as old as the upgrade, and the next walk
brings it up to date.

## 4. Delete the old claims

Do this only at the end, when the upgrade is complete and you have used it
for some days. **The delete is final.** After it you cannot go back, and
the backup is the only other copy of the old watch history. So first make
sure that you have [a backup of the new `Database`](https://liken.sh/library/docs/guides/catalog/#back-up-the-watch-history)
outside the cluster and that you can read it.

These claims are not used any more:

| Claim | What it has |
|---|---|
| `<catalog>-progress` | the old watch history |
| `<catalog>-catalog`, or the claim that `storage.claimName` had | the old catalog |
| `<library>-catalog`, one for each `Library` | the working copy of its `Job`s |
| `<player>-media-browser-catalog`, one for each screen | the copies of the screen |

List them, and check that no pod mounts one:

    kubectl -n media get pvc
    kubectl -n media describe pvc media-progress

`Used By` is `<none>` for a claim that no pod mounts. Then delete them, as
in this example with the `Library` `movies` and the `Player` `living-room`:

    kubectl -n media delete pvc media-progress media-catalog movies-catalog living-room-media-browser-catalog

**Keep these claims:** `<player>-media-browser-art`, `<provider>-datasets`,
the claims with your media, and the claim with the art of a franchises
library. Never delete the `Database`s `<catalog>-catalog` and
`<catalog>-progress`. They have the same names as two of the claims, so
write `pvc` in each command.

Then remove the annotations of the old release:

    kubectl -n media annotate catalog media library.liken.sh/progress-database- library.liken.sh/suspend-disruption-budgets-

If you apply the manifests with `kubectl`, these objects of the old release
stay until you delete them. A GitOps tool that prunes deletes those of the
base, which are the first three commands:

    kubectl delete validatingadmissionpolicies,validatingadmissionpolicybindings library-gossip-certificate-requests library-operator-trust-bundles --ignore-not-found
    kubectl -n liken-system delete role,rolebinding library-operator-gossip-ca --ignore-not-found
    kubectl -n liken-system delete podmonitor library-catalog library-progress --ignore-not-found
    kubectl -n liken-system delete secret library-gossip-ca --ignore-not-found
    kubectl delete clustertrustbundles -l app.kubernetes.io/name=library-gossip-ca
    kubectl -n media delete services,endpointslices catalog progress --ignore-not-found
    kubectl -n media delete poddisruptionbudgets -l app.kubernetes.io/name=library-budget
