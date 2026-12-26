# Working on recording-operator

`recording-operator` is a Go Kubernetes operator, and `recorder/` is the
Rust program that its pods and `Job`s run. `screen/` is the Rust program
that draws a studio's state on a monitor. `README.md` says what they are
for.

`recorder/README.md` is the contract between the operator and the
recorder, and `screen/README.md` is the one between `control` and the
screen. The `testdata/` of each has an example of everything that passes
between the two programs. The tests of both sides read those examples, so
change them together.

## How it runs

The operator is one unprivileged `Deployment` in `liken-system`, with
leader election. A pass reads every `Recording`, `Studio`, and `Source`
from the watches' stores and takes each `Recording` one step further.
What a session has reached is in its status and in the objects that it
owns, so a new process continues at any point.

An armed session has one `ResourceClaim` and one pod with a fixed name.
The operator reads the pod's `GET /state` as a stream. A session that
ended has a `Job` that archives it.

A `Recorder` with a screen has a `Deployment` with one pod and two
containers. `control` is the operator's own binary with the argument
`control`. It reads the space bar, creates and disarms `Recording`s, and
serves `GET /screen` on the pod's loopback address. `screen` only draws
what `control` serves. It has no token for the API server, because it
needs none.

The notes of a session's instruments come from a second `ResourceClaim` of
the recorder's pod. With `spec.live`, `control` also shows music between
sessions. It reads the mixer's meters itself (`livefeeds.go`), and a pod of
its own, the listener, reads the keyboards.

With `spec.tuner`, `control` also streams the sound of the session's
`Source` from `audio-api`, all the time, and finds the pitch of the loudest
channels. That is one stream, and so one tap, for each `Recorder`. The screen
gives its one tuner to one of these channels (`history/turn.rs`). `control`
keeps the last quarter of a second in memory and nothing else.

## Rules that protect the audio

A session can't be repeated, so check a change against these:

- **Only a person or a time limit ends a session.** `deadline` in
  `timelimit.go` is the only thing that ends one without a person. It has
  no answer for a limit that is absent, zero, or unreadable, or before the
  first sample, and the session then goes on. `status.endedAt` is set once,
  and a session that has it never starts again.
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

- **The audio never waits for MIDI.** The operator claims only the ports
  that exist when it creates the pod, and starts without the ones that the API
  server refuses. A pod that can't start with its MIDI claim in `midiPatience`
  is replaced by one without it, once for each session. A running recorder is
  never replaced for MIDI (`midiclaim.go`). A pass doesn't wait for the
  watches of the `Synthesizer`s and the `ClusterRoleBinding`
  (`watched.needed`). The recorder refuses a whole session file for one wrong
  field, so `session.go` leaves out what it would refuse about an instrument.

## Rules for the screen and the key

People play or stop playing because of what the screen says:

- **The screen says Ready only when `control` knows it.** When a watch or
  the recorder doesn't answer, the state is `unknown` (`picture.go`).
- **The state comes from the cluster, never from the key.** A press that
  was lost is then visible.
- **The screen is black only when it would say Ready and nothing else.**
  `control` decides that (`dark.go`), and the screen stays lit when the two
  don't understand each other. A press lights the screen before anything
  answers, and there is no key that only wakes it, because that press would
  lose a take.
- **The screen always says what became of the newest session.** That is the
  take that somebody just played (`sessionsOf` in `picture.go`).
- **A session whose audio isn't archived because of a fault stays on the
  screen next to it.** The audio is only in the outbox. Once
  `status.archive.markers` is set, all audio is in the archive, and an edit of
  the markers that fails later is no reason to call the session unsaved
  (`inArchive` in `picture.go`).
- **A press acts at once or never.** A press that `control` kept and sent
  minutes later would record a room that nobody expects to be recorded. A
  `Recording` that waits for the mixer would do the same, so a press creates
  none while the `Studio` has no ready `Source` (`keypress.go`).
- **One press never does two things.** The key does nothing until the
  watch shows the result of the last press. The deadline of that wait is
  there because the answer can be lost (`control.go`). A press that would
  create a `Recording` reads the API server first, because a second
  session would wait for the first one and then start by itself
  (`keypress.go`).

- **A state never waits for the meters.** Levels and notes go out at most
  every 50 ms, and a new state at once (`show` in `control.go`). Nothing in
  the loop waits for the mixer or the listener.
- **A level from the mixer is never on the screen of a session that records
  or is interrupted.** It would say that audio is being saved
  (`drawLive` in `livescreen.go`).
- **Without `spec.live` and `spec.tuner`, nothing listens between
  sessions.** With `spec.live`, no sound is captured either, only levels and
  notes, and the manual says so. The tuner does receive the sound, and nothing
  in `control` may write it anywhere or keep more than the detector needs.
- **The tuner never gets in the way of a session.** The loop takes the last
  result of `tunerfeed.go` and never waits for it. A stream that ends, is
  silent, or sends too much changes `tuner` in the line and nothing else: no
  state, no complaint, no light on a dark screen.
- **The tuner shows no pitch when it has a doubt.** A wrong note is worse than
  none for somebody who turns a peg. The tests of `pitch.go` say how exact it
  is, so run them with `-v` after a change and compare the numbers.

## Finding things

- `snapshot.go` decides when a session can start, and what it records.
- `capture.go` is an armed session, and `finish.go` is one that ended.
- `sessionjob.go` starts the `Job`s and decides when to try again.
- `screen.go` creates the objects of a `Recorder`'s screen, and
  `screenpod.go` is its pod.
- `control.go` is the loop of `control`, `picture.go` turns the objects
  and the recorder's state into a line for the screen, `dark.go` decides
  when the screen goes black, and `keyboard.go` reads the space bar.
- `midiclaim.go` has the MIDI ports of a recorder's pod, `instruments.go`
  says which ports exist, and `notescondition.go` writes `NotesCaptured`.
- `clusteraccess.go` writes the subjects of the bindings that every screen
  shares, and `tuneraccess.go` which `Source`s the tuners may hear.
- `live.go` and `listener.go` create what `spec.live` needs. `liveview.go` is
  what of a `Studio` the screen can show, `livescreen.go` adds it to a line,
  `notebook.go` keeps the notes until a line had them, `remoteclock.go`
  translates the listener's times, and `overview.go` is `GET /overview`.
- `tuner.go` chooses the sound that the tuner needs and adds the pitches to a
  line, `tunerfeed.go` keeps the stream open, `audioaccess.go` is the request
  and the messages of its failures, and `wave.go` reads the header.
- `tunerear.go` chooses the loudest channels and leaves out what a microphone
  hears of its neighbor, `pitchtrack.go` follows one note, and `pitch.go` and
  `period.go` find the pitch of one window. `BenchmarkEar` says what it costs.
- `synthesizer.go` has the fields of `midi-operator`'s `Synthesizer` that
  this program reads. Its Go types are in a `package main`.
- `images.go` chooses the images of the recorder and the screen.
- `reasons.go` has the reasons of the conditions. The recorder's own
  reasons pass through. The guide `troubleshoot.md` explains all of them,
  and a test fails when one is missing there.
- `session.go` writes the session file. The recorder refuses a field that
  it doesn't know, so add it there first.
- `fakecluster_test.go` acts as the scheduler, the kubelet, and the `Job`
  controller, `fakerecorder_test.go` as the recorders, and
  `fakeaudio_test.go` as `audio-api`. The tests of the
  key write the kernel's records to a pipe.
