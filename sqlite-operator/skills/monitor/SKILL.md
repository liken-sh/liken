---
name: monitor
description: "Collect the metrics of sqlite-operator with the PodMonitors of its monitoring component or with another Prometheus, read its Grafana dashboard, and start from example alerts for edits that are only on one node, damaged copies, nodes that did not compare, a failed or full disk, a log that grows, and an expiring certificate. Use when setting up monitoring for replicated SQLite databases, when the namespace label of a series is liken-system, when the dashboard is missing or empty, or when one of the example alerts fires."
---

This skill is the guide at https://liken.sh/sqlite/docs/guides/monitor/, emitted for agents. Before the first command that reaches a cluster, run `kubectl config current-context` and confirm that it names the cluster the person means. A `liken` command that takes a deployment directory reaches that directory's cluster, whatever the context is.

# Monitor the copies

The agent on each node serves metrics on port 9200. They show the edits
that are not on another node yet, the comparisons between the copies,
and the state of the disk. The operator serves a few about its own work
on the same port of its pod. [Metrics](https://liken.sh/sqlite/docs/reference/metrics/) lists all
of them.

## Collect the metrics

If you run the prometheus-operator, add the component `deploy/monitoring`
to your `kustomization.yaml`, next to the base. It has a `PodMonitor` for
the agents and one for the operator, both in `liken-system`, and
[a Grafana dashboard](#the-dashboard) in the namespace `monitoring`:

```yaml
resources:
  - https://github.com/liken-sh/liken//sqlite-operator/deploy?ref=<version>
components:
  - https://github.com/liken-sh/liken//sqlite-operator/deploy/monitoring?ref=<version>
```

If you run another Prometheus, scrape port 9200 of the pods with the
label `app: sqlite-operator-node`, and of the pod with the label `app:
sqlite-operator`, in `liken-system`. Copy the name of the pod's node into
the label `node`, because the alerts below use it.

A scrape through a `PodMonitor` sets the label `namespace` to the
namespace of the scraped pod, which is `liken-system`. Prometheus then
stores the namespace of the `Database` as `exported_namespace`. The
queries on this page use that name. When your scrape sets no `namespace`,
or honors the labels of the target, write `namespace` in its place.

## The dashboard

The component also has the dashboard `sqlite-operator`, as the `ConfigMap`
`sqlite-operator-dashboard` in the namespace `monitoring`. It has the label
`grafana_dashboard: "1"`, and the Grafana of the kube-prometheus-stack
loads every `ConfigMap` with that label. With another Grafana, import
[the file](https://github.com/liken-sh/liken/blob/main/sqlite-operator/deploy/monitoring/dashboards/sqlite-operator.json).

When your monitoring is in another namespace, change the one of the
`ConfigMap` with a patch in your `kustomization.yaml`:

```yaml
patches:
  - target:
      kind: ConfigMap
      name: sqlite-operator-dashboard
    patch: |-
      - op: replace
        path: /metadata/namespace
        value: <namespace>
```

Each row of the dashboard answers one question. Read it from the top:

| Row | What to look at |
|---|---|
| Is anything wrong now? | Each number is 0 when all is well. The table below them has one line for each copy, so it shows which copy it is. |
| Which edits are on one node only? | The age of the oldest edit that no other node has. |
| How long until an edit is durable? | How long the programs that asked for it waited, as the median and the 99th percentile. |
| Do the copies agree? | The time since the last comparison, and how many rows differed in it. |
| Do the nodes reach each other? | Links that are down, and connections that an agent refused. |
| What does it cost? | Rows and bytes sent, the time in which the agent held the write lock, the files, the disk, and the memory and CPU of the agents. |
| The operator and the versions | The version of each agent, failed passes of the operator, and the certificates. |

A `Database` with one copy, as on a cluster with one node, has no other
node to send its edits to. All its edits stay unsent, and this is no fault.
The table shows them, and 0 under "Other copies". The panels about edits on
one node only and about comparisons leave such a `Database` out.

When an agent is down, its copies are missing in every panel. So look at
"Agents down" first.

The dashboard uses `exported_namespace`, as the queries on this page do. It
stays empty with a scrape that gives the label another name.

## Example alerts

Each of these says that a person has something to do. Adjust the times
to your cluster.

```yaml
apiVersion: monitoring.coreos.com/v1
kind: PrometheusRule
metadata:
  name: sqlite-operator
  namespace: liken-system
spec:
  groups:
    - name: sqlite-operator
      rules:
        - alert: SQLiteEditsNotSent
          # A copy with no other copy to send to has unsent edits all the
          # time, so the second part leaves it out.
          expr: |-
            time() - sqlite_oldest_unsent_edit_timestamp_seconds > 15 * 60
            and on (exported_namespace, database, node) sqlite_peer_known_timestamp_seconds
          for: 1m
          labels:
            severity: warning
          annotations:
            summary: Edits of {{ $labels.exported_namespace }}/{{ $labels.database }} are only on the node {{ $labels.node }}
            description: The oldest of them is more than 15 minutes old. If the disk of the node fails now, they are lost. Check the link between this node and the others.
        - alert: SQLiteSameStamp
          expr: sqlite_lost_edits_total{reason="LostSameStamp"} > 0
          labels:
            severity: critical
          annotations:
            summary: Two different edits of {{ $labels.exported_namespace }}/{{ $labels.database }} have the same stamp
            description: This happens when a database file went back in time and the node did not notice, as after a restore of a virtual machine's snapshot with its memory. The edit that lost is in the table liken_lost. The alert ends when the agent restarts.
        - alert: SQLiteDamaged
          expr: sqlite_copy_damaged > 0
          for: 15m
          labels:
            severity: critical
          annotations:
            summary: The copy of {{ $labels.exported_namespace }}/{{ $labels.database }} on the node {{ $labels.node }} is damaged
            description: SQLite cannot read the file, and the agent did not make it again within 15 minutes. Check the disk of the node, and the condition Damaged of the DatabaseCopy.
        # Every copy that has the rows counts them, so this is one alert for a
        # database, not one for each node.
        - alert: SQLiteRowsDamaged
          expr: max by (exported_namespace, database) (sqlite_damaged_rows) > 0
          for: 15m
          labels:
            severity: critical
          annotations:
            summary: Rows of {{ $labels.exported_namespace }}/{{ $labels.database }} can have wrong contents
            description: A disk damaged them, or a program wrote them with its triggers off, and no node in reach has other contents. Write the rows again, or bring back a node that has them.
        # A peer that never finished a comparison has no time of one, so the
        # time when the agent first knew of it counts.
        - alert: SQLiteNotCompared
          expr: |-
            time() - (
              sqlite_comparison_timestamp_seconds
              or sqlite_peer_known_timestamp_seconds
            ) > 24 * 60 * 60
          labels:
            severity: warning
          annotations:
            summary: The nodes {{ $labels.node }} and {{ $labels.peer }} did not compare {{ $labels.exported_namespace }}/{{ $labels.database }} for a day
            description: A difference between the two copies stays unknown until they do. If the node {{ $labels.peer }} is gone for good, make sure that the machine is off, and delete its Node.
        - alert: SQLiteCopyWithoutDatabase
          expr: sqlite_copies_without_database > 0
          for: 15m
          labels:
            severity: warning
          annotations:
            summary: A pod on the node {{ $labels.node }} writes to a database that was deleted
            description: Its edits reach no other node. The pod has the Event SQLiteDatabaseGone. Start it again to mount the present Database.
        # A bad disk can fail for several databases, so this is one alert for
        # a node.
        - alert: SQLiteDiskFailed
          expr: max by (node) (sqlite_disk_failed) > 0
          labels:
            severity: critical
          annotations:
            summary: SQLite could not read or write a file on the node {{ $labels.node }}
            description: The alert ends 25 hours after the last error. The condition DiskFailed of the DatabaseCopy has the error, and the kernel log of the node can name the disk. If the error comes back, replace the disk.
        - alert: SQLiteDiskFull
          expr: sqlite_disk_free_bytes < sqlite_disk_reserve_bytes or sqlite_disk_reserve_released > 0
          for: 5m
          labels:
            severity: critical
          annotations:
            summary: The disk of the databases on the node {{ $labels.node }} is full
            description: Programs cannot write, and the copies cannot take the edits of other nodes. Free some space on the disk.
        - alert: SQLiteLogLarge
          expr: sqlite_log_bytes > 1024 * 1024 * 1024
          for: 15m
          labels:
            severity: warning
          annotations:
            summary: The log of {{ $labels.exported_namespace }}/{{ $labels.database }} on the node {{ $labels.node }} is {{ $value | humanize1024 }}B
            description: A program on this node keeps a transaction open, does long reads that overlap, or writes faster than the disk, so the agent cannot empty the log. It can fill the disk. Find the program.
        - alert: SQLiteCertificateExpires
          expr: sqlite_certificate_expiry_seconds - time() < 7 * 24 * 60 * 60
          for: 1h
          labels:
            severity: warning
          annotations:
            summary: The certificate of the agent on the node {{ $labels.node }} expires within 7 days
            description: The kubelet renews it long before that, so the operator does not sign. The other nodes refuse this one after it expires. Check the operator and its PodCertificateRequests.
        - alert: SQLiteReconcileFails
          expr: increase(sqlite_reconcile_errors_total[15m]) > 5
          for: 15m
          labels:
            severity: warning
          annotations:
            summary: The operator cannot bring every Database up to date
            description: It tries again every 10 seconds. The log of the Deployment sqlite-operator has the error.
```

What to do for each one is in these sections:

| Alert | Section |
|---|---|
| `SQLiteEditsNotSent` | [The nodes do not reach each other](https://liken.sh/sqlite/docs/guides/troubleshoot/#the-nodes-do-not-reach-each-other) |
| `SQLiteSameStamp` | [The other Events of a DatabaseCopy](https://liken.sh/sqlite/docs/guides/damaged-copy/#the-other-events-of-a-databasecopy) |
| `SQLiteDamaged` | [Look after a damaged copy](https://liken.sh/sqlite/docs/guides/damaged-copy/) |
| `SQLiteRowsDamaged` | [A damaged row that no other node has](https://liken.sh/sqlite/docs/guides/damaged-copy/#a-damaged-row-that-no-other-node-has) |
| `SQLiteNotCompared` | [The nodes do not reach each other](https://liken.sh/sqlite/docs/guides/troubleshoot/#the-nodes-do-not-reach-each-other) |
| `SQLiteCopyWithoutDatabase` | [A pod has a database that is gone](https://liken.sh/sqlite/docs/guides/troubleshoot/#a-pod-has-a-database-that-is-gone) |
| `SQLiteDiskFailed` | [The condition `DiskFailed`](https://liken.sh/sqlite/docs/guides/damaged-copy/#the-condition-diskfailed) |
| `SQLiteDiskFull` | [The disk is full](https://liken.sh/sqlite/docs/guides/troubleshoot/#the-disk-is-full) |
| `SQLiteLogLarge` | [The log of a copy is large](https://liken.sh/sqlite/docs/guides/troubleshoot/#the-log-of-a-copy-is-large) |
| `SQLiteCertificateExpires` | [The agent does not start](https://liken.sh/sqlite/docs/guides/troubleshoot/#the-agent-does-not-start) |
| `SQLiteReconcileFails` | [A Database is not ready](https://liken.sh/sqlite/docs/guides/troubleshoot/#a-database-is-not-ready) |

An agent that is down serves no metrics, so also alert on `up == 0` for
the job, and on a `Database` whose condition `Ready` is not `True`, if
your cluster exports the conditions of custom resources.

## Other things to watch

- `rate(sqlite_lost_edits_total{reason="LostToLaterEdit"}[1h])` shows
  how often two nodes edit the same row. When it grows, look at
  [the design of the tables](https://liken.sh/sqlite/docs/concepts/conflicts/#a-schema-that-avoids-conflicts).
- `histogram_quantile(0.99, rate(sqlite_commit_to_durable_seconds_bucket[5m]))`
  is how long programs wait for a durable write.
- `sqlite_damaged_rows_found_total` is over 0 when a disk damaged rows since
  the agent started, also when the other nodes had them all. The disk of the
  node needs a look.
- `sqlite_index_checks_total{result="Damaged"}` increases when the daily
  check of the indexes found damage. The agent repairs the file, but the
  disk of the node needs a look.
  [Metrics](https://liken.sh/sqlite/docs/reference/metrics/#lost-and-damaged-rows) explains the
  other results.
- `sqlite_rows_waiting_for_schema` is over 0 for a moment during a
  change of the schema. When it stays, a node did not take the change.
