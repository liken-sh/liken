---
name: install
description: "Install sqlite-operator, its Database and DatabaseCopy resource definitions, and the agent and CSI plugin that run on every node, choose the directory that keeps the copies on an OS other than liken, install the kubectl liken sqlite plugin and give a person the permissions for it, set the CA key type and the certificate lifetimes, and pin a development build. Use when a cluster needs a replicated SQLite database, when the agent does not start because its state directory is on tmpfs or an overlay, when a NetworkPolicy has no effect, when changing the CA settings, when removing the operator, or when a Database stays in Terminating after the operator was removed."
---

This skill is the guide at https://liken.sh/sqlite/docs/guides/install/, emitted for agents. Before the first command that reaches a cluster, run `kubectl config current-context` and confirm that it names the cluster the person means. A `liken` command that takes a deployment directory reaches that directory's cluster, whatever the context is.

# Install the operator

This guide installs `sqlite-operator` on a Kubernetes cluster. At the
end, you can declare a `Database`, and pods can mount it.

You need:

* Kubernetes 1.37 or newer. The operator signs certificates through
  the `PodCertificateRequest` API and publishes its CA as a
  `ClusterTrustBundle`, and both are generally available from 1.37 on.
  A [`liken`](https://liken.sh/docs/) cluster runs Kubernetes 1.37.
* Linux 5.12 or newer on each node.
* A disk on each node that will have a copy. On a `liken` machine, this
  is the partition that the `Machine` declares for pod storage. On
  another OS, see
  [Choose the directory of the copies](#choose-the-directory-of-the-copies).
* A pod network in which the nodes can reach each other on port 8443,
  and synchronized clocks on the nodes.
* `kubectl` with cluster-admin access, because the install creates
  cluster-scoped objects and a privileged `DaemonSet`.
* The namespace `liken-system`. A `liken` cluster has it. On another
  cluster, create it with `kubectl create namespace liken-system`.

## What runs

* The `Deployment` `sqlite-operator` in `liken-system`, with one
  replica. It checks schemas, creates the keepers, and signs the
  certificates of the agents. Only the copy that holds the `Lease`
  `sqlite-operator` acts, so a rollout does not start two copies that
  act at the same time.
* The `DaemonSet` `sqlite-operator-node` in `liken-system`, with a pod
  on every node, also on a node with taints. Its containers are:
  * `agent`, which owns the copies of the node and exchanges rows with
    the other agents. It is not privileged.
  * `plugin`, the CSI driver `sqlite.liken.sh`. It is privileged,
    because it mounts the copies into pods. Over the network, it only
    answers the probes of the kubelet.
  * `registrar`, which tells the kubelet about the driver.

The operator also creates a `Deployment` of keepers and a
`PodDisruptionBudget` for each `Database`, in the namespace of the
`Database`. Their names start with `sqlite-keeper-`. The keepers run the
image of the operator, so the nodes must be able to pull it for pods in
that namespace.

The containers listen on these ports:

| Port | Container | What it serves |
|---|---|---|
| 8443 | `agent` | The rows, to the other agents, over TLS |
| 9200 | `agent`, `operator` | `/metrics` |
| 9201 | `plugin` | `/ready` for the readiness and liveness probes |
| 9202 | `registrar` | `/healthz` for the readiness probe |
| 9203 | `agent` | `/ready` for the readiness probe |
| 8080 | the keepers | `/ready` for the readiness probe |

The probes are HTTP requests from the kubelet of the same node.

## The files

This site serves the repository's [`deploy/`](https://liken.sh/sqlite/deploy/kustomization.yaml)
directory as raw YAML, so the install needs no clone. The base contains
these files:

* [`admission-policy.yaml`](https://liken.sh/sqlite/deploy/admission-policy.yaml), two
  `ValidatingAdmissionPolicy` objects with their bindings.
  `sqlite-volumes-without-subpath` refuses a pod that
  [mounts a volume of the driver with `subPath`](https://liken.sh/sqlite/docs/reference/volume/#the-files).
  `sqlite-copies-of-the-node` allows an agent to write only the
  `DatabaseCopy` objects of its own node.
* [`databases-crd.yaml`](https://liken.sh/sqlite/deploy/databases-crd.yaml) and
  [`databasecopies-crd.yaml`](https://liken.sh/sqlite/deploy/databasecopies-crd.yaml), the
  `CustomResourceDefinition`s.
* [`csidriver.yaml`](https://liken.sh/sqlite/deploy/csidriver.yaml), the `CSIDriver`
  `sqlite.liken.sh`.
* [`signer.yaml`](https://liken.sh/sqlite/deploy/signer.yaml), two more
  `ValidatingAdmissionPolicy` objects with their bindings.
  `sqlite-operator-certificate-requests` allows a
  `PodCertificateRequest` for the signer `sqlite.liken.sh/peer` only
  from the kubelet of the node that the request names.
  `sqlite-operator-trust-bundles` allows the operator to delete only
  the `ClusterTrustBundle`s of its own signer.
* [`rbac.yaml`](https://liken.sh/sqlite/deploy/rbac.yaml), the `ServiceAccount`s of the
  operator and of the agents, and their roles. The operator reads every
  pod of the cluster, because a deleted `Database` waits for the pods
  that mount it.
* [`operator.yaml`](https://liken.sh/sqlite/deploy/operator.yaml), the operator's
  `Deployment`. Its label lets `liken` install
  [the `kubectl` plugin](#the-kubectl-plugin).
* [`peers.yaml`](https://liken.sh/sqlite/deploy/peers.yaml), the headless `Service`
  `sqlite-operator-peers`, through which the agents find each other.
* [`node.yaml`](https://liken.sh/sqlite/deploy/node.yaml), the `DaemonSet`.
* [`network-policy.yaml`](https://liken.sh/sqlite/deploy/network-policy.yaml), a
  `NetworkPolicy` that lets only the agents connect to port 8443 of an
  agent. The [metrics](https://liken.sh/sqlite/docs/guides/monitor/) on port 9200 are open. It has no
  effect on a cluster that
  [does not enforce policies](#check-that-the-networkpolicy-works).

## Apply the manifests

The image tag in the manifests is `latest`, which is the most recent
release. Until the operator's first release, `latest` does not exist,
so install a development build instead, as
[Run a development build](#run-a-development-build) shows.

On a cluster of `liken` machines, apply every file into
`liken-system`. On another OS, use the kustomization below, because you
have to change a path first.

    kubectl apply -n liken-system \
      -f https://liken.sh/sqlite/deploy/admission-policy.yaml \
      -f https://liken.sh/sqlite/deploy/databases-crd.yaml \
      -f https://liken.sh/sqlite/deploy/databasecopies-crd.yaml \
      -f https://liken.sh/sqlite/deploy/csidriver.yaml \
      -f https://liken.sh/sqlite/deploy/signer.yaml \
      -f https://liken.sh/sqlite/deploy/rbac.yaml \
      -f https://liken.sh/sqlite/deploy/operator.yaml \
      -f https://liken.sh/sqlite/deploy/peers.yaml \
      -f https://liken.sh/sqlite/deploy/node.yaml \
      -f https://liken.sh/sqlite/deploy/network-policy.yaml

The `-n` flag puts the namespaced objects in `liken-system`. The
operator works only in that namespace, because the role bindings name
it. The flag does not affect the cluster-scoped objects.

For GitOps, add the base to your own `kustomization.yaml`, and set
`<version>` to a [release](https://github.com/liken-sh/liken/releases)
that has the operator:

```yaml
apiVersion: kustomize.config.k8s.io/v1beta1
kind: Kustomization
resources:
  - https://github.com/liken-sh/liken//sqlite-operator/deploy?ref=<version>
images:
  - name: ghcr.io/liken-sh/sqlite-operator
    newTag: <version>
```

The base puts its objects in `liken-system`, so your kustomization
needs no `namespace` field. That field would also move the
[dashboard](https://liken.sh/sqlite/docs/guides/monitor/#the-dashboard) of the component
`deploy/monitoring` out of its namespace. A clone works too: `kubectl apply -k
sqlite-operator/deploy/` from the repository applies the same base.

Watch the parts start:

    kubectl -n liken-system rollout status deployment/sqlite-operator
    kubectl -n liken-system rollout status daemonset/sqlite-operator-node

When the operator first leads, it creates the CA of the agents in the
`Secret` `sqlite-peer-ca` in `liken-system`, and publishes the CA's
certificate as a `ClusterTrustBundle`. The pods of the `DaemonSet` wait
in `ContainerCreating` until the operator has signed their
certificates. During this wait, each of them can get the Warning
`FailedMount`, which says that the credential bundle is not issued yet, and
maybe also that the selector matched zero `ClusterTrustBundle`s.
This is normal at the first start. The kubelet tries again, and the pod
starts. When the Warning keeps coming, see
[The agent does not start](https://liken.sh/sqlite/docs/guides/troubleshoot/#the-agent-does-not-start).

Then check that every node lists `sqlite.liken.sh` among its drivers:

    kubectl get csinode -o custom-columns='NODE:.metadata.name,DRIVERS:.spec.drivers[*].name'

Then [check that the `NetworkPolicy` works](#check-that-the-networkpolicy-works),
and [add a database to a Deployment](https://liken.sh/sqlite/docs/guides/add-a-database/).

## Check that the `NetworkPolicy` works

The API server accepts a `NetworkPolicy` on every cluster, but only some
clusters enforce it. Without enforcement, every pod can connect to port 8443
of an agent. The agent still refuses a client that has no certificate from
the operator, so the policy is a second protection.

To find out, connect to an agent from a pod that is not one:

```sh
agent=$(kubectl -n liken-system get pods -l app=sqlite-operator-node \
  -o jsonpath='{.items[0].status.podIP}')
kubectl run policy-check --rm -i --restart=Never --image=busybox:1.38.0 -- \
  sh -c "for port in 9200 8443; do
    nc -z -w 5 $agent \$port && echo \$port is open || echo \$port is closed
  done"
```

`9200 is open` has to be there in both cases, because it shows that the pod
reaches the agent. `8443 is closed` means that the cluster enforces the
policy. `8443 is open` means that it does not.

A `liken` cluster enforces policies only with the
[feature `network-policy`](https://liken.sh/docs/reference/cluster/#spec--features).
It then enforces every policy in the cluster, also those that had no effect
before. So look at all of them first:

    kubectl get networkpolicies -A

Then add the feature to the `Cluster`, with `kubectl edit cluster` or in the
repository that your `Cluster` comes from:

```yaml
spec:
  features:
    network-policy: {}
```

k3s restarts in place, one leader at a time, and the pods keep running. If you
remove the feature later, each machine reboots. On another cluster, the
documentation of its network plugin says whether it enforces policies.

## Choose the directory of the copies

The copies are in the directory `/var/lib/liken/pod-storage/sqlite` of
each node. On a `liken` machine, that directory is on the partition for
pod storage. When the `Machine` declares no such partition, the
directory is in memory, and the agent does not start. Its log then says:

    /var/lib/sqlite-operator is on tmpfs, and a reboot would erase every copy: patch the hostPath of the volume "state" to a directory on a disk

The agent refuses `tmpfs`, `ramfs`, and every overlay, because it could
not keep the promise that a durable edit survives a reboot.

On another OS, any directory on a disk that survives a reboot works,
such as `/var/lib/sqlite-operator`. Patch the `hostPath` in your
kustomization. The container path stays the same:

```yaml
patches:
  - target:
      kind: DaemonSet
      name: sqlite-operator-node
    patch: |-
      apiVersion: apps/v1
      kind: DaemonSet
      metadata:
        name: sqlite-operator-node
      spec:
        template:
          spec:
            volumes:
              - name: state
                hostPath:
                  path: /var/lib/sqlite-operator
                  type: DirectoryOrCreate
```

Choose the directory before the first `Database`. A later change
starts with empty copies on every node, because nothing moves the old
files.

The directory belongs to the agent and the plugin. When neither runs, do not open
a database in it either. See
[Look at the file of a copy](https://liken.sh/sqlite/docs/guides/damaged-copy/#look-at-the-file-of-a-copy). While the pod of the
node runs, change nothing in it. There are two exceptions. One is
[a damaged file that cannot be kept](https://liken.sh/sqlite/docs/guides/damaged-copy/#a-damaged-file-that-cannot-be-kept).
The other one is `kept/`, whose
[old copies](https://liken.sh/sqlite/docs/guides/back-up-and-restore/#a-database-that-was-deleted)
you can delete to free some space. A directory whose name ends in `.unread` or
`.incomplete` can have edits that no other node has, so first read
[The damaged files that stay](https://liken.sh/sqlite/docs/guides/damaged-copy/#the-damaged-files-that-stay).
The empty file
`copies.lock` has to stay too. With it, the plugin tells the agent which
copies are mounted. If you delete it, the agent can move away the files of a
copy that a pod uses. The directory `scratch` has the files that the agent
works on: a copy that it makes for a repair, and old copies while it deletes
them. It empties `scratch` at each start.

The volume `mounts`, at `/run/sqlite-operator`, is the opposite:
its path must be in memory, as `/run` is on most systems.

When the kubelet of your OS does not use `/var/lib/kubelet`, also patch
the paths of the volumes `socket`, `pods`, and `registration`, the
mount path of `pods`, and the `--kubelet-registration-path` of the
registrar.

## The settings

The operator reads these environment variables of the container
`operator` in its `Deployment`. It refuses to start with a value that
it cannot use, and its log names the variable.

| Variable | Default | What it sets |
|---|---|---|
| `CA_KEY_TYPE` | `ML-DSA-87` | The key type of the CA: `ML-DSA-87` or `ECDSAP384`. A change starts a rotation to a CA of the new type. |
| `CA_LIFETIME` | `6480h` | The lifetime of the CA. The operator starts a rotation at two thirds of it. It must be at least 3 times `CERTIFICATE_LIFETIME`. |
| `CERTIFICATE_LIFETIME` | `2160h` | The longest lifetime of a certificate. The API server accepts from `1h` to `2184h`. |
| `BUNDLE_PROPAGATION` | `10m` | How long a rotation waits before it signs from a new CA. |
| `SQLITE_METRICS_ADDRESS` | `:9200` | Where the operator serves its metrics. An empty value turns them off. |

The container `agent` of the `DaemonSet` has `SQLITE_METRICS_ADDRESS` too.
An empty value turns off only the metrics there, and the probes go on. To
use another port, also change the port `metrics` of the container.

The kubelet renews a certificate at two thirds of its lifetime. With
the default of 90 days, the agents keep working through an outage of
the operator of up to about 30 days. When you change
`CERTIFICATE_LIFETIME`, also set `maxExpirationSeconds` of the volume
`peer-tls` in the `DaemonSet` to the same time in seconds.

The CA's key is in the `Secret` `sqlite-peer-ca` in `liken-system`. A
person who can read that `Secret` can make a certificate that every
agent accepts, and so read and change every `Database`. Give access to
the `Secret`s of `liken-system` only to people that you trust with all
of them.

## The `kubectl` plugin

`kubectl liken sqlite` reads a `Database` from your workstation:

* `query` runs one SQL statement that reads, and prints the rows.
* `backup` [writes a complete SQLite file](https://liken.sh/sqlite/docs/guides/back-up-and-restore/#back-up-to-your-workstation).
* `lost` prints [the edits that were lost](https://liken.sh/sqlite/docs/guides/troubleshoot/#an-edit-is-gone).

The label `cli.liken.sh/plugin: sqlite` on the operator's `Deployment` lets
`liken plugins sync` find it and install the plugin of the same version,
from the image `ghcr.io/liken-sh/sqlite-operator-cli`.
[Install the plugins](https://liken.sh/docs/reference/cli/#install-the-plugins)
shows how. The plugin is built for `linux/amd64`.

```sh
kubectl liken sqlite query progress -n example "SELECT * FROM plays LIMIT 10"
```

`-o json` and `-o csv` print the rows for another program. Without the SQL,
`query` reads it from the standard input. It shows what one copy has now,
and `--catch-up` first waits for the durable edits of the other nodes.

The plugin runs a command in a keeper's pod. A person who uses it needs
these permissions in the namespace of the `Database`:

| Verb | Resource |
|---|---|
| `get` | `databases.sqlite.liken.sh` |
| `list` | `pods` |
| `create` | `pods/exec` |
| `list` | `databasecopies.sqlite.liken.sh`, only for `lost`, which without it cannot say which copies it did not read |

A person who may run commands in the pods of a namespace can also read and
write its `Database`s without the plugin. The plugin itself never writes to
a copy.

`--node` chooses the copy of one node. On a node without a keeper, the
command runs in the pod of the agent, so it needs `list` on `pods` and
`create` on `pods/exec` in `liken-system`. Give these only to
administrators, because the agent runs as root and has every `Database` of
its node.

## Upgrade

Apply the manifests of the new version. The `DaemonSet` replaces its
pods on a quarter of the nodes at a time. While the agent of a node
restarts, the pods on it go on reading and writing. Their edits go to
the other nodes when the agent is back. A program that is connected to
`notify.sock` has to connect again.

The keepers get the new image after the `DaemonSet` has finished.

## Run a development build

A push to `main` that changes the operator publishes a development
build. Its version is the most recent release tag with a suffix, such
as `2026.12.04-001-dev-003-abcdef01`. Read the version in the summary
of the CI run for that commit. A development build does not move
`:latest`.

The build publishes the manifests as the OCI artifact
`oci://ghcr.io/liken-sh/sqlite-operator-deploy:<version>`, with the
operator's image set to that version. Check that the artifact exists
before you pin it:

    docker buildx imagetools inspect --raw ghcr.io/liken-sh/sqlite-operator-deploy:<version>

One image runs the operator, both containers of the node pods, and the
keepers. A release is published as an artifact too. To use one, set
`<version>` to the version of the release in the steps below.

### Without Flux in the cluster

Pull the artifact with the [`flux` program](https://fluxcd.io/flux/installation/#install-the-flux-cli).
The cluster does not need Flux for this:

```sh
mkdir -p sqlite-operator
flux pull artifact oci://ghcr.io/liken-sh/sqlite-operator-deploy:<version> \
  -o sqlite-operator
```

On a cluster of `liken` machines, apply it:

    kubectl apply -k sqlite-operator

On another OS, first
[choose the directory of the copies](#choose-the-directory-of-the-copies). Put a
`kustomization.yaml` next to the directory `sqlite-operator`, and add your patch
to it:

```yaml
apiVersion: kustomize.config.k8s.io/v1beta1
kind: Kustomization
resources:
  - sqlite-operator
```

Then apply it with `kubectl apply -k .`. The kustomization in
[Apply the manifests](#apply-the-manifests) works only for a release, because the
version of a development build is not a tag in the git repository.

### With Flux in the cluster

An `OCIRepository` pulls the artifact by its version, and a `Kustomization`
applies it:

```yaml
apiVersion: source.toolkit.fluxcd.io/v1
kind: OCIRepository
metadata:
  name: sqlite-operator
  namespace: flux-system
spec:
  interval: 1h
  url: oci://ghcr.io/liken-sh/sqlite-operator-deploy
  ref:
    tag: <version>
---
apiVersion: kustomize.toolkit.fluxcd.io/v1
kind: Kustomization
metadata:
  name: sqlite-operator
  namespace: flux-system
spec:
  interval: 1h
  sourceRef:
    kind: OCIRepository
    name: sqlite-operator
  path: ./
  prune: true
  deletionPolicy: Orphan
  wait: true
  timeout: 5m
```

On another OS, add your patch for the
[directory of the copies](#choose-the-directory-of-the-copies) under
`spec.patches`. With `deletionPolicy: Orphan`, the operator and the databases stay
when somebody deletes the `Kustomization`. To remove them, follow
[Remove the operator](#remove-the-operator).

## Remove the operator

Removing the operator removes the databases. First copy the ones that
you need, as [Back up and restore](https://liken.sh/sqlite/docs/guides/back-up-and-restore/)
shows. Then delete things in this order, because each one needs the next
one to finish: the workloads that mount a `Database`, the `Database`
objects, and the operator last. A pod cannot finish its deletion when the
CSI plugin of its node is gone, and a `Database` has a finalizer that only
the operator removes.

List the pods that still mount one:

    kubectl get pods -A -o json | jq -r '.items[]
      | select(any(.spec.volumes[]?; .csi.driver == "sqlite.liken.sh"))
      | "\(.metadata.namespace) \(.metadata.name)"'

When only the keepers are left in that list, delete the `Database`
objects. The command waits while a pod still uses one, and the condition
`Ready` of that `Database` names the pod:

    kubectl delete databases.sqlite.liken.sh --all --all-namespaces

**Use the full name here.** With only `databases`, `kubectl` can delete all
`Database` objects of another operator instead, such as CloudNativePG.

Wait until the keepers are gone too.

Then delete the manifests:

    kubectl delete -n liken-system \
      -f https://liken.sh/sqlite/deploy/network-policy.yaml \
      -f https://liken.sh/sqlite/deploy/node.yaml \
      -f https://liken.sh/sqlite/deploy/peers.yaml \
      -f https://liken.sh/sqlite/deploy/operator.yaml \
      -f https://liken.sh/sqlite/deploy/rbac.yaml \
      -f https://liken.sh/sqlite/deploy/signer.yaml \
      -f https://liken.sh/sqlite/deploy/csidriver.yaml \
      -f https://liken.sh/sqlite/deploy/databasecopies-crd.yaml \
      -f https://liken.sh/sqlite/deploy/databases-crd.yaml \
      -f https://liken.sh/sqlite/deploy/admission-policy.yaml

The operator creates some objects itself, so they stay after you delete
the manifests. Delete them by hand:

    kubectl -n liken-system delete secret sqlite-peer-ca
    kubectl -n liken-system delete lease sqlite-operator
    kubectl delete clustertrustbundles -l sqlite.liken.sh/peer-ca=true

When the operator was deleted first, a deleted `Database` stays in
`Terminating`. Install the operator again to finish it. If you cannot,
remove the finalizer by hand, after you checked that no pod uses the
`Database`:

    kubectl -n example patch databases.sqlite.liken.sh progress --type merge -p '{"metadata":{"finalizers":null}}'

Each node still has the files of the deleted databases under
`/var/lib/liken/pod-storage/sqlite`, or under the path that you chose.
Only a running agent removes them, so they stay now. Delete the directory
on each node when you no longer need them.
