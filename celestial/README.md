# celestial

[`celestial`](https://github.com/gaker/celestial) is a set of Rust
crates by Greg Aker for positional astronomy, star catalogs, and plate
solving. The components here put those crates to work in a cluster.
They are part of `liken`, and Greg doesn't maintain or publish them.

- [`sky/`](sky/) answers questions about positions and time: where a
  target is, when it rises, and when the night gets dark.
- [`star-catalog/`](star-catalog/) publishes the Gaia stars that a
  plate solver matches against, as images that contain only data. The
  data has its own license, which doesn't allow commercial use.

`sky` is a small server. It runs as a sidecar in the pod that needs it,
and answers over a Unix socket. It is for
[`astrophotography-operator`](../astrophotography-operator/) and
[`observatory-operator`](../observatory-operator/).
