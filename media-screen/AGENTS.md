# Working on media-screen

This directory contains `media-screen`, a Rust crate. `README.md` says
what it is for and describes its modules.

## How it runs

The crate runs inside the process of each screen client that links it
through a path dependency. `media-operator`'s idle screen in
`media-operator/idle/` and `library-operator`'s media browser in
`library-operator/media-browser/` are examples. To list every client,
run `grep -rl --include=Cargo.toml media-screen .` at the top of the
repository. A change here reaches each client in the same commit, so
run the tests of the crate and of each client. For the clients above,
run `make test` here, `make test-rust` in `media-operator/`, and
`make test` in `library-operator/media-browser/`.

## Design

Put behavior shared by every client in this crate, such as the fade
and off timers, the screen's sleep and wake behavior, and the focus
check that drops input for another `Player`. Keep behavior specific
to one client in that client. For example, `media-operator` handles
volume keys and publishes the volume level. Keep window libraries out
of this crate so each client can use its own toolkit.

`mqtt-client` connects to the broker and decides what an outage does to
each message. A rule about the connection itself, such as the backoff
or the pod's certificate, belongs there. The `Screen` rules say only
whether a publish is retained, and the reader sends a retained one as
`state` and any other as `event`.

The crate provides the labels for track languages (`language`),
subtitle roles (`tracks::subtitle`), and formats (`tracks::format`).
The media browser uses them before playback, and
`media-operator/display/` uses them during playback, so both show the
same names. `tracks::choice` has the rule that chooses the subtitle
track. `media-operator`'s command sidecar sets the track of a film with
it, and the media browser marks that track on a movie's page. The cases
are in `testdata/subtitle-rule.json`.

## Finding things

- `src/wiring.rs` and `media-operator/wire.go` declare the same
  environment variables, so a change to one needs the same change in
  the other.
