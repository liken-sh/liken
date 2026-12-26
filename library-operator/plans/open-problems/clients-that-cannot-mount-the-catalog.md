# Clients that cannot mount the catalog

Open design question.

The catalog reaches a screen because the screen's pod mounts the copy of
its node, a `Database` of `sqlite-operator`. A phone, a web browser on a
laptop, and a Home Assistant integration are no pods, so they cannot read
the catalog. For that reason, Jellyfin stays the app for those devices.

`sqlite-operator` serves no query over the network, and the socket in its
volume answers only pods of the node. One option is a small service of this
operator that reads its node's copy, as the reporter does, and answers
these clients over HTTP. It would only read. It is not built. An earlier
design for a service in the place of all copies is in
[`rejected/a-query-service.md`](../rejected/a-query-service.md).

A client that needs to know only that something changed can already read
the status of each `Library` on the bus. The reporter publishes it
(`publishLibrary` in `reporter.go`).

The chosen path adds a service to the read path for those clients only. A
screen still reads the copy of its own node.
