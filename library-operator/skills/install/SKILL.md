---
name: install
description: "Install library-operator on a liken cluster: create the storage, apply the manifests, declare a Catalog, and confirm it runs. Use when a cluster has no library-operator yet, when running a development build, or when removing the operator."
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
* A volume that holds the media, as a `PersistentVolumeClaim` in the
  namespace where the `Library` will be. The operator never creates
  this claim. See [The media claim](#the-media-claim) below.
* A `StorageClass` for the catalogs. The operator provisions those
  claims itself: one for the catalog pods, one per `Library`, and two
  per screen. See [The catalog claims](#the-catalog-claims).
* `kubectl` with cluster-admin access. The base creates a
  `ClusterRole`, three `CustomResourceDefinitions`, and a
  `ValidatingAdmissionPolicy`.
* Kubernetes 1.37 or later, which serves `PodCertificateRequest` and
  `ClusterTrustBundle` in `certificates.k8s.io/v1`. The agents of the
  catalog and the progress store gossip over mutual TLS with
  certificates from these APIs. On an older cluster, no member gets a
  certificate, so the stores do not start, and each `Catalog` reports
  `GossipSecured` as `False` with the reason `CertificatesUnavailable`.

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

### The catalog claims

The catalog is SQLite, and one agent writes each copy. So the operator
provisions a catalog claim as `ReadWriteOnce`, and as `ReadWriteMany`
on a per-node class, where every node holds a copy of its own. A
`Library`'s claim on a per-node class is `ReadWriteOncePod`, so
Kubernetes admits one pod of it in the cluster at a time. The
namespace's `Catalog` names the class of each kind of claim:

* `spec.storage.storageClassName` for the catalog pod's claim, the
  catalog of record every other agent syncs from.
* `spec.progress.storageClassName` for the progress store's claim,
  the record of who watched what. It defaults to the catalog's class,
  and `spec.progress.size` gives the store a size of its own.
* `spec.libraries.storageClassName` for the catalog claim of every
  `Library`, `<library>-catalog`. It defaults to the catalog's class.
* `spec.screens.storageClassName` for both claims of every screen.

A class left empty binds to the cluster's default class.

Keep the catalog of record and the progress store on classes that
survive a lost node, such as block storage from a SAN. A SQLite file on
NFS can corrupt when its
node is lost, so do not use an NFS class. A `Library`'s claim is a
working copy that a `Job` rebuilds from the catalog of record, and a
screen pod is pinned to the machine that holds its display. A
node-local class such as `local-path` fits both.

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

The operator's version is the release tag that last published it. The
[GitHub release](https://github.com/liken-sh/liken/releases) for each
tag lists every component and its version.

The base creates the three `CustomResourceDefinitions`, a
`ServiceAccount`, a `ClusterRole` with its binding, two `Role`s with
their bindings, two `ValidatingAdmissionPolicy` objects with their bindings, one
`Deployment`, and one `Service`. The `Deployment` runs one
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
* `Secrets`: `get`, to run the reachability check of a
  `MetadataProvider`. `Nodes`, `StorageClasses`, and
  `ResourceClaimTemplates`: read. The grant on
  `ResourceClaimTemplates` also deletes, for the templates an earlier
  release created.
* The claims, volumes, pods, and `Jobs` it owns: read, create, and
  delete. The grant on `PersistentVolumes` is the one for volumes the
  operator writes for a claim on a per-node class. The grant on pods
  also patches, to record on each member pod when its certificates
  expire and whether the signer refused one.
* `PodCertificateRequests`: read, and update of their status, to sign
  each agent's certificate. `signers`: `sign` and `attest`, for the
  signer name `library.liken.sh/gossip` only. `ClusterTrustBundles`:
  read, create, and delete, to publish the gossip CA.
* `Services` and `EndpointSlices`: read, create, and update, and
  `Services` also delete. `ConfigMaps`: read, create, and update. The
  `ConfigMap` of each screen namespace holds the `Person` list that
  every screen reads.
* `Events`: list, create, and patch.
* `pods/eviction`: create, to replace a stale copy of a store of two or
  more copies one at a time. `PodDisruptionBudgets`: read, create,
  update, and delete, for the budget over the copies of each such store.
* `CronJobs`: delete only, to remove the `CronJob` that an earlier
  release created for each `Library`.

The second `Role`, `library-operator-gossip-ca`, grants the `Secret`
`library-gossip-ca` in the operator's namespace, which contains the
gossip CA. The operator reads, watches, creates, and updates that
`Secret`, and no other `Secret` in the namespace.

### The gossip CA's key

Any principal that can read every `Secret` in the operator's namespace
can read the CA's private key, and with it sign a certificate that
joins any namespace's stores. That includes each principal with `get`
or `list` on `secrets` in every namespace, and each operator whose
`Role` in `liken-system` grants every `Secret` there. Before you give a
workload such a grant, count it as a holder of the CA's key. Check one
service account:

    kubectl auth can-i get secret/library-gossip-ca -n liken-system --as=system:serviceaccount:<namespace>:<name>

When a principal that should not have the key could read it, follow
[Rotate the gossip CA](https://liken.sh/library/docs/guides/gossip-ca/#a-compromised-ca).

### Who can obtain a store identity

The signer issues a certificate for a pod that has the member label of
a store and a `podCertificate` volume for that store. It does not check
who created the pod. So anyone who can create pods in a namespace can
create such a pod and obtain that namespace's store identities, which
let it read and write the namespace's catalog and progress. Count each
principal with `create` on `pods` in a namespace as a member of that
namespace's stores. The identity does not reach any other namespace.

### The admission policy

A `PodCertificateRequest` does not record who created it. The
`ValidatingAdmissionPolicy` `library-gossip-certificate-requests` in
`gossip-admission-policy.yaml` allows a request for the signer name
`library.liken.sh/gossip` only from the kubelet of the node that the
request names, whose username is `system:node:<nodeName>`. So no
principal other than that kubelet can ask for a certificate for a pod
on that node. The policy does not check a request for any other
signer. Its `failurePolicy` is `Fail`, so the API server refuses such a
request when it cannot evaluate the policy, and the kubelet tries
again.

The `ClusterRole` grants `delete` on every `ClusterTrustBundle`,
because RBAC cannot name a cluster-scoped object by its labels. The
`ValidatingAdmissionPolicy` `library-operator-trust-bundles`, in the
same file, limits it. It allows the `ServiceAccount`
`library-operator`, in any namespace, to delete only a
`ClusterTrustBundle` of the signer `library.liken.sh/gossip` with the
label `app.kubernetes.io/name: library-gossip-ca`, so a fault or a
compromise of the operator cannot delete the CA of another signer.

### Gossip settings

The operator reads its gossip settings from environment variables in
[`operator.yaml`](https://liken.sh/library/deploy/operator.yaml). It refuses to start when a
value does not parse or is out of range, and its log line names the
variable.

| Variable | Default | Values |
|---|---|---|
| `GOSSIP_CA_KEY_TYPE` | `ML-DSA-87` | `ML-DSA-87` or `ECDSAP384`. A change starts a rotation to a CA of the new type. |
| `GOSSIP_CA_LIFETIME` | `2160h` | A Go duration, at least 3 times `GOSSIP_LEAF_LIFETIME`. The operator starts a rotation at two thirds of it. |
| `GOSSIP_LEAF_KEY_TYPE` | `ECDSAP384` | `ECDSAP256`, `ECDSAP384`, `ECDSAP521`, `ED25519`, `RSA3072`, or `RSA4096`. The kubelet makes each pod's key of this type. |
| `GOSSIP_LEAF_LIFETIME` | `168h` | A Go duration from `1h` to `2184h`. The kubelet asks for a new certificate at two thirds of it. |
| `GOSSIP_KEY_EXCHANGE_GROUPS` | `X25519MLKEM768,SECP256R1MLKEM768` | Comma-separated rustls group names that every agent offers and accepts. |
| `GOSSIP_BUNDLE_PROPAGATION` | `10m` | A Go duration, more than 0. How long a rotation waits after it publishes a new CA before it signs with that CA. |

The kubelet asks for a new certificate at two thirds of its lifetime,
so the stores keep their gossip through an operator outage of up to a
third of `GOSSIP_LEAF_LIFETIME`: about 2 days at the default. A pod
created while the operator is down starts none of its containers until
the operator signs its certificate
([a pod that waits for its certificate](https://liken.sh/library/docs/guides/troubleshoot/#a-pod-that-waits-for-its-certificate)).

Change a setting with a patch of your own in your kustomization. A
strategic merge patch replaces the variable of the same name:

    patches:
      - patch: |-
          apiVersion: apps/v1
          kind: Deployment
          metadata:
            name: library-operator
          spec:
            template:
              spec:
                containers:
                  - name: operator
                    env:
                      - name: GOSSIP_LEAF_LIFETIME
                        value: 72h

This site serves the same files as raw YAML, so a clone is never
needed: [`libraries-crd.yaml`](https://liken.sh/library/deploy/libraries-crd.yaml),
[`catalogs-crd.yaml`](https://liken.sh/library/deploy/catalogs-crd.yaml),
[`metadataproviders-crd.yaml`](https://liken.sh/library/deploy/metadataproviders-crd.yaml),
[`rbac.yaml`](https://liken.sh/library/deploy/rbac.yaml),
`gossip-admission-policy.yaml`, and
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
      storage: {}

An empty `storage` provisions a `4Gi` claim on the default class.
[Catalog](https://liken.sh/library/docs/reference/catalogs/) describes every field, and
[The catalog](https://liken.sh/library/docs/guides/catalog/) describes what the pod it creates
does.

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

Deleting the `Catalog` deletes the catalog pod and the claim the
operator provisioned for it. Deleting the base deletes the
`CustomResourceDefinitions`, and with them every `MetadataProvider`.
The media claim and what is on it stay.

The operator creates the gossip CA's `Secret` and its
`ClusterTrustBundle`s, and the base does not contain them, so they
stay too. Delete them:

    kubectl -n liken-system delete secret library-gossip-ca
    kubectl delete clustertrustbundles -l app.kubernetes.io/name=library-gossip-ca
