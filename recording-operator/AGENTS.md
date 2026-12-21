# Working on recording-operator

`recording-operator` is a Go Kubernetes operator, and `recorder/` is the
Rust program that its pods and `Job`s run. `README.md` says what they are
for. `recorder/README.md` is the contract between the two, and its
`testdata/` has an example of every file that passes between them. The
tests of both sides read those examples, so change them together.

## How it runs

The operator is one unprivileged `Deployment` in `liken-system`, with
leader election. A pass reads every `Recording`, `Studio`, and `Source`
from the watches' stores and takes each `Recording` one step further.
What a session has reached is in its status and in the objects that it
owns, so a new process continues at any point.

An armed session has one `ResourceClaim` and one pod with a fixed name.
The operator reads the pod's `GET /state` as a stream. A session that
ended has a `Job` that archives it.

## Rules that protect the audio

A session can't be repeated, so check a change against these:

- **Only one process writes to a session's directory.** The archive
  starts after the recorder's pod is gone, and a discard after the pods
  of the archive are gone.
- **`Archived` is `True` only when the report says `complete`.** The exit
  status isn't enough, because the program sees only the volumes. The
  operator also compares the report with what the recorder said during
  the session (`archivereport.go`). `status.startedAt` never moves later,
  because a later start means that the first part is missing
  (`earlieraudio.go`).
- **`status.recorder` never says that no recorder ran when one could
  have.** The operator skips the archive on that basis. If it didn't see
  how a pod ended, it assumes that the pod ran (`recorderrun.go`). It
  writes `Created` before it creates the pod (`refusedcreate.go`).
- **The finalizer goes on before the first pod.** It comes off when the
  archive has everything, or when a person discarded the audio. The one
  exception is a namespace that is being deleted, where no `Job` can be
  created. A lost outbox claim alone isn't enough (`lostoutbox.go`).
- **One `Recording` never stops another.** An error of one is reported
  for it, and the pass goes on. That includes an object that doesn't
  decode (`recordinglist.go`).
- **A newer `Recording` never takes the interface from an older one.**
  Kubernetes gives a claim's device back when no pod uses the claim, so
  the claim doesn't protect the interface while a pod is replaced. The
  operator does (`interfaceholder.go`).

## Finding things

- `snapshot.go` decides when a session can start, and what it records.
- `capture.go` is an armed session, and `finish.go` is one that ended.
- `sessionjob.go` starts the `Job`s and decides when to try again.
- `reasons.go` has the reasons of the conditions. The recorder's own
  reasons pass through. The guide `troubleshoot.md` explains all of them,
  and a test fails when one is missing there.
- `session.go` writes the session file. The recorder refuses a field that
  it doesn't know, so add it there first.
- `fakecluster_test.go` acts as the scheduler, the kubelet, and the `Job`
  controller, and `fakerecorder_test.go` as the recorders.
