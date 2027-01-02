# 15, The solver and the outbox in Rust

Proposed on 2027-01-02. Built on 2027-01-02: the rename, the program `frames` with its image, and the
crate of `plate-solver`'s questions. A session on the simulators has not run, and neither has a
comparison of both programs on the file system of a real outbox. This is the part of
`astrophotography-operator` in [root plan
112](../../../plans/112-go-for-the-operators-and-rust-for-their-programs.md). It reverses one decision
of [plan 12](12-the-sky-and-the-solver-come-from-celestial.md), that the worker and the solver stay
modes of the Go binary.

## The problem

Two modes of the operator's binary run in pods beside `plate-solver`. `solver` answers where a list
of stars points. `worker` mounts the outbox of a `Reservation`, and answers which frames are in it,
how much space is free, and which stars a frame has. Neither calls the Kubernetes API.

- **`worker` names no task.** Every pod is a worker of something. A person who reads
  `WorkerNotReady` in a `Target`'s condition has to look up that it's about the outbox.
- **The questions to `plate-solver` exist in two languages.** The server is in Rust. Only these two
  modes use its Go client and the fake of that client, which takes its answers from the Rust tests
  so that the two can't disagree.

## `worker` becomes `outbox`

The pod is the one thing that reads a reservation's outbox for the operator, and the conditions and
`Event`s beside it already use that word: `OutboxFull`, `AstrophotographyNoOutbox`.

| Today | After |
| --- | --- |
| The mode `worker` | `outbox` |
| The container `worker`, and the label `astrophotography.liken.sh/worker` | `outbox`, and `astrophotography.liken.sh/outbox` |
| `Imaging` `False` with `WorkerNotReady` | `OutboxNotReady` |
| The `Event` `AstrophotographyWorkerPending` | `AstrophotographyOutboxPending` |
| "the worker" in the messages, the CRD, and the manual | "the outbox pod" |

The `Deployment` and its `Service` are named `<Reservation>-outbox`. The manual of
`observatory-operator` names the worker too, and changes with it. The rename and the change of
language are separate commits, because a person sees the first one and not the second.

`OutboxNotReady` means that the pod doesn't answer yet. `OutboxFull` means that it answered and that
too little space is free.

## Both modes in Rust

**Why plan 12's decision no longer holds.** It kept the modes in Go because the operator is in Go,
and the alternative that it weighed was the whole operator in Rust. Root plan 112 draws the line
elsewhere: everything that isn't an operator is in Rust. The operator stays in Go, with its clients
for INDI and PHD2, for the reasons that plan 12 gives.

**They need less memory on small machines.** The outbox pod runs on the computer at the telescope,
which is often the smallest machine of a cluster. On a workstation on 2027-01-02, a Go program of
ours that only waits had 3.8 MB of memory of its own, and a Rust program 0.5 MB. [What was
measured](#what-was-measured) has the numbers of these two modes.

- **One program with the modes `solver` and `outbox`.** It is the crate `frames/`.
- **An image of its own, `astrophotography-operator-frames`.** The program has 1.7 MB and the
  operator's binary 32.4 MB, and a solver pod can run on a machine that needs nothing else of the
  operator. The operator makes the name of the image from its own, with the same tag, as
  `media-operator` does for its player. So the two always have the same version, and nobody sets
  another tag. A person who mirrors our images has one more to copy, and a person who names the
  operator's image by a digest alone sets
  `ASTROPHOTOGRAPHY_FRAMES_IMAGE`.
- **It's a program of its own beside `plate-solver`.** That server knows neither the layout of an
  outbox nor this operator's API, and it stays so.
- **The types of `plate-solver`'s questions become a small crate beside the server,** which the
  server and this program both link. The Go client and its fake go away with their last users.

## What stays the same

- **The HTTP API between the operator and its pods:** `/solve`, `/catalog`, `/extract`, `/outbox`,
  and `DELETE /centering/<FRAMEID>`, their JSON, and their statuses. 503 still means that the same
  request can succeed later. The operator has Go types for this API that are its own.
- **The layout of the outbox.** The operator and `promote` go on using the Go package `outbox` for
  it. The program lists frames by the same paths, and deletes only centering frames. The Go mode
  entered a directory that was a link when it looked for a centering frame. The program doesn't, so a
  link can't lead a delete out of the outbox.
- **The pods:** their probes, mounts, and user, and no token for the API server.
- **A frame that isn't complete yet** isn't a failure of the frame. The operator asks again.

`promote` stays in Go. It names a frame by the same code as the operator, and two copies of that
rule could put one frame into the archive under two names.

## Set aside

- **`plate-solver` answers the operator itself, over TCP.** That saves a container, but it puts this
  operator's API into `celestial/`. The two change for different reasons.
- **The word `worker` for another release, beside the new one.** A condition with two names helps
  nobody.

## Proof

- **The same answers.** The Go modes write their responses for recorded requests into `testdata/`: a
  solved frame, one that matches nothing, a frame that is still being written, one that is gone, a
  path outside the outbox, and a `plate-solver` that doesn't answer. The tests of the program and of
  the operator's client read the same files.
- **An outbox on a real file system** gives the same list and the same free space from both
  programs.
- **A session on the simulators,** from the slew to the archive, with a `plate-solver` that restarts
  in the middle.
- **Memory** of both pods, before and after, on one machine.

## What was measured

On 2027-01-02, on one machine, with a server in the place of `plate-solver` that gives 5000 stars.
The memory is what the process has of its own (`Pss_Anon`), in kB.

| | Go | Rust |
| --- | --- | --- |
| `solver`, after the start | 4880 | 188 |
| `solver`, after 100 probes and 50 solves | 8696 | 336 |
| `outbox`, after the start | 5084 | 208 |
| `outbox`, after 100 lists of 200 frames and 50 extractions | 9784 | 328 |
| The binary | 32,411,808 bytes | 1,662,856 bytes |

The pods ask for 4 MiB of memory for the program, and asked for 32 MiB before.
