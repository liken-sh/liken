# Clients that cannot run an agent

The catalog reaches a screen because the screen runs a Corrosion
sidecar. A phone, a web browser on a laptop, and a Home Assistant
integration run no sidecar, so they cannot read the catalog. For that
reason, Jellyfin stays the app for those devices.

Corrosion's HTTP API listens only on loopback
(`corrosion/config.toml`). One option is to expose an agent's API
read-only to these clients. Another is Corrosion's experimental
PostgreSQL wire-protocol listener, which would let a Postgres client
read the catalog. Neither is built.

A client that needs to know only that something changed can already
read the status of each `Library` on the bus. The catalog pod's
reporter publishes it (`publishLibrary` in `reporter.go`).

The chosen path adds a service to the read path for those clients
only. A screen still reads its own copy of the catalog file.
