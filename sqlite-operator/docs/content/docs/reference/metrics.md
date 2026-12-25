---
title: Metrics
weight: 50
toc: true
---

# Metrics

The agent on each node and the operator serve Prometheus metrics at
`/metrics` on port 9200, following `liken`'s
[shared metrics contract](https://github.com/liken-sh/liken/blob/main/plans/completed/65-prometheus-metrics.md).
The port is plain HTTP, like that of every `liken` component. A metric
has names and counts. It never has a key, a value, or the name of a
table. [Monitor the copies](/docs/guides/monitor/) sets up Prometheus and
a Grafana dashboard, and has examples of alerts. The CSI plugin serves no metrics.

[`SQLITE_METRICS_ADDRESS`](/docs/guides/install/#the-settings) in the
`DaemonSet` and in the `Deployment` sets the address. An empty value turns
the metrics of that process off, and nothing else.

The labels `namespace` and `database` name the `Database`. The label
`peer` names another node. No series of an agent names the agent's own
node, so the `PodMonitor` adds the label `node`.

## The copies

| Metric | Type | What it shows |
|---|---|---|
| `sqlite_copy_ready{namespace, database}` | gauge | 1 when the copy has compared, since its file was opened, with a durable copy that has everything itself. When that took longer than a minute, a second comparison has to follow. With no other durable copy, it is 1 after the same with every other copy. It then stays 1 while the file is open |
| `sqlite_unsent_edits{namespace, database}` | gauge | Edits of this node that no other node has confirmed |
| `sqlite_oldest_unsent_edit_timestamp_seconds{namespace, database}` | gauge | When the oldest unsent edit was made. Absent when there is none |
| `sqlite_commit_to_durable_seconds{namespace, database}` | histogram | The time from a commit to the answer that it is durable. It counts only the edits that a program waited for. A `wait` with `from` equal to `through` has no commit, and does not count |
| `sqlite_rows_total{namespace, database, direction}` | counter | Rows exchanged with other nodes. `direction` is `sent` or `received` |
| `sqlite_rows_waiting_for_schema{namespace, database}` | gauge | Rows of other nodes with a table or a column that this copy does not know yet |
| `sqlite_catch_up_waiting{namespace, database, peer}` | gauge | 1 for each durable node that a request to catch up has waited for longer than 10 seconds |
| `sqlite_merge_lock_seconds{namespace, database}` | histogram | How long the agent held the write lock for one transaction, or to empty the log. A program that writes waits for it |
| `sqlite_copies_without_database` | gauge | Copies on the node that a pod still has, although their `Database` was deleted. Their edits reach no other node. See [A pod has a database that is gone](/docs/guides/troubleshoot/#a-pod-has-a-database-that-is-gone) |

## The comparisons

| Metric | Type | What it shows |
|---|---|---|
| `sqlite_peer_known_timestamp_seconds{namespace, database, peer}` | gauge | When this agent first knew of the copy on the other node, since the agent started |
| `sqlite_comparison_timestamp_seconds{namespace, database, peer}` | gauge | When the last comparison with the other node finished that left out no row. Absent until there is one |
| `sqlite_comparison_differing_rows{namespace, database, peer}` | gauge | Rows that differed in the last comparison |

## Lost and damaged rows

| Metric | Type | What it shows |
|---|---|---|
| `sqlite_lost_records{namespace, database}` | gauge | Lost edits that the copy has a record of, with the records that nobody can read. Each one stays 30 days |
| `sqlite_lost_edits_total{namespace, database, reason}` | counter | Lost edits recorded since the agent started. [Conflicts](/docs/concepts/conflicts/#a-lost-edit-is-recorded) explains each `reason`. `LostUnreadable` is not counted here, because it is a damaged record and no new loss |
| `sqlite_damaged_rows{namespace, database}` | gauge | [Doubtful rows](/docs/guides/damaged-copy/#what-happens-to-a-damaged-row): a disk damaged them, or no trigger saw them, and no edit and no other node replaced them yet. Every copy that has them counts them |
| `sqlite_damaged_rows_found_total{namespace, database}` | counter | Rows that were damaged in this copy, since the agent started. A row that another node has comes back from there, so this can grow while `sqlite_damaged_rows` stays 0 |
| `sqlite_index_checks_total{namespace, database, result}` | counter | Checks of one table and its indexes. See the table below |
| `sqlite_copy_damaged{namespace, database}` | gauge | 1 when SQLite cannot read the file and the agent could not make it again |
| `sqlite_alerts_total{namespace, database, kind}` | counter | What the agent found and a person should know about. See the table below |

The values of `kind` in `sqlite_alerts_total`:

| Kind | `Event` on the `DatabaseCopy` |
|---|---|
| `Damaged` | none, the agent's log has it. The checksum of a row was in the wrong place, and the agent put it back, or another node sent a row that no node can have written. The contents here are whole. When it comes back, check the disks of the nodes |
| `DamagedLostRecord` | `LostRecordDamaged` |
| `Doubtful` | `DamagedRowsFound` |
| `Future` | `FutureStamp` |
| `SameStamp` | `SameStamp` |
| `Site` | none, the agent's log has it. A program or a bad disk changed the stored `site` of the copy. The copy put it back, and no edit is lost |
| `Stray` | `WrittenWithoutTriggers` |
| `TooLarge` | `RowTooLarge` |
| `Unchecked` | `UncheckedRows`, or only `ChecksumsLost` when no row needed the lost list |
| `WentBack` | `WentBack` |

[Look after a damaged copy](/docs/guides/damaged-copy/)
says what each `Event` means, and what to do.

The agent compares each table with its indexes about once a day, one
table at a time on a node. A row that is missing from an index is still
in the table, but a query that uses the index does not find it. The
values of `result` are:

| Result | Meaning | What to do |
|---|---|---|
| `Passed` | The table and its indexes are whole. | Nothing. |
| `Damaged` | The check found damage. The agent then repairs the file, and posts an `Event` on the `DatabaseCopy`. | Check the disk of the node. See [The Events about damage](/docs/guides/damaged-copy/#the-events-about-damage). |
| `LogTooLarge` | The write-ahead log had more than 32 MiB during the check, so the agent stopped it. The table waits for its next turn, about a day later. | Nothing, when it is rare. When it comes back each day, look for a program that keeps a read transaction open or writes a lot at once. `sqlite_log_bytes` shows the size of the log. |
| `CopyClosed` | The agent closed the file during the check, for example because the agent stopped. It checks the table again later. | Nothing. |
| `Failed` | The check ended with another error. The agent repeats it after a minute. After the third time in a row, the table waits for its next turn, about a day later, and the `DatabaseCopy` gets the `Event` `IndexesNotChecked`. | Nothing, when it is rare. After the `Event`, see [The Events about damage](/docs/guides/damaged-copy/#the-events-about-damage). |

The agent's log names the table after `Damaged`, `LogTooLarge`, and
`Failed`. While the disk is full, no check starts.

## The disk

| Metric | Type | What it shows |
|---|---|---|
| `sqlite_file_bytes{namespace, database}` | gauge | The size of the database file |
| `sqlite_log_bytes{namespace, database}` | gauge | The size of the write-ahead log. It grows while a program keeps a transaction open, does long reads that overlap, or writes faster than the disk. The agent empties it when it has more than 64 MiB, and a smaller one keeps its size. See [The log of a copy is large](/docs/guides/troubleshoot/#the-log-of-a-copy-is-large). 0 when the log is empty, or there is none |
| `sqlite_checkpoints_blocked_total{namespace, database}` | counter | Times that a program that was reading kept the agent from moving the whole log into the database. Short reads count too, so look at `sqlite_log_bytes` as well |
| `sqlite_disk_failed{namespace, database}` | gauge | 1 when SQLite could not read or write a file of the copy in the last 25 hours, as [the condition `DiskFailed`](/docs/guides/damaged-copy/#the-condition-diskfailed) says |
| `sqlite_disk_free_bytes` | gauge | Free space on the disk that has the copies |
| `sqlite_disk_reserve_bytes` | gauge | The space that the agent keeps in reserve for a full disk |
| `sqlite_disk_reserve_released` | gauge | 1 when the disk was full and the agent gave up the reserve |

`sqlite_file_bytes` and `sqlite_log_bytes` are both absent for a copy when
its database or its log is a link, a pipe, or anything else than a normal
file. The agent does not follow it. Something replaced the file, so look at the
directory of the copy on that node.

## The links between the nodes

| Metric | Type | What it shows |
|---|---|---|
| `sqlite_peer_link_up{peer}` | gauge | 1 while this agent has a link to the agent of the other node |
| `sqlite_peer_queue_bytes{peer}` | gauge | Bytes that wait for the link |
| `sqlite_peer_sent_bytes_total{peer}`, `sqlite_peer_received_bytes_total{peer}` | counter | Bytes sent to the other node, and received from it |
| `sqlite_peer_refused_total{reason}` | counter | Connections, addresses, and certificates that the agent refused. See the table below |
| `sqlite_messages_dropped_total{reason}` | counter | Messages that the agent dropped. A later comparison sends their rows again. `reason` is `Invalid`, `NoCopy`, `NoDatabaseCopy`, `OtherProtocol`, `Overflow`, or `QueueFull` |
| `sqlite_certificate_expiry_seconds` | gauge | When the agent's certificate expires, in seconds since the epoch |

The reasons of `sqlite_peer_refused_total`:

| Reason | Meaning |
|---|---|
| `NoCredentials` | A connection came before the kubelet wrote the agent's own certificate |
| `ProjectionFailed` | The agent could not read the certificate files |
| `LeafExpired` | The agent's own certificate expired |
| `HandshakeFailed` | A TLS handshake failed |
| `InvalidIdentity` | A certificate of the right CA does not name an agent |
| `NotMember` | The other side is not in the list of the agents' pods. This can happen for a moment while a pod is replaced |
| `InvalidEndpoint` | An entry of the `Service` `sqlite-operator-peers` is not usable |
| `OtherProtocol` | The other agent speaks another version of the protocol |
| `InvalidGreeting`, `InvalidFrame`, `ReadTimeout`, `SocketFailed`, `TooManyHandshakes` | A connection sent something that the agent cannot read, stopped sending, failed, or was one of too many |

## The operator

| Metric | Type | What it shows |
|---|---|---|
| `sqlite_reconcile_duration_seconds{kind}` | histogram | How long one pass over all `Database` objects takes. `kind` is always `Database` |
| `sqlite_reconcile_errors_total{kind}` | counter | Passes in which at least one `Database` failed. The operator's log has the error |
| `sqlite_watch_restarts_total{kind}` | counter | Watches that closed and opened again. `kind` is the plural name of the resource, such as `databases` |

## Both processes

The agents and the operator also export
`liken_build_info{component, version}`, which names the release and is
always 1, and the standard `go_*` and `process_*` series.
