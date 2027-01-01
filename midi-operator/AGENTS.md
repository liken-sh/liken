# Working on midi-operator

`midi-operator` is a Kubernetes operator in Go, with programs in Rust that play
MIDI. `README.md` says what it is for and describes its kinds.

## How it runs

One binary runs two parts in `liken-system`, and each has its own
`ServiceAccount`. With no argument it is
the matcher, a `Deployment` with leader election. It watches every
`MidiPort`, `MidiConnection`, `Synthesizer`, `MidiClock`, `Sequencer`
and `Node`. It finds the
ports that each connection or instrument selects and writes them
and their machine to its status. It also runs the pod and the claim of
each `Sequencer`, and of a `MidiClock` with `spec.internal`.

With the argument `node` it is a `DaemonSet` on each machine that has
the router. It reads the router and sysfs, publishes the machine's
`MidiPort`s, and makes the router's connections match the
`MidiConnection`s. It reports each connection on the source
`MidiPort`, and the matcher turns that report into the condition
`Connected`.

The same `DaemonSet` pod is the DRA driver `midi.liken.sh`. It
publishes the machine's ports in a `ResourceSlice`. When the kubelet
prepares a claim, it gives each port a virtual cable of `snd_virmidi`,
connects the two, and writes a CDI file in `/var/run/cdi`. A claim of
one source and one destination has one cable for both. The kubelet
reaches it through sockets in `/var/lib/kubelet/plugins/midi.liken.sh`
and `/var/lib/kubelet/plugins_registry`. Its account can write
`ResourceSlice`s and read `ResourceClaim`s.

## Design

The matcher writes `MidiConnection`
status, and the pod on a machine writes the `MidiPort`s of that
machine. The matcher needs no MIDI hardware, so a connection gets an
answer even when its machine is off.

On a `Synthesizer` the matcher writes the assignment and `PortsFound`.
It clears stale readings with the assignment, even if the old machine
is down. The node pod writes readings, `Reachable` and results. Clients
write commands. Each writer patches only changes against the version
it read. The node watches its own assignments. It treats an existing
command as a baseline so a restart can't select a sound again.

The kernel keeps a connection after the program that made it ends, so
a restart interrupts no music and the operator keeps no record of its
own. It owns every connection in the router, so it removes any that no
object asks for, and it changes nothing until it has read every
`MidiConnection`. The pod claims the router and virtual cable cards.
It resets all inputs of a new cable to plain bytes before connecting
it. See [the design](plans/00-design.md) and
[plan 01](plans/completed/01-synthesizers.md).

The kinds that only programs need, such as `MidiClock`, `Sequencer`, and the
pods, are optional. When the API server refuses one, the connections between
instruments go on, and a program and its status stay as they are. An object
that can't be read never counts as deleted. A list that succeeds is enough to
know what is there, even when the API server refuses the watch.

There are two sets of connections. What a `MidiConnection` or a claim
asks for is a `connection` between two names, and the status is made from
these. What the kernel has is a `link` between two ends, each a jack or a
cable. Code that changes the router or silences uses only links, and
`linksOf` in `links.go` is the only place that turns a name into ends.

A claim gets a cable and never the router, because the router shows
every port to whoever opens it. The CDI files are the only record of
which claim has which cable, so the node part reads them before it
changes the router. A pod plays on through an upgrade and a rollback, so
every release must read the files of the others. Only add fields to
`hold`, and let each be missing. `testdata/` has the file of a release.
The attribute `freeCables` in the slice tells other operators how many
cables a claim can get. A claimed port stays in the slice with a
`NoSchedule` taint while it's unplugged, because the kubelet retries a
claim on a missing device without limit.

### Clocks and sequencers

[Plan 02](plans/completed/02-a-clock-and-sequencers.md) has the reasons. A
`MidiClock` and a `Sequencer` have a port that exists while no cable
does. `wiringOf` in `links.go` says which cable stands for a name now,
and the port is made from the declared object and never from the cable.

- **The kernel carries the ticks.** The sender's cable is connected to
  each follower's cable. The operator's own port only listens, and must
  never be in the way. So a restart interrupts no clock.
- **Ticks aren't API writes.** `beat.go` changes the status when a clock
  starts, stops, or changes its tempo or meter. The clock's goroutine
  never waits for the API server.
- **The notes of a `Sequencer` end on its channel only.** The channel is
  in the `hold` of the claim, because the `Sequencer` can be gone before
  the claim. Any other source is silenced on all 16.
- **A container that ends keeps the claim of its pod,** and the router sees
  nothing. For a `Sequencer` the matcher counts the ends in
  `status.restarts`. For somebody's own pod, each node watches the pods of its
  machine, in `ownprograms.go`. It ends notes only when a single container can
  play on the cable, so the restart of a neighbor cuts nothing.
- **The bass sends All Notes Off after the last note of each bar.** A cable or
  a USB transfer can lose the end of a note, and nothing tells the program.
  A synthesizer that plays one note at a time, with legato, then stays silent
  on that channel. `sweep` in `bass/src/player.rs` never sends it while a note
  sounds, and never on a beat, because it takes a millisecond on the cable.
  The drums need none, because a drum sounds anew each time.
- **What a program hears has a cable of its own.** An entry of
  `spec.hears` is one more request in the claim, and `sharing` in
  `claims.go` keeps the clock and the notes on one cable. A keyboard on
  the clock's cable could select a pattern or send ticks. Only the
  program knows what the name of an entry means.
- **What a program hears can come and go without a new pod.** The request of an
  entry asks for the clock's source, which is always there. `status.hears`
  says which port the cable has now, and `followHeard` in `hears.go`
  writes it to the `hold` before the router changes. So each release connects
  the cable from `port` in the `hold`, and finds the right one after a
  rollback. An entry without a port has the name from `nothingHeard` there, and
  never the clock. The condition `Hearing` is about these ports, and `Ready`
  about the clock and the instrument alone.
- **The version of a claim has the heard ports in it,** because it had them in
  the release 2027.01.01-001. When only they differ, the matcher patches the
  version on the claim and keeps it. The same patch writes those ports to
  `midi.liken.sh/heard`, and the next pass works out from them whether the claim
  still fits. A claim of that release has no such annotation, so the
  ports come from `status.hears`. That's why the patch comes before the status.
- **Another `Sequencer` doesn't hear a muted one, and a recorder does.** `linkOf`
  tells their cables apart with `listeners`.
- **A form is a Control Change 3 beside the Program Change.** `forms.go` works
  out `status.form` by the rule that the program has too, so change both
  together. An image that lists no forms gets no message. One with forms also gets
  the Program Change of the lowest pattern while `spec.pattern` is empty.
  Otherwise it goes on with its last one, and `status.form` is wrong.
- **The list of an image travels as a list of patterns,** with the forms in the
  first one. The release 2027.01.01-001 reads only that shape, and ignores a
  field that it doesn't know. See `packedPattern` in `patterns.go`.
- **A muted program stays silent until its claim ends,** also when its
  `Sequencer` is gone. `mute` in `programs.go` goes through the holds for
  that. It writes each change to the `hold` before the router changes. The
  status of the `MidiPort` comes later, and a restart in between would undo
  the change while nobody can read the `Sequencer`. Once the status has it,
  the change goes from the `hold`. Otherwise it would win over a mute that an
  older release applies after a rollback.
- **A program never gets a cable of the first card.** `programCards` in
  `inventory.go` is the rule, and `freeCables` differs by device.
- **`workload.go` touches a pod or a claim only when its controller has
  the UID of our object,** and deletes with that UID as a precondition.
- **An upgrade of the operator replaces no program that has started.** The versions of a
  pod and a claim are hashes of `spec.image` and of the names that the
  claim is for. Don't add what our release changes to them. A new field
  of the spec is in them only when somebody sets it. A pod whose program
  hasn't started is replaced when the last operator asked for another image
  for its container `patterns`, which `readsWithAnotherImage` checks. Don't
  compare with the image in the pod, because an admission webhook can
  rewrite it.
- **The files of `spec.files` reach the status through a container that ends.** The
  program writes `/list/sequencer.yaml`, and `list` ends once for each new list, with
  the list as its termination message (`files.go`). Nothing in the pod has a token, and
  the program never restarts for a file. A pod without `files` keeps the version
  and the containers that it had.
- **The bar of the clock says which bar of a file plays.** Two `Sequencer`s with one
  file, for the drums and the rest, are then always at the same place. A song that began
  where somebody chose it would drift apart from its own drums.
- **A clock can say the chords of a loop,** in a SysEx message of our own. `clock/src/loops.rs`
  reads it, and says which bar of a pattern plays, so that every part ends its pattern with
  the loop. The conductor of `recording-operator` writes it, and its tests have a copy of
  `clock/testdata/loop-messages.jsonl`. Change both together.
- **On a chord loop, the bass takes the chord at each tick and ignores the hand,**
  because the clock can say a bar again at any time. `looped` in `bass/src/player.rs`
  makes that choice. `approach` in a pattern can have another step in the same place,
  so that each line plays without a loop as it did before.
- **The bass hears the drums as notes, and nothing says "fill now".** `bass/src/drums.rs` decides
  what a fill is. A stroke comes some milliseconds before or after the tick that the bass gets, so
  it belongs to the nearest tick, and strokes up to 2 ticks apart are at one place. Hearing only
  leaves notes out or makes beat 1 louder, and never touches a part of the bass's own form.
  `bass/tests/band.rs` plays the real drums and the real bass to each other. Run it after any
  change to a pattern or a form of the drums. `cargo test -p bass --test band -- --nocapture`
  prints what the bass does in each bar.
- **A sender may be half a second late.** `beat.go`, `clock/`, and `click/`
  wait for as long as the conductor of `recording-operator` does before they
  take a clock for gone. Change them together.

## Finding things

- `sequencer/` speaks to the kernel's ALSA sequencer and has no
  Kubernetes code. `silence.go` sends the note-off messages.
- `click/`, `drums/`, `bass/`, and `file-player/` are programs in Rust, each with an
  image. `Dockerfile.sequencers` has a target for each. They're crates of the workspace in
  `Cargo.toml`, and share no code with the operator. [Plan
  06](plans/completed/06-the-sequencers-in-rust.md) has the reasons. The manual builds the click step
  by step, so the click uses no other crate of the workspace, and a test compares the two. The
  READMEs of the drums and the bass say how to add a pattern.
- `clock/` follows a MIDI clock for the drums, the bass, and the file player. It also has the
  program `send-clock`, which the operator's image has beside the operator, for the pod of a
  `MidiClock` with `spec.internal`.
- `grid/` reads the text of a pattern, for the drums and the bass. `midifile/` reads any MIDI
  file, for the drums and the file player.
- `chord/` finds the chord in the keys that are down, and reads the names of chords. The bass
  and the programs of `recording-operator` that know chords link it. `chord/testdata/` has its answers
  to many hands and names. After a change that you want, correct the lines that differ by hand.
- `testdata/recordings.txt` of each program has scripts of a clock, a keyboard, and changing
  files, and what the program wrote and logged, to the nanosecond. `clock/src/room.rs` plays them on
  a fake clock and says how to write one. The Go programs before the ones in Rust made the first
  ones. After a change that you want, correct the lines that differ by hand, and say in the
  commit why they changed.
- The other test tools are in `clock/src/`, behind the feature `room`. `pipes.rs` has pipes in place
  of devices, with a time limit on each wait, so that a broken program fails its test and doesn't
  hang. `allocations.rs` counts allocations, because a program that plays may not allocate.
  `random.rs` plays a part on random clocks, and checks that no note stays on.
- A bass pattern has the number and the name of the drum pattern that it goes
  with, and a test compares them. `cargo run -p bass --example preview <directory>` writes
  both as MIDI files, with a hand that comes early or late, and on a chord loop.
- `grid/src/form.rs` reads the forms and says what each one has for a bar, for the drums and
  the bass. `drums/src/forms.rs` and `bass/src/forms.rs` turn it into notes. The place of the bar and the program's own
  picks decide everything, so a program that starts late agrees with the others. `drums -- show`
  and `bass -- show` print a form. `cargo run -p drums --example preview <directory>` writes
  MIDI files of the drums, and `cargo run -p bass --example preview <directory> forms` of both.
- Three files in the `testdata/` of the drums and of the bass guard the forms. `plain.txt` has checksums of the program
  before there were forms, `prototype.txt` has the bars that the maintainer chose by ear, and
  `forms.txt` has the circles on loops of 1 to 32 bars.
- The drums, the bass, and `forms.go` each find the default form of a pattern. `ourprograms_test.go`
  compares them, with files in `testdata/` that `cargo run -p bass --example for-the-operator`
  writes after a change of a pattern or a form.
- `changes/` says when the files in a directory change, for `watch-list`.
- `matcher.go` and `selection.go` choose the ports. `node.go` and
  `inventory.go` are the part that runs on a machine.
- `links.go` has the connections that people asked for, the links in the
  kernel, and the step from one to the other.
- `foreignreaders.go` reports programs that read a cable through the router.
- `clocks.go` and `programs.go` are the node's part of a clock and of a
  `Sequencer`. `clock_match.go`, `sequencer_match.go`, and `workload.go` are
  the matcher's. `hears.go` has both parts of what a `Sequencer` hears.
  `patterns.go` reads an image's list, and `forms.go` says which form plays.
- `instruments.go` holds private SysEx subscriptions outside the list
  of connections. `instrument.go` and `select.go` pace requests and
  commands. `roland/` speaks the JV-2080 protocol.
- `identity.go` reads a card's vendor, product, serial, and USB port
  from sysfs, and `names.go` builds a `MidiPort`'s name from them.
- `slice.go`, `driver.go`, `claims.go`, and `cdi.go` are the DRA
  driver: the published devices, the kubelet's calls, the cables, and
  the CDI files that record each claim.
- `reasons.go` lists condition and Event reasons. Explain a new reason
  in the table of its kind's guide.
