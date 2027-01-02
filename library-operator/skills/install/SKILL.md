---
name: install
description: "Install library-operator on a liken cluster: install the operators it needs, create the storage, apply the manifests, declare a Catalog, and confirm it runs. Use when a cluster has no library-operator yet, when running a development build, or when removing the operator."
---

This skill is the guide at https://liken.sh/library/docs/guides/install/, emitted for agents. Before the first command that reaches a cluster, run `kubectl config current-context` and confirm that it names the cluster the person means. A `liken` command that takes a deployment directory reaches that directory's cluster, whatever the context is.

# Install the operator

This guide installs `library-operator` on a
[`liken`](https://liken.sh/docs/) cluster. At the end, the operator
runs, a namespace has its catalog, and a `Library` can be declared.

You need:

* A `liken` cluster.
* The [`mqtt-operator`](https://liken.sh/mqtt/), installed first. It
  runs the MQTT broker that the operator and its pods connect to, and
  it issues each of them a client certificate.
* The [`media-operator`](https://liken.sh/media/), installed first, in
  `liken-system`. It owns the players, the plays, and the remotes, and
  its base declares the `Broker` `bus` in `liken-system`, which is
  where every catalog reports. The operator's `Deployment` names that
  `Broker` in `LIBRARY_BROKER`. While the `Broker` does not exist or
  has no `status.address`, the operator creates no pod that connects
  to it, and each `Library` and `Catalog` reports `Ready` as `False`
  with the reason `BrokerUnavailable`.
* [`sqlite-operator`](https://liken.sh/sqlite/docs/guides/install/),
  installed first. It keeps the copies of the catalog and of the watch
  history on the nodes. Without it, each `Catalog` reports `Ready` as
  `False` with the reason `DatabasesNotServed`, and no pod or `Job` that
  needs the catalog starts.
* A volume that holds the media, as a `PersistentVolumeClaim` in the
  namespace where the `Library` will be. The operator never creates
  this claim. See [The media claim](#the-media-claim) below.
* A `StorageClass` for the art of each screen. See
  [The art claims](#the-art-claims).
* `kubectl` with cluster-admin access. The base creates a
  `ClusterRole` and three `CustomResourceDefinitions`.
* Kubernetes 1.37 or later, which serves `PodCertificateRequest` and
  `ClusterTrustBundle` in `certificates.k8s.io/v1`. `mqtt-operator` and
  `sqlite-operator` sign certificates through these APIs.

This operator publishes no devices and needs no `DeviceClass`. The
screen it draws uses the `Player`'s existing display claim, which
`media-operator` holds.

## 1. Create the storage

### The media claim

A `Library` names an existing claim in `spec.storage.claim`. Any
volume the cluster can mount works: an NFS export, a Longhorn volume,
a local disk on a single-node cluster.

Two kinds of pod mount the claim, and they can land on different
nodes. A screen mounts it read-only. The `Library`'s `Job` mounts it
read-write, because its phases write the `.nfo` and art files beside
the media, and its scan container mounts it read-only. So the claim
has to allow more than one node at once, which on most clusters means
`ReadWriteMany`:

    apiVersion: v1
    kind: PersistentVolumeClaim
    metadata:
      name: movies-pvc
      namespace: media
    spec:
      accessModes: [ReadWriteMany]
      resources:
        requests:
          storage: 500Gi
      storageClassName: nfs

A `ReadWriteOnce` claim works only when every pod that mounts it is
on the same node, which nothing in the schema enforces.

A franchises library needs a second claim for the art its scan
downloads. [Franchises](https://liken.sh/library/docs/guides/franchises/) covers it.

### The art claims

The operator creates one claim for each screen, for the art that the media
browser scaled. `spec.screens.storageClassName` of the `Catalog` names its
class, and the cluster's default class is used when the field is empty. A
screen always runs on the machine of its display, so a class with
node-local storage, such as `local-path`, fits.

The catalog and the watch history need no claim. `sqlite-operator` keeps
their copies in a directory on the disk of each node that uses them:
[Choose the directory of the copies](https://liken.sh/sqlite/docs/guides/install/#choose-the-directory-of-the-copies).

## 2. Apply the manifests

The install is the kustomize base in the operator's
[`deploy/`](https://liken.sh/library/deploy/kustomization.yaml) directory. Take it into a
kustomization of your own and pin `<tag>` to the operator's version,
so the install is the same every time it is applied:

    apiVersion: kustomize.config.k8s.io/v1beta1
    kind: Kustomization

    namespace: liken-system

    resources:
      - https://github.com/liken-sh/liken//library-operator/deploy?ref=<tag>

    images:
      - name: ghcr.io/liken-sh/library-operator
        newTag: <tag>

Without a pin the image is `:latest`. The pods and the `Job`s run other
images with the operator's tag, so after each release restart the
`Deployment`, or its `Job`s can fail.

The operator's version is the release tag that last published it. The
[GitHub release](https://github.com/liken-sh/liken/releases) for each
tag lists every component and its version.

The base creates the three `CustomResourceDefinitions`, a
`ServiceAccount`, a `ClusterRole` with its binding, a `Role` with its
binding, a `RoleBinding` to `mqtt-operator`'s `ClusterRole` `mqtt-client`,
one `Deployment`, and one `Service`. The `Deployment` runs one
unprivileged replica with every capability dropped. The `Service` is
the address every `Library`'s [webhook](https://liken.sh/library/docs/guides/webhooks/) is
reached at.

Only one copy of the operator acts at a time. Each copy competes for
the `Lease` named `library-operator` in the operator's namespace, and
only the copy that holds it watches, reconciles, and opens a bus
session. The `Role` `library-operator-lease` grants that one `Lease`. A rollout starts the new
pod beside the old one. The old pod finishes its pass and releases the
`Lease` when it stops, and the new pod takes it within about 11
seconds. A copy that waits for the `Lease` still takes webhooks, and
it serves each one when it leads.

A copy that cannot renew the `Lease`, for example while the API server
restarts, stops writing 10 seconds after its last renewal and exits.
The kubelet restarts the container in the same pod. Because the
earlier holder was a process of the same pod, the new process takes the
`Lease` on its first read after the `Lease` expires, 30 seconds after
the last renewal. A copy in another pod waits 30 seconds from the
moment it first reads that `Lease`.

The `ClusterRole` is cluster-wide because a `Library` can be in any
namespace. Its grants, by object:

* This operator's own resources: read on `Library`, `Catalog`, and
  `MetadataProvider`, status writes on all three, and `patch` on
  `Library`, for its finalizer.
* `media-operator`'s `Player` and `MediaPreferences`: read. `Play`:
  read, create, and patch. `people.liken.sh`'s `Person`: read and
  patch, for one finalizer.
* `sqlite-operator`'s `Database`: read, create, and patch, for the two
  of each `Catalog`. The operator cannot delete one.
* `Secrets`: `get`, to run the reachability check of a
  `MetadataProvider`. `Nodes`, `StorageClasses`, and
  `ResourceClaimTemplates`: read. The grant on
  `ResourceClaimTemplates` also deletes, for the templates an earlier
  release created.
* The claims, volumes, pods, and `Jobs` it owns: read, create, and
  delete, and `patch` on `Jobs`. The grant on `PersistentVolumes` is the one for
  volumes the operator writes for a claim on a per-node class.
* `Services`: read, create, update, and delete. `ConfigMaps`: read,
  create, and update. The `ConfigMap` of each screen namespace holds the
  `Person` list that every screen reads.
* `mqtt-operator`'s `Broker`, and the `ClusterTrustBundle` with its CA:
  read. `ServiceAccounts` and `RoleBindings`: read and create, for
  [the connection to the bus](#4-confirm-it-runs).
* `Events`: list, create, and patch.
* `CronJobs`: delete only, to remove the `CronJob` that an earlier
  release created for each `Library`.

This site serves the same files as raw YAML, so a clone is never
needed: [`libraries-crd.yaml`](https://liken.sh/library/deploy/libraries-crd.yaml),
[`catalogs-crd.yaml`](https://liken.sh/library/deploy/catalogs-crd.yaml),
[`metadataproviders-crd.yaml`](https://liken.sh/library/deploy/metadataproviders-crd.yaml),
[`rbac.yaml`](https://liken.sh/library/deploy/rbac.yaml), and
[`operator.yaml`](https://liken.sh/library/deploy/operator.yaml).

## 3. Declare a Catalog

A `Library` is namespaced, and each namespace that holds one has a
catalog of its own. The namespace is a boundary: every `Library` in it
writes into one catalog, and a screen shows that catalog. Declare
exactly one `Catalog` in the namespace before the first `Library`. A
`Library` in a namespace with no `Catalog` waits with the reason
`NoCatalog`, and a second `Catalog` blocks both.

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

This is for a cluster with three control-plane nodes. The operator makes a
`Database` for the catalog and one for the watch history, and each has two
durable copies on those nodes. On a cluster with one machine, leave out
both fields for one copy of each. To put the copies on other nodes, and to
back up the watch history, see [The catalog](https://liken.sh/library/docs/guides/catalog/).
[Catalog](https://liken.sh/library/docs/reference/catalogs/) describes every field.

The home page of this `Catalog` has strips for four seasons and none for
subgenres, such as Heists or Time travel, until `spec.subgenres` lists
some. Copy `spec.subgenres` from
[`subgenres.yaml`](https://liken.sh/library/examples/subgenres.yaml) into this `Catalog` to start,
now or later.
[Seasons and subgenres](https://liken.sh/library/docs/guides/seasons-and-subgenres/) describes how
to choose them.

## 4. Confirm it runs

    kubectl -n liken-system get pods
    kubectl -n liken-system logs deploy/library-operator
    kubectl -n media wait catalog media --for=condition=Ready --timeout=5m

The operator's log reports its first pass and the `Broker` it
connects to:

    library.liken.sh: operating 0 libraries on the Broker liken-system/bus

A missing `LIBRARY_BROKER` or `OPERATOR_NAMESPACE` is an error at
startup, printed to the log, and the pod exits. So is a
`LIBRARY_BROKER` that is not `<namespace>/<name>`. The served
[`operator.yaml`](https://liken.sh/library/deploy/operator.yaml) sets both.

For an `mqtts://` broker, the operator creates the `ServiceAccount`
`library-client` in each namespace where it runs a pod that connects,
and a `RoleBinding` of the same name to `mqtt-operator`'s
`ClusterRole` `mqtt-client`, so that the pod can get a certificate.
When a person's object already has that name, the operator leaves it
alone, creates no such pod in the namespace, and reports the reason
`NameInUse`. When the API server refuses the create, the reason is
`ServiceAccountNotCreated`, and the next pass tries again.

Now [declare a library](https://liken.sh/library/docs/guides/libraries/). Once it is `Ready`,
the listing shows its counts and its phase:

    $ kubectl -n media get libraries
    NAME     KIND     TITLES   ITEMS   FILES   WAITING   SOURCES   STATUS   READY   AGE
    movies   movies   0        0       0       0                   Idle     True    2m

## Running a development build

A push to `main` that changes the operator publishes a development
build of it. Its version is the most recent release tag plus a suffix:
`2026.09.03-007-dev-003-abcdef01` is three commits past release
`2026.09.03-007`, at commit `abcdef01`. Every image of the operator
has the same version, and `:latest` still names the most recent
release.

A development build has no git tag, so the manifests pin to the
commit's full sha, and the image pins to the version:

```yaml
resources:
  - https://github.com/liken-sh/liken//library-operator/deploy?ref=<full 40-character sha>
images:
  - name: ghcr.io/liken-sh/library-operator
    newTag: 2026.09.03-007-dev-003-abcdef01
```

A git fetch by sha needs all forty characters; the eight in the
version are not enough. The summary of the CI run for that commit
gives the version.

The same build publishes the manifests as the OCI artifact
`oci://ghcr.io/liken-sh/library-operator-deploy:<version>`, with each
image of the operator set to that version. A Flux `OCIRepository`
can pull that artifact by the version, with no sha.

## Upgrading from a release with Corrosion

Release `2026.12.25-002` and the releases before it kept the catalog and
the watch history in Corrosion.
[Upgrade from a release with Corrosion](https://liken.sh/library/docs/guides/upgrade-from-corrosion/)
has the steps. Move the watch history before you apply a later release.

## Upgrading from an operator that names the bus by address

An operator before mqtt-operator's `Broker` read the broker's address
from `LIBRARY_BUS_ADDRESS` in its `Deployment`. The operator now reads
`LIBRARY_BROKER`, and it refuses to start while its `Deployment` still
sets `LIBRARY_BUS_ADDRESS`. Its log names the variable:

    LIBRARY_BUS_ADDRESS is set, and the operator reads LIBRARY_BROKER: remove LIBRARY_BUS_ADDRESS from the operator's Deployment, and name the Broker in LIBRARY_BROKER

The served `operator.yaml` sets only `LIBRARY_BROKER`. When your
cluster patches the operator's `Deployment` with an address, remove the
patch, and set `LIBRARY_BROKER` to the `<namespace>/<name>` of your
`Broker` in its place. Install `mqtt-operator` before the upgrade.
While the `Broker` has no address, the pods that already run keep
running, and the operator creates no new pod that connects to the
broker.

## Remove the operator

Delete every `Library` first, and wait for each one to go. A `Library`
has a finalizer that the operator releases after a cleanup `Job`
removes its rows from the namespace's catalog. If the operator's
`Deployment` is gone, nothing runs that `Job`, and the `Library` stays
`Terminating` until a person patches the finalizer off.

    kubectl -n media delete library movies
    kubectl -n media delete catalog media
    kubectl delete -k https://github.com/liken-sh/liken//library-operator/deploy?ref=<tag>

Deleting the `Catalog` deletes the catalog and its `Database`. Deleting
the base deletes the `CustomResourceDefinitions`, and with them every
`MetadataProvider`. The media claim and what is on it stay.

The watch history stays too, in the `Database` `media-progress`, because
nothing can make it again. To delete it for good, first
[back it up](https://liken.sh/library/docs/guides/catalog/#back-up-the-watch-history), and then
delete the `Database`:

    kubectl -n media delete databases.sqlite.liken.sh media-progress
