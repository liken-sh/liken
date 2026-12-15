A `Cluster` describes the whole fleet: the release that every machine
runs, which machines are leaders, the network, the time servers, and
how many machines can be unavailable at once. To move every machine to
a new release, edit `spec.version`. [Upgrade the
fleet](/docs/guides/upgrade/) gives the steps.

To give the elected operator ownership of the Flux sync objects, follow
[the transfer guide](/docs/guides/gitops/#transfer-the-sync-objects).
It covers the installed slots, immutable request and recovery procedure.
