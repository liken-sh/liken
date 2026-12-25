---
title: Guides
weight: 10
---

# Guides

[Install the operator](/docs/guides/install/) installs the resource
definitions, the operator, and the agent and CSI plugin of each node.
[Add a database to a Deployment](/docs/guides/add-a-database/) declares
a `Database` and runs a program that opens it.
[Change the schema](/docs/guides/change-the-schema/) lists what a
schema can have, and adds a table or a column.
[Wait until a write is safe](/docs/guides/safe-writes/) waits until a
write is on enough disks, and reads it on another node.
[Follow the changes](/docs/guides/follow-changes/) reads only the rows
that changed since the last time.
[Place the durable copies](/docs/guides/place-the-copies/) chooses the
nodes that keep the data, adds, drains, and removes a node, and removes
a copy.
[Back up and restore](/docs/guides/back-up-and-restore/) copies a
database to a file, and brings rows back from one.
[Monitor the copies](/docs/guides/monitor/) lets Prometheus read the
metrics, and has examples of alerts.
[Troubleshoot](/docs/guides/troubleshoot/) lists the conditions and
`Event`s with their causes and what to do.
[Look after a damaged copy](/docs/guides/damaged-copy/) explains what the
agent repairs by itself, and what to do when a disk fails.

From the third guide on, the examples use a `Database` named `progress` with
the table `plays`, in the namespace `example`. The
[reference of the `Database`](/docs/reference/databases/) has its manifest.
