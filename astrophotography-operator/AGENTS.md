# Working on astrophotography-operator

`astrophotography-operator` is a Go Kubernetes operator. `README.md`
says what it is for and describes its kinds.

## How it runs

The operator runs as a `Deployment` in `liken-system`. The pod that
holds the `Lease` watches `Reservation`s with `astrophotography-operator`
as the holder. When a reservation's `status.phase` is `Ready`, the
operator connects to the telescope's INDI server as a client. If the
telescope has a `Guider`, it also connects to PHD2's event server.
The operator uses those connections to run the imaging session.

The `astrophotography-operator-worker` image includes the same binary
and uses `astrometry` as its base. The following workloads run that image.

- A worker `Deployment` in the reservation's namespace mounts the
  outbox and finds the stars of a centering frame.
- A solver `Deployment` for each `Solver` mounts the index files and
  solves one star list at a time.
- A promotion `Job` moves a target's frames from the outbox to the
  archive and appends each one to the target's catalog.

The operator's pod has the sidecar `sky`, from `celestial/sky`, which
computes where a target is and when it rises. Any question to it can go
unanswered. An error of `sky` is never a failure of the target: the
mount stays where it is, and the runner tries again
(`skyquestions.go`).

The operator is the only client of the worker and solver. It reads
the star list from the worker and sends it to the solver, so the
frame stays on the worker's node. The operator records each target's
progress in its status.

## Design

A frame in the archive does not change. So anything that the operator
writes into a frame is hard to change later: the FITS keywords, the
frame's identity, and the suffix that the operator can add to a file
name. The catalog is beside the frames, and a person can read it long
after the cluster is gone. So these rules apply to the catalog:

- A field keeps its name and meaning once the operator writes it.
- The operator never writes a line again.
- A new kind of record goes on a new line.

This component depends on `observatory-operator`.
`observatory-operator` does not depend on this one. This operator
imports `observatory-operator`'s Go packages, so a change to those
packages also runs this component's tests. It reads only what
`observatory-operator` publishes for a reservation's holder.
`observatory-operator/AGENTS.md` describes the contract between them.

## Finding things

- `deploy/` contains the CRDs of `Target` and `Solver`, which are
  written by hand. The tests in `astrophotography/` compare them with
  the Go types through the API server's own validators.
- `astrophotography/fitskeywords_test.go` compares the `Target`'s
  `spec.fitsKeywords` with `observatory-operator`'s field. It also
  compares the keyword names that the field rejects with
  `RefusedFITSKeywords`.
- `astrophotography/example_test.go` checks
  `examples/first-session.yaml` against both operators' CRDs, the Go
  types, and its own references.
