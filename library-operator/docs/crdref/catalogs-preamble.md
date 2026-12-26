A `Catalog` is a namespace's shared catalog: one Corrosion cluster that
every `Library` in the namespace writes into. Declare one `Catalog` in a
namespace. It runs the catalog pod, the one durable member of that
cluster, which holds the namespace's catalog on a durable claim and
reports what it holds over the bus. It sizes that claim, the claim
every `Library`'s `Job`s take, and the claim every screen's agent runs
on, and it owns the pod, its claim, and the namespace's catalog
`Service` and `EndpointSlice`.

A `Catalog` name is at most 32 characters, because `library-operator` builds the names
of the objects it creates from it, and Kubernetes limits some of those
names to 63 characters.

Each catalog agent holds the whole namespace's catalog, because the
cluster gossips every row to every peer. So one size covers the whole
namespace, on the `Catalog`, in place of a size on each `Library`.

    apiVersion: library.liken.sh/v1alpha1
    kind: Catalog
    metadata:
      name: media
      namespace: media
    spec:
      storage:
        size: 4Gi

A namespace has exactly one `Catalog`. A `Library` in a namespace with no
`Catalog` waits until one exists, and more than one `Catalog` marks every
`Catalog` in the namespace `Blocked` and runs no cluster. An empty
`storageClassName` binds each catalog volume to the cluster's default
`StorageClass`. A `claimName` names an existing claim for the catalog
pod to mount in place of the one the operator provisions. A SQLite
file on a claim served over NFS can corrupt when its node is lost, so
prefer a `StorageClass` that binds node-local storage. A
`spec.screens.storageClassName` classes the screens' claims apart from
the durable one, and omitted, the cluster's default binds them too.

## Gossip

The agents of both stores gossip over mutual TLS, with a certificate
that `library-operator` signs for each pod. No field turns it off. The
condition `GossipSecured` says whether every member has its
certificate, and the `GOSSIP` column shows its reason. The
[catalog guide](/docs/guides/catalog/#how-gossip-is-secured) explains
how the certificates are issued.

## The progress store in a Database

The annotation `library.liken.sh/progress-database` has the name of a
`Database` of sqlite-operator in the namespace of the `Catalog`. The
progress store is then there, and no longer in Corrosion. Follow the guide
[Move the watch history to a Database](/docs/guides/progress-database/),
because nothing is recorded until its rows are imported. The condition
`ProgressInDatabase` is on a `Catalog` with this annotation alone:

| Status | Reason | Meaning |
|---|---|---|
| `Unknown` | `RecorderNotReady` | The recorder has not opened the `Database`. Look at the pod `<catalog>-progress-0`. |
| `False` | `ImportNeeded` | The `Database` has no play. The message has the command for the import. |
| `True` | `Imported` | The recorder and the screens use the `Database`. |

## Copies that have caught up

When a store has two or more copies, each copy runs a `catchup`
container whose readiness says whether the copy has caught up with its
peers. The [catalog guide](/docs/guides/catalog/#when-a-copy-has-caught-up)
explains the verdict.

| State | Ready |
|---|---|
| `NoHandshake` | no |
| `NoMembers` | no |
| `Receiving` | no |
| `Behind` | no |
| `AgentUnreachable` | no |
| `CaughtUp` | yes |
| `GapsNoPeerHolds` | yes |
| `NotQuiet` | yes |

The condition `CopiesCaughtUp` is `False` while a copy that runs
`catchup` has not caught up, a copy that has not started included, with the reason `CatalogCopiesBehind`
or `ProgressCopiesBehind`, and `True` with `CaughtUp` otherwise.

| Annotation | Value | Effect |
|---|---|---|
| `library.liken.sh/suspend-disruption-budgets` | the reason | The operator deletes the `PodDisruptionBudget` of each store and writes neither back while the annotation stays. |
