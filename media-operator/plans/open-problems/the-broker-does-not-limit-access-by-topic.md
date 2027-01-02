# The broker does not limit access by topic

Open problem, narrowed on 2026-12-13. The managed media broker
checks each client's certificate. It has no rules for which media
topics that client may read or write. For example, a remote reader
needs to read its key table, but the broker also lets it replace
the table another remote reads.

Separate brokers and a `Bridge` can limit which messages cross
between systems. Clients on the same broker still need a way to
distinguish who may publish a command, report status or change a
key table.

## Evidence

- [`mosquittoConfig`](../../../mqtt-operator/managed.go) requires a
  certificate on the TLS listener and uses its identity as the
  username. It configures no topic access rules.
- [`busClient.connect`](../../clientgate.go) gives media client pods
  in one namespace the same `media-client` ServiceAccount. Each pod
  gets its own certificate, but the certificates name the same
  account. A rule based on that name alone cannot tell two remotes
  apart.
- [The remote reader](../../sidecar/src/remote.rs) subscribes to its own keys
  and publishes events. [Playback](../../input.go) also publishes
  commands, so a rule that allows only remote readers to send
  commands would break playback.

## What a fix has to decide

Which clients may read and write each topic, and how will the
broker identify them? A rule per role could separate the publisher
of key tables from their readers. Limiting a reader to one
`Remote`, or a playback pod to one `Play`, would also require an
identity the broker can tie to that resource.

Account for the library clients on the same bus and for commands
from authorized integrations. Check that each client can still do
its work and that one remote cannot change another's key table.
