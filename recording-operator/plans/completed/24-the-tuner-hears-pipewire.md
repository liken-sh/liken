# 24, The tuner hears PipeWire

Built on 2026-12-31. The tests of the detector read what the Go program said about the same sounds,
and the operator and the tuner read the same examples of arguments and lines.

The smoke check of the recorder ran in containers with a virtual source. It pauses a tuner that
listens for 10 seconds beside a recording of 18 channels, and every sample of the recording is
right. During the pause, PipeWire's driver waited 0.8 ms in each cycle for the graph. With a
synchronous node it waited its whole cycle of 21.3 ms, and that recording was right too.

These drills haven't run: a session on a real mixer without a gap while the tuner runs and while
a signal stops it, the time from a note to its letter before and after, an update on a real
cluster, and a mixer that goes off and on.

This is the first program of [root plan 111](../../../plans/completed/111-the-studio-in-rust.md), which has the
reasons. [`recorder/TUNER.md`](../../recorder/TUNER.md) is the contract of the program. The tuner was
in Go and got its sound from `audio-api`. Now it is the command `tuner` of the recorder's program,
and hears the `Source` through PipeWire. The page of the screen doesn't change.

## The design

- **The pod has a claim for a `Sink`,** the one that the splitter, the player, and the conductor of
  the same `Recorder` have. The claim gives it the PipeWire of the machine, which also has the
  `Source`. `spec.tuner.playback` names the entry of the `Studio`'s `playback`, and the first one is
  the usual one.
- **It has no account and no token.** `audio-api`, a tap, and the `ClusterRole` `recorder-tuner` are
  for the chord finder alone now, until [plan 25](25-the-chord-finder-in-rust.md) removed them.
- **The operator names the `Source` and its PipeWire node** in the arguments. `PIPEWIRE_NODE` comes
  from the claim and names the `Sink`, so the program ignores it.
- **It hears only while somebody reads its state,** as before. Its node is asynchronous in PipeWire's
  graph, which doesn't wait for it. So a tuner that is late or stopped loses its own sound and
  holds up nobody. PipeWire's scheduling.dox describes this under "Async scheduling".
- **`hearing/` is the crate that hears a `Source`,** for the recorder and the tuner, and now also
  for the chord finder.
- **The playback has to be on the node of the `Source`.** PipeWire is one for each machine.
  Another mixer on the same machine is good enough. `TunerReady` has the reason
  `PlaybackOnAnotherNode` otherwise.
- **While the mixer is off, the `Deployment` keeps its arguments and its claim,** and the pod
  waits. An update still changes the image. A tuner that hears its inputs goes on when another
  interface of the `Studio` is away.
  Its claim is then still the one for the `Sink` of now, which the splitter has too.
- **When the mixer comes back, the screen waits a minute for the new pod** before it calls the tuner
  broken. The Go tuner's pod stayed while the mixer was off, and answered at once.

## The update and the way back

The operator takes the tuner out of the binding, creates the claim, replaces the `Deployment`, and
removes the `ServiceAccount`. While the mixer is off, there is nothing to claim. So it removes the
`Deployment` of before, and creates the new one when the mixer is on.

An older operator does the reverse by itself. It creates the account, replaces the `Deployment`, and
deletes a claim that none of its programs needs. While the mixer is off, it doesn't
know the argument `--source-node`, so it leaves the pod waiting until the `Studio` is ready.

## What this costs

- **A `Studio` without `playback` has no tuner any more.**
- **Two `Recorder`s can't have a tuner on the same `Sink`,** because a `Sink` belongs to one claim at
  a time. Each took a tap before.
- **The tuner runs only on the machine with the audio interface.**
