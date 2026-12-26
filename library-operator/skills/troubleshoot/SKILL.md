---
name: troubleshoot
description: "Find why a Catalog or a Library is not ready, why no Job starts, why nothing is recorded, why a screen lacks a part of the library, and why a pod does not start. Use when a Catalog reports DatabasesNotServed, DatabaseNotReady, ProgressNotImported, or CatchingUp, when a Library reports CatalogNotDurable, when a pod with a sqlite.liken.sh volume stays in ContainerCreating, when a mark or a position does not appear on the screens, when the library-operator pod stays in ContainerCreating while it waits for its bus certificate from mqtt-operator, or when a container of a Job ended for memory with the reason OOMKilled and exit code 137."
---

This skill is the guide at https://liken.sh/library/docs/guides/troubleshoot/, emitted for agents. Before the first command that reaches a cluster, run `kubectl config current-context` and confirm that it names the cluster the person means. A `liken` command that takes a deployment directory reaches that directory's cluster, whatever the context is.

# Troubleshoot

Start with the objects. The conditions say what is true now, and the
`Event`s say what changed in the last hour:

    kubectl -n media get catalogs,libraries
    kubectl -n media describe catalog media
    kubectl -n media describe library movies
    kubectl -n media get databases.sqlite.liken.sh,databasecopies.sqlite.liken.sh

## DatabasesNotServed

The cluster does not know the kind `Database`, so `sqlite-operator` is not
installed. No pod or `Job` that needs the catalog starts. Follow
[its install guide](https://liken.sh/sqlite/docs/guides/install/). The
`Catalog` continues by itself after that.

## DatabaseNotReady

One of the two [`Database`s](https://liken.sh/library/docs/guides/catalog/#the-two-databases) of
the `Catalog` is not `Ready`. The message has the `Database`'s own words.
Look at it and at its keepers:

    kubectl -n media describe databases.sqlite.liken.sh media-catalog media-progress
    kubectl -n media get pods -l sqlite.liken.sh/database-uid -o wide

The usual causes:

- **Fewer nodes match than `copies` says.** The column `Shortage` of the
  `Database` is `True`. Without a `nodeSelector`, only nodes with the label
  `node-role.kubernetes.io/control-plane` match, and some clusters show no
  such node. [Choose the nodes](https://liken.sh/library/docs/guides/catalog/#choose-the-nodes) in
  the `Catalog`, or lower `copies`.
- **A keeper is `Pending`.** Its node has a taint that
  `spec.storage.tolerations` does not name, or is cordoned or full. The
  pod's `Event`s say which.
- **A durable node is off.** See
  [What happens when a node is away](https://liken.sh/library/docs/guides/catalog/#what-happens-when-a-node-is-away).

[A `Database` is not ready](https://liken.sh/sqlite/docs/guides/troubleshoot/#a-database-is-not-ready)
explains every reason of a `Database`. Change the copies on the `Catalog`,
and not on the `Database`, because the operator changes the `Database`
back.

## CatchingUp

The reporter or the recorder runs, and waits until its copy has every
durable row. On a node with a new copy, this takes as long as the copy
fills. When it stays, a durable copy that has to answer is on a node that
is off. The condition `CaughtUp` of each copy names the nodes that it waits
for:

    kubectl -n media describe databasecopies.sqlite.liken.sh
    kubectl -n media logs media-reporter
    kubectl -n media logs media-recorder

Start the node again. When it will not return, follow
[A machine that is gone for good](https://liken.sh/sqlite/docs/guides/place-the-copies/#a-machine-that-is-gone-for-good).

## ProgressNotImported

The cluster has the claim `<catalog>-progress` of a release with Corrosion,
and the watch history in it was not moved. Nothing is recorded. Do not
delete the claim before you read
[Upgrade from a release with Corrosion](https://liken.sh/library/docs/guides/upgrade-from-corrosion/#progressnotimported),
because it can have the only copy of the watch history.

## CatalogNotDurable

`Ready` of a `Library` has this reason while the `Database` of the catalog
is not `Ready`. No `Job` that uses the catalog starts, because it could not
make its rows durable. A `Job` that already runs waits for up to 30 minutes
at its end. See [DatabaseNotReady](#databasenotready). The operator starts
the `Job`s that are due when the `Database` is `Ready` again.

## A mark or a position does not appear

The recorder writes the watch history, and the screens read their own
copies of it. Check in this order:

1. The `Catalog` is `Ready`. Its reason says when nothing is recorded.
2. The recorder runs, and its log shows no error:

       kubectl -n media get pod media-recorder
       kubectl -n media logs media-recorder

3. The copy of the screen's machine is `Ready`, as in the next section.

While the recorder is away, the bus keeps marks and recommendations, and
the recorder writes them when it is back. The position of a film is not
kept, so a film that ended in that time is at its last recorded place.

## A screen lacks a part of the library

A screen draws what the copy of its machine has. A machine that never had a
copy fills it, and
[a mark in the strip](https://liken.sh/library/docs/guides/browser/#when-the-catalog-is-still-arriving)
shows how far it is. When it stops, look at the copy of that machine:

    kubectl -n media get pod living-room-media-browser -o wide
    kubectl -n media get databasecopies.sqlite.liken.sh --field-selector spec.node=<node>

The columns `Ready` and `Damaged` say what is wrong, and
[A copy is not ready](https://liken.sh/sqlite/docs/guides/troubleshoot/#a-copy-is-not-ready)
explains each reason. `library_browser_store_rows` and
`library_browser_store_expected_rows` in
[the metrics](https://liken.sh/library/docs/reference/metrics/) show how many rows are missing.

When the screen has every row and a title is missing, the title is not in
the catalog. Look at the [`Library`](https://liken.sh/library/docs/guides/libraries/) and at
[its last scan](https://liken.sh/library/docs/guides/scanning/).

## A pod waits for its database

A pod of a `Job`, a screen, the reporter, or the recorder has a volume of
the CSI driver `sqlite.liken.sh`. While the volume cannot be mounted, the
pod stays in `ContainerCreating`, and its `Event`s have the cause:

    kubectl -n media describe pod living-room-media-browser

[A pod does not start](https://liken.sh/sqlite/docs/guides/troubleshoot/#a-pod-does-not-start)
in the manual of `sqlite-operator` explains each one. When the message says
that the driver is not in the list of registered CSI drivers, the pod of
the `DaemonSet` `sqlite-operator-node` does not run on that node.

## A container of a Job killed for memory

The kernel ends one container of a pod that passes its memory limit,
and the pod's other containers keep running. A `Job` of a walk or a
phase fails with that container, and `Ready` reports `JobFailed` and
names the `Job`. The container's state names the reason:

    kubectl -n media get pods
    kubectl -n media get pod <pod> -o jsonpath='{range .status.containerStatuses[*]}{.name}{": "}{.state.terminated.reason}{"\n"}{end}'
    kubectl -n media describe pod <pod>

`describe` shows that container as `Terminated`, with `Reason:
OOMKilled` and `Exit Code: 137`. A container that restarted shows the
same reason in its last state.

Raise the memory limit of the container that ended, under its name in
`spec.containers`. A `probe` that ended gets
`spec.containers.probe.limits.memory`:

    spec:
      containers:
        probe:
          limits:
            memory: 1Gi

Raise the request beside the limit when the container holds that much
memory all the time, because the scheduler places the pod by its
request. A `Job` keeps the pod template it was created with, so delete
the `Job` of a walk or a phase, and the next pass creates the `Job` that
is due from the `Library` with the new numbers. [Running on a small
machine](https://liken.sh/library/docs/guides/small-machines/#change-the-numbers-of-a-container)
gives the numbers of each container and how to apply a change to a
worker.

## The operator waits for its bus certificate

The `library-operator` pod has a `podCertificate` volume,
`mqtt-certificate`, and mqtt-operator signs the certificate in it, not
`library-operator`. The kubelet starts none of the pod's containers
until it has written the certificate. So when mqtt-operator is not
running, each new `library-operator` pod stays in `ContainerCreating`,
also a pod that replaces one after a node restart or an upgrade. A pod
that already runs keeps its certificate and its connection to the bus.
The pods that the operator creates with a connection to the bus have
the same volume, and they wait the same way.

The kubelet posts a `FailedMount` `Event` on the waiting pod with the
message `credential bundle is not issued yet`, and the
`PodCertificateRequest` of the pod stays pending:

    kubectl -n liken-system describe pod -l app=library-operator
    kubectl -n liken-system get podcertificaterequests

Start mqtt-operator again. It signs the pending request, and the
kubelet tries the mount again after a wait of up to 2 minutes. The
API server deletes a request 15 minutes after it was created, and
the kubelet then creates a new request for the pod, so a pod also
starts after a long stop of mqtt-operator. You do not need to delete
the pod.

When mqtt-operator refuses the certificate, the request ends `Denied`
or `Failed`, and the pod has a `Warning` `Event` with the reason
`MQTTCertificateDenied` or `MQTTCertificateFailed`. A refusal is final
for that pod, because the kubelet does not request the certificate
again. Correct the cause that the `Event` gives, and then delete the
pod, so its `Deployment` creates a new pod with a new request:

    kubectl -n liken-system delete pod -l app=library-operator

[mqtt-operator's troubleshooting guide](https://liken.sh/mqtt/docs/guides/troubleshoot/#a-pod-waits-for-its-certificate)
gives each reason of a refusal.
