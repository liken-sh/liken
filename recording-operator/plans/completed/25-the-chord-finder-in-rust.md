# 25, The chord finder in Rust

Built on 2026-12-31. These drills haven't run: a mixer and a splitter on a real cluster, the time
from a strum to its name before and after, an update from the Go programs, and a mixer that goes off
and on.

This is the second program of [root plan 111](../../../plans/completed/111-the-studio-in-rust.md), which has the
reasons, after [the tuner](24-the-tuner-hears-pipewire.md).
[`recorder/CHORDS.md`](../../recorder/CHORDS.md) is the contract. Nobody at the screen should notice
the change.

## The programs

- **`chord-ear/` is a crate without files, threads, or clocks.** It has the arithmetic of the Go
  packages `chordear` and `chordnet`, the net of the program, and the example `pack`, which makes
  the files of another net. The mathematical functions of glibc and of Go differ in the last bits of
  their results, so the crate's numbers do too. The names and their times were the same in
  4,240 made-up songs, strums, melodies, and noises that both programs got.
- **One thing isn't the same.** The Go package never dropped a sample of its lowest octave while a
  song went on, which took 5 MB for each hour. The crate drops them. Nothing reads them.
- **`recorder chords` hears the `Source` with the crate `hearing/`,** as the tuner does. PipeWire
  says when a sample arrived. The Go program took 80 ms from the time at which a block came from
  `audio-api`, the middle of 61 to 106 ms that somebody had measured.
- **A bug ends the program.** A panic on any thread of the chord finder or the tuner ends the
  process, as in Go, and the kubelet starts it again. Otherwise the other threads would go on, and a
  program that hears nothing would look healthy.
- **The thread of the sound shares only its results.** Its arithmetic takes most of the time on a
  machine that is too slow, and a reader still gets each line at once.
- **A loss of up to a second in the middle of a song counts as silence,** because PipeWire says how
  long it was. The Go program only knew that its connection ended, and began another song.
- **A line goes out when something changed, and otherwise once a second.** The Go program meant to do
  the same, but its rounding of the times made each block of a chord that sounds a change, so it could
  send 20 lines a second.
- **No line has a `form`.** The field `form` had no writer in
  the Go program, because its ear never filled it. `control` still reads it.
- **`recorder name-chords` writes the same bytes** for every name that Kubernetes allows.

## The operator

- **The pod gets a claim for a `Sink`,** the one of the splitter, the player, the conductor, and the
  tuner of the same `Recorder`. `spec.chords.playback` names the entry of the `Studio`'s
  `playback`, and the first one is the usual one, as for `spec.tuner.playback`.
- **So it runs on the machine of the audio interface,** and no longer beside the screen. Its
  `ServiceAccount` and its token for `audio-api` go away.
- **It runs the recorder's image,** and so does the container `chords` of the `Job` that names the
  chords of a session. The arguments stay, with `--source-node` as a new one.
- **`ChordsReady` gets the reasons of the tuner:** `NoPlayback`, `PlaybackNotFound`,
  `PlaybackNotReady`, `PlaybackOnAnotherNode`, and `SourceNotReady`. `AccessMissing` goes away.
- **The outbox stays mounted read-only.** The claim for the `Sink` places the pod now, so
  the affinity to the node that records is gone. With two interfaces on two nodes, the finder can be
  on the other one, and it goes without a claim that only one node can have there. Otherwise the next
  session couldn't start.
- **A mixer that is off** leaves the `Deployment` with its arguments and its claim, as for the tuner.
- **The last access to `audio-api` goes away:** the `ClusterRole` `recorder-tuner` with its binding,
  the operator's right to write them, and the code that asks for the sound over HTTP.

The Go packages `chordear` and `chordnet` and the Go programs are gone. The tests of `control` that
ran the real chord finder have a small fake of it, as the ones with the tuner have. One of them reads
lines that the Rust program wrote about strings that somebody strums.

## What this costs

- **A `Studio` without `playback` has no chord finder any more.** The tuner has the same limit.
- **Two `Recorder`s can't have a chord finder on the same `Sink`.**
- **`kubectl apply` leaves the old `ClusterRole` and `ClusterRoleBinding` behind,** so the guide for an
  upgrade says to delete them.
- **The ear works on the machine that records.** It asks for a fifth of a core and gives way to a
  recorder. Its node in PipeWire's graph is asynchronous, so the graph doesn't wait for it.
