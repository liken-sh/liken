# Working on recording-operator

`recording-operator` is a Go Kubernetes operator, and `recorder/` is the Rust program
that its pods and `Job`s run. `screen/` is the Rust program that draws a studio's state
on a monitor, and `splitter/` the one that takes parts out of a song. `playback/` is the
Rust crate that plays on a mixer, for the splitter and for the player in `recorder/`.
`hearing/` is the one that hears a `Source`, for the recorder, the tuner, and the chord
finder in `recorder/`, and `chord-ear/` the one that finds chords in sound.
`control/` is the Rust program that talks to the Kubernetes API for a studio:
`studio-control control` reads the keyboard and says what the screen shows, and
`studio-control follow-clock` starts the clock. `screen-contract/` is the crate with the
line that `control` writes and the screen reads. `README.md` says what they are for.

`recorder/README.md` is the contract between the operator and the recorder,
`recorder/PLAYER.md` the one of the player with the operator and `control`,
`recorder/TUNER.md` the one of the tuner with the operator and `control`,
`recorder/CHORDS.md` the one of the chord finder with the same two,
`recorder/CONDUCTOR.md` the one of the conductor with `follow-clock`,
`screen/README.md` the one between `control` and the screen, and
`splitter/README.md` the one of the splitter with the operator and `control`. The `testdata/` of
each has an example of everything that passes between the two programs. The
tests of both sides read those examples, so change them together.

## How it runs

The operator is one unprivileged `Deployment` in `liken-system`, with
leader election. A pass reads every `Recording`, `Studio`, and `Source`
from the watches' stores and takes each `Recording` one step further.
What a session has reached is in its status and in the objects that it
owns, so a new process continues at any point.

An armed session has one `ResourceClaim` and one pod with a fixed name.
The operator reads the pod's `GET /state` as a stream. A session that
ended has a `Job` that archives it, and with `spec.chords` one more after it that names its chords
with `recorder name-chords`.

A `Recorder` with a screen has a `Deployment` with one pod and two containers. `control`
is `studio-control` in `control/`, with the argument `control`. It reads the space bar,
creates and disarms `Recording`s, and serves `GET /screen` on the pod's loopback
address. `screen` only draws what `control` serves. It has no token for the API server,
because it needs none. Below, the names of `control`'s files are from `control/src/`.

The notes of a session's instruments come from a second `ResourceClaim` of the
recorder's pod. With `spec.live`, `control` also shows music between sessions. It reads
the mixer's meters itself (`feeds/meters/`), and a pod of its own, the listener, reads
the keyboards. With `spec.pads`, the same listener reads the pads that do what keys do.
The notes of the sequencers come from a second listener (`sequencerlistener.go`), so
nothing that happens to a `Sequencer` restarts the one with the pads.

With `spec.tuner`, one more pod, the tuner, hears the session's `Source` through PipeWire and
finds the pitch of the loudest channels. It is the recorder's program with the argument
`tuner`. It has no token, only the claim for the `Sink` that the splitter and the player share.
That claim gives it the PipeWire of the machine, which also has the `Source`. A claim for the
`Source` would keep every session waiting. It
keeps the last quarter of a second in memory and nothing else. While the mixer is off,
an update still replaces the pod, with the arguments and the claim of before (`soundpod.go`).

`control` reads the tuner's `GET /state`, all the time, and names the notes. The
contract is [`recorder/TUNER.md`](recorder/TUNER.md). The tuner listens only while somebody reads that, so
`control` decides when it's worth to try again. The screen gives its one tuner to
one of the channels (`history/turn.rs`).

With `spec.playAlong`, one more pod, the splitter, reads a backing track of the
`Studio` and plays it back without some parts. It claims the `Sink` alone,
because a session needs the claim for the `Source`. The operator reads its
`GET /state` for `PlayAlongReady`, and `control` reads it for the screen and sends
`PUT /without`. What is out is only in `spec.playAlong.without`: a letter on the
keyboard patches it, and so can `kubectl`. The screen shows a part as out when the
splitter says so, because a player can hear it until then.

With `spec.chords.inputs`, one more pod, the chord finder, hears those inputs through PipeWire, and
says for each one which chord sounds and which is next.
It is the recorder's program with the argument `chords`, and has the same claim as the tuner and no
token either. The contract is [`recorder/CHORDS.md`](recorder/CHORDS.md). Its times are the moments at which a
person hears the sound. For the channels of the backing track of `spec.playAlong`, that is after
the splitter, so it follows the splitter's `GET /state` for the delay. It has no way to
the API server. So `control` says where the splitter is, in `GET /state?splitter=`, and the finder
takes nothing but the IP address of a pod with the splitter's port.
A small net helps it. The net needs seconds of what comes after a chord, so it works only while
the splitter's delay is there. It's in the binary, and `spec.chords.model.image` mounts another
one, about which the operator reads `GET /model` for the message of `ChordsReady`. A file that it
can't use never stops the chord finder.

With `spec.layers` too, the finder names the chords of each take after it. `control` asks for them with
`GET /chords`, which names a session, its tracks, and a stretch, and writes the answer to
`status.chords` of the `Song`. The finder reads the files itself, from the outbox that its pod mounts
read-only (`outboxmount.go`). It gets no archive, because a file server that is away would keep
the pod from starting, and with it the chords of the live view. It hands out no sound.

The mute of the phone at the mixer says whether people hear the phone itself or the
split song, and nothing else stores that. So `control` derives it from the `Mixer`'s
status and sends it as `PUT /direct`, also when somebody else changed the mute. The
key `S` only writes the mutes. After each new connection, `/direct` goes before
`/without`, because a splitter plays the song as soon as it has the parts.

A session with `spec.playAlong` saves that song too. A second recorder does it,
in a pod of its own with the session's outbox, and with a directory, a session
file, and a `Job` of its own. It uses the splitter's claim, whose name is in the
snapshot, because the `Sink`'s claim gives it the PipeWire that has the splitter's
node. The recorder finds the session's first frame in that session's gap log, so
the files of both line up. Only the session file of a session with a song or a clock has
`logClock`, which puts that frame's clock into the log. An older recorder can't
read such a log or such a file, so roll the operator back only after every session
with a song or a clock is archived.

With `spec.layers`, people record a song in layers. One more pod, the player, plays
the layers and a click into the mixer (`recorder/PLAYER.md`). `control` opens a song
on a page of the screen, sends the player what to play, and writes each take to a
`Song`. The room is recorded from the first take until somebody presses esc, so a
take is only two places in the files of a `Recording`. The player says when a place
of the song was heard, and the recorder which frame that was. No audio is copied or
deleted for a `Song`, and a take that somebody throws away stays in it.

With `spec.clock`, one more pod, the conductor, sends a `MidiClock` of `midi-operator` at
the speed of the `Sink`. It has two containers. `follow-clock` is `studio-control`
in `control/`, with that argument. Its token can read this one `Recorder` and nothing else. It decides
which `startAt` starts the clock, and serves `GET /state`, which the operator writes to
`status.clock`. `recorder conduct` has the devices and no token. It counts the frames of the
`Sink`, so the beat stays with the recorded sound. The two talk through a Unix socket, so
the clock starts and stops while the operator is gone.

`spec.clock.loop` has chords that go around, which the conductor says to the `Sequencer`s
before each bar. `follow-clock` turns their names into numbers with `chord/` of
`midi-operator` (`control/src/follow_clock/command.rs`). The CRD has the same list of names, and
`recorder/testdata/loop-messages.jsonl` the same messages as `clock/testdata/` there. A test
compares each pair, so change both together. The conductor keeps the place, and a chord never
makes a tick late: `prompter.rs` leaves a message out until there is room. With
`spec.clock.loop.listen`, the count-in goes on until somebody has played a loop. Each of
its beats is a bar with the number 0, and `status.tempo` has none of them.

A session that the space bar starts from such a `Recorder` names it in `spec.clock`. One for
a take of a song doesn't, because the take follows the song's click. The operator then
writes where the tempo of the clock is in the files, to `status.tempo`. The conductor says on
the clock of the `Sink` when it changed, and the recorder which frame belongs to a moment.
A session with one tempo opens as a song with bars. A start that ended before the first sound
doesn't count.

A third recorder saves the notes of the `Sequencer`s that follow the clock, in a pod like the
one for the song. It has no tracks. It shares the conductor's claim for the `Sink`, where it
plays silence and counts the frames, and claims a port of each `Sequencer`. The session's own
recorder never claims such a port, because a missing cable would hold up its start. The pod has
the conductor's `PriorityClass`, so it can't evict the clock that somebody plays to.

The pages only decide. Facts and a key go in, and effects and the page for the screen
come out (`pages/mod.rs`). `control/facts.rs` collects the facts, and `control/turn.rs`
carries out the effects in their order. So the tests of the pages need no network.
`replay/` goes through the cases of `control/testdata/`.

## Every input is the same until a field says otherwise

A channel of the `Studio` is a channel, whether a microphone, a guitar, a synthesizer, or a phone
is on it. Which ones the tuner, the chord finder, or another program listens to is a field of the
`Recorder` with names of the `Studio` in it. The code never leaves one out because of what it is.
`namedinputs.go` has the one rule that finds the channels of such a name.

## Rules that protect the audio

A session can't be repeated, so check a change against these:

- **Only a person or a time limit ends a session.** `deadline` in `timelimit.go` is the
  only thing in the operator that ends one without a person. It has no answer for a
  limit that is absent, zero, or unreadable, or before the first sample, and the session
  then goes on. `status.endedAt` is set once, and a session that has it never starts
  again. `control` has one more limit, for the `Recording` of a song that everybody
  left: 30 minutes without a key, a take, or a sound (`pages/idle.rs`). While nobody
  knows the levels, that time doesn't pass.
- **Only one process writes to a session's directory.** The archive
  starts after the recorder's pod is gone, and a discard after the pods
  of the archive are gone.
- **Silence in place of lost audio is a gap in the log.** After a power loss,
  a file can have the length of audio that never reached the disk. The next
  program that opens the files finds that (`recorder/src/power_loss.rs`). So a
  save needs only one commit of the disk, and a change to the saves has to keep
  what this looks for: holes, and zeros at the end of a block.
  Opening the files only adds gaps to the log. It never drops, changes, or
  refuses audio, not even what's only in the page cache.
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
- **The song and the sequencers never cost the session anything.** Every step for them comes
  after the session's own step in a pass. A fault changes `PlayAlongCaptured`
  and `status.playAlong`, or `PodsCaptured` and `status.pods`, and nothing else. Each pod
  starts after the session has audio, and it never uses the session's claim. So neither the
  session's archive nor the next session waits for it, also when it hangs. Its `Job`
  starts after `Archived` is `True` and that pod is gone. A pod that keeps the claim of the
  splitter or the conductor keeps the `Sink` too, so the operator deletes the pod
  when that claim is being deleted. The song's recorder stops while the outbox has room for less than an
  hour of the session (`keepFree`).

- **The chords of a session never cost it anything.** Their `Job` starts after `Archived` is `True` and has
  no way to the outbox. A fault changes `ChordsSaved` and `status.chords`, and nothing else (`chordsjob.go`).
  It is the second program that writes `session.yaml`, so the operator deletes it before it writes new
  markers, and starts it again after them. It uses the `ConfigMap` of the archive's `Job`, because a new
  one would leave out the takes that somebody has deleted from the `Song` since then.

## Rules for the screen and the key

People play or stop playing because of what the screen says:

- **The screen says Ready only when `control` knows it.** When a watch or
  the recorder doesn't answer, the state is `unknown` (`room/picture.rs`).
- **The state comes from the cluster, never from the key.** A press that
  was lost is then visible.
- **The screen is black only when it would say Ready and nothing else,** or that the
  pads don't work, because a MIDI keyboard is often off for days. It stays lit while a
  song plays or a take waits. `control` decides that (`room/dark.rs`), and the screen
  stays lit when the two don't understand each other. A press lights the screen before
  anything answers, and there is no key that only wakes it, because that press would
  lose a take.
- **The screen always says what became of the newest session.** That is the
  take that somebody just played (`room/trouble.rs`).
- **A session whose audio isn't archived because of a fault stays on the
  screen next to it.** The audio is only in the outbox. Once
  `status.archive.markers` is set, all audio is in the archive, and an edit of
  the markers that fails later is no reason to call the session unsaved
  (`room/trouble.rs`).
- **A press acts at once or never.** A press that `control` kept and sent
  minutes later would record a room that nobody expects to be recorded. A
  `Recording` that waits for the mixer would do the same, so a press creates
  none while the `Studio` has no ready `Source` (`room/press.rs`).
- **One press never does two things.** The key does nothing until the
  watch shows the result of the last press. The deadline of that wait is
  there because the answer can be lost (`control/session.rs`). A press that would
  create a `Recording` reads the API server first, because a second
  session would wait for the first one and then start by itself
  (`room/press.rs`).

- **A state never waits for the meters.** Levels and notes go out at most every 50 ms,
  and a new state at once (`control/show.rs`). Nothing in the loop waits for the mixer
  or the listener. A line of the `Sequencer`s that comes earlier draws no picture
  (`room/steady.rs`). Only their notes may wait like this: a line of another program can
  change the state, a level, or the clock.
- **A level from the mixer is never on the screen of a session that records
  or is interrupted.** It would say that audio is being saved
  (`room/live.rs`).
- **Without `spec.live`, `spec.tuner`, `spec.chords.inputs`, and `spec.playAlong`, nothing listens
  between sessions.** With `spec.live`, no sound is captured either, only levels and
  notes, and the manual says so. The pods of the tuner and the chord finder do receive the sound, and
  may not write it anywhere or keep more than they need.
- **The chord finder never keeps the outbox from a session.** It goes without a claim
  that only one pod can have. It has a claim that only one node can have while the interface that it
  hears is on the node that records, which another interface of the `Studio` need not be
  (`outboxmount.go`).
- **The tuner never gets in the way of a session.** The loop takes the last
  result of `feeds/tuner.rs` and never waits for it. A tuner that is gone, is
  silent, or sends too much changes `tuner` in the line and nothing else: no
  state, no complaint, no light on a dark screen. Its pod has a lower priority
  than a recorder's.
- **A line of the tuner has no time.** Its machine can have another clock, so
  `control` counts from the arrival. The tuner therefore repeats a held note each
  50 ms, also when nothing changed.
- **The space bar records or stops on every page.** Only in an open field does it type,
  and no field is open in a take (`songs/name_field.rs`). A field that nobody types in
  closes after 30 seconds, and no key works for 2 seconds after that, because the next
  letter could throw a take away. After a pad closed it, the space bar works at once.
- **No key gets in the way of the space bar.** All keys wait in one queue, in the order
  of the presses. It drops a key when it is full, but never the space bar, so the reader
  of the keyboard never waits for the loop (`keyboard/queue.rs`). The requests of the
  keys run beside the loop. On the live view, only the space bar creates and ends a
  session.
- **A key belongs to the page that was open when somebody pressed it.** The queue
  notes the page with the key. A key for another page does nothing, because the same
  key can throw a take away there. When the loop would open a field for `N`, or the bar
  of a chord for `←` and `→` on the live view, the queue opens it at once
  (`keyboard/queue.rs`), because a person types the first letters before the loop has
  seen the key. A key before `N` can light another row, and then the letters go to the
  field of that row. A pad opens nothing in the queue, because nobody types with one.
- **A pad is a key.** `room/pads/reader.rs` finds the hits in the listener's lines and
  puts each into the queue of the keys. The differences are few: a pad types nothing, opens
  no bar of the loop, and selects no click. **A pad does only what its square on the page
  says,** and nothing when that is empty (`pages/press.rs`). The square and the hint of a key
  get their words from one place (`pages/picture.rs`, `Pages::word`), and
  `testdata/words-of-pads.txt` has every one of them, so that a test of the screen knows
  that they fit. A pad can end a session, so these hits do nothing: an old
  one, a late one, a repeated line, one that a later key press overtook, and for the
  keys in `onceKeys` all of a roll but its first. A new connection doesn't know whether
  a roll goes on, so those keys wait 0.7 seconds. A connection whose clock is in doubt
  begins again. A hit is for the page that was open when somebody hit the pad, and it does
  what the page offered at that time (`Facts::when`), because it gets here later. While a
  hit would do nothing, the page says so, and goes dark all the same. A tempo takes its
  time from `when` of the press.
- **The kernel sends only the keys that do something now.** A person can type a password
  on this keyboard. A mask replaces the one before it, so each has the space bar
  (`keyboard/node.rs`). A page has one list of what can be done now, and the mask, the
  foot of the page, and a press all come from it (`pages/actions.rs`). No key, no part,
  and no input that a key muted is logged. The API server quotes a value that it
  refuses, so for a `Song` the log and the page get only the HTTP status
  (`requests/mod.rs`).
- **The keys write six things and nothing else:** a `Recording`, the parts in
  `spec.playAlong.without` and the fields of `spec.clock` of their own `Recorder`, the
  `Song`s of its namespace, `pattern` and `muted` of the `Sequencer`s that follow its
  clock, and the mutes in `status.commands` of a `Mixer` that its `Studio` names. The
  operator gives the access (`partsaccess.go`, `layersaccess.go`, `clockaccess.go`).
- **A key of the clock writes a value and never a change of one,** so it can arrive
  twice. A start is the time of the press, and the conductor takes each time once. The
  page shows the value at once, and forgets it when the write fails (`clock/writes.rs`).
- **`control` tells the conductor and the sequencers nothing.** It reads their status,
  and the bar from the conductor's `GET /state`. A beat on the page is for the eyes: it
  comes over the network, and nothing may be timed by it (`clock/hearing.rs`).
- **An edit of a `Song` sets a value and never flips one.** It can run twice, on a
  newer version of the `Song` or after an answer that got lost (`songs/writer/`).
- **An edit of an old session waits until its inputs are known.** Before that, the
  `Song` would have no layers (`songs/writing.rs`). When nothing was heard in the
  session, the edits wait for the first take (`startSilent`).
- **What somebody typed waits behind a take that has no answer yet.** The title, the
  names of layers, and the sections are written after the take, unless somebody else
  changed the same thing since (`songs/typed.rs`). Once the take is in the `Song`, they
  have 5 seconds, like every key without a take before it. The page says when one of them
  comes to nothing.
- **A song has one entry for its changes** (`take_up` in `songs/opened.rs`), also when
  somebody closes it, opens it again, or names it in the list. With two, the older name
  can be written last. Such an entry of an old session has its layers already, so
  `open_session` fills only a new one.
- **Whatever asks for the layers of a song leaves out the deleted ones** (`song/mod.rs`,
  and `KeptLayers` and `PlayedTo` in `recording/song.go` for the session file). Only the
  ids and the takes count all of them.
- **A mute on the page is the mixer's.** The page shows what the mixer reports, and
  `control` keeps no mute of its own (`inputs/mutes.rs`).
- **No attempt with sound is lost.** The rule in `take/who.rs` can name the wrong
  input, so it only chooses the name of a take, and the key i repairs it. Without the
  API server, the takes wait and the page says so. When the player dies during a
  take, the take goes on by the recorder's clock until a key ends it (`goesOnAlone`).
  Before the two programs compared their clocks, it ends where it was heard last.
- **A page offers only keys that do something.** The foot, the help, the caps, and the
  keys that the kernel sends come from the same `actions`.
- **A `Recorder` without `spec.layers` has none of this.** Its line has no page, and
  `control` watches no `Song` for it, and a `Mixer` only for `spec.live`. With `spec.layers`, the
  space bar of the live view needs neither of them, nor the player.
- **A clock starts only because somebody just asked for it.** A `startAt` works once, within
  10 seconds of the present (`control/src/follow_clock/start.rs`). So no restart of a machine,
  a pod, or a container starts the drums in an empty house. A clock that ended by itself
  waits for a new `startAt` too. A new pod is often ready within those 10 seconds, so the
  operator keeps the last start in `status.lastStart`, and `follow-clock` doesn't act on it
  again.
- **The clock never gets in the way of a session.** No pass waits for the watch of the
  `MidiClock`s, and the conductor's pod has a lower priority than a recorder's. Its claim for
  the clock is its own, so a missing cable costs only the clock.
- **The tempo of a session comes after everything else in its pass** (`noteTempo` in
  `sessiontempo.go`). It takes only what the two programs said already, and asks nobody. The
  reader of the recorder's state asks for the clocks that it missed (`missedclocks.go`), for at
  most 5 seconds and only after a line came, and goes on without them when it gets none. When a
  change of the tempo is at a place that nobody can tell any more, `status.tempo` goes away,
  because a wrong bar is worse than none.
- **The splitter never gets in the way of a session.** The loop never waits for
  it. One that fails changes `playAlong` in the line and nothing else, as for the
  tuner.
- **The chord finder says nothing when nobody knows when a player hears the song.** While the
  splitter is late, or has never answered, the backing track has neither `now` nor `next`. Nothing
  waits for it, and it can restart at any time.
- **The tuner shows no pitch when it has a doubt.** A wrong note is worse than
  none for somebody who turns a peg. The tests of the detector in `recorder/src/tuner/` compare it with what the first one, in
  Go, found in the same sounds.

## Finding things

- `recording/song.go` has the kind `Song`, and `recording/src/` the one of `control`.
- For `spec.layers`, `layers.go` writes `LayersReady`, `player.go` is the player's pod,
  `layervolumes.go` what it mounts, and `songs.go` writes `status.recordings` of a
  `Song`.
- `control/src/` is by what a person sees. `control/` in it is the loop, one file for
  each thing that it follows, and `room/` turns the objects and what the programs say
  into a line for the screen. `room/press.rs` is the space bar, `room/dark.rs` decides
  when the screen goes black, and `keyboard/` reads the keys.
- `pages/` hands a key to the page that is open: `live_view/`, or `songs/` with the list
  of the songs and the one that is open. `facts.rs` has what a page knows, `effects.rs`
  what it can ask for, and `pages/picture.rs` draws it.
- `songs/` has the keys, the rows, and the edits of a song, and `songs/writer/` sends
  them. `take/` is a listening or a take, `take/who.rs` says who played, and
  `take/kept.rs` what stays of an attempt. `song/` has the bars, the pieces, and the
  chords of a `Song`.
- `inputs/` makes the rows of the inputs from the wiring and the mixer, with the mutes
  and the key `S` (`inputs/switch.rs`).
- `clock/` has the keys of the clock, the rows of the `Sequencer`s, and the beats of a
  bar, and `chords/` the chord loop and the chords that somebody plays.
- `feeds/` has one connection for each program that `control` listens to, and
  `requests/` what its writes to the API server have in common.
- `clockaccess.go` writes the `Role` for the keys of the clock, and `sequencer.go` has
  the fields of `midi-operator`'s `Sequencer` that the operator reads.
- `snapshot.go` decides when a session can start, and what it records.
- `capture.go` is an armed session, and `finish.go` is one that ended.
- `sessionjob.go` starts the `Job`s and decides when to try again.
- `screen.go` creates the objects of a `Recorder`'s screen, and
  `screenpod.go` is its pod.
- `midiclaim.go` has the MIDI ports of a recorder's pod, `instruments.go`
  says which ports exist, and `notescondition.go` writes `NotesCaptured`.
- `clusteraccess.go` writes the subjects of the bindings that every screen
  shares.
- `live.go` and `listener.go` create what `spec.live` and `spec.pads` need, and write
  `LiveReady` and `PadsReady`. `sequencerlistener.go` is the listener of the sequencers
  and says when it leaves the cables to somebody else. `pads.go` finds the port with the
  pads, and `recording/pads.go` has their usual keys.
- `soundpod.go` has the pod that hears an audio interface, for the tuner and the chord
  finder, and writes `TunerReady` and `ChordsReady`. `tunerpod.go` with `tunerarguments.go`,
  and `chordspod.go` with `chordsarguments.go`, have what each of them needs. In
  `control`, `room/tuner.rs` adds the pitches to a line, and `feeds/tuner.rs` follows the
  tuner.
- `feeds/chords.rs` reads the lines of the chord finder, and `chordsmodel.go` its answer to
  `GET /model`. The arithmetic and the net are in `chord-ear/`, whose
  [`net/README.md`](chord-ear/net/README.md) has the scripts that made the weights, and the
  format.
- In `control`, `songs/take_chords.rs` asks `GET /chords` of the chord finder about the
  takes that have no chords yet, one at a time, and writes them. `song/chords.rs` puts the
  chords of the takes at their places in the song and chooses the layer that they come
  from.
- `chordsjob.go` has the `Job` that names the chords of an archived session, and
  `chordfile.go` the arguments and the report of `recorder name-chords`, which writes
  `chords.yaml`.
- `playalong.go` finds the backing track and writes `PlayAlongReady`,
  `splitter.go` is the splitter's pod, `splitterstate.go` follows its state, and
  `partsaccess.go` lets the keys patch their own `Recorder`. In `control`,
  `control/splitter.rs` adds the song to a line, and `control/parts.rs` has the letters.
- For `spec.clock`, `conductor.go` writes `ClockReady` and `status.clock`, `conductorpod.go`
  is the pod with its access, and `midiclock.go` has the fields of the `MidiClock` that this
  program reads. `conductorstate.go` has the lines that `follow-clock` serves and the operator
  reads. `statelines_test.go` serves such lines for the fakes.
- `sessiontempo.go` makes `status.tempo` from what the conductor and the recorder say,
  and `missedclocks.go` replays what the recorder said while the operator was away.
- `secondrecorder.go` has the pod of a recorder beside the session's own, and
  `secondarchive.go` its end. `backingcapture.go` and `backingsession.go` are what the
  song of `spec.playAlong` adds to that, and `podnotes.go` what the notes of the
  `Sequencer`s add.
  `backingfiles.go` has the sets of files that one session can have, which the code of the
  `Job`s takes.
- `synthesizer.go` has the fields of `midi-operator`'s `Synthesizer` that
  this program reads. Its Go types are in a `package main`.
- `images.go` chooses the images of the recorder, the screen, the splitter, and `control/`.
- `reasons.go` has the reasons of the conditions. The recorder's own
  reasons pass through. The guide `troubleshoot.md` explains all of them,
  and a test fails when one is missing there.
- `recording/` has the objects of the API twice: as the Go package of the operator, and as the
  Rust crate of `control/`. The crate keeps a field that it doesn't know. The tests of both read
  `recording/testdata/objects/`, and the crate's tests make an object with every field of each
  CRD. So a new field goes into the CRD and both types.
- `control/src/cluster/` is the client for the API server. It puts the guards beneath
  `kube`'s reflector that a watch needs, and `control/src/fake_api/` is the API server of the tests,
  as `kubernetes/apiservertest` is in Go. It runs on tokio's paused time, without a socket.
- `control/testdata/answers.jsonl` has what `follow-clock` answers to random
  `Recorder`s and conductors. The Rust program and its double in the Go tests both read it.
- `session.go` writes the session file. The recorder refuses a field that
  it doesn't know, so add it there first.
- `fakecluster_test.go` acts as the scheduler, the kubelet, and the `Job` controller,
  `fakerecorder_test.go` as the recorders, `fakesplitter_test.go` as the splitter,
  `fakeplayer_test.go` as the player, `fakeconductor_test.go` as the conductor,
  `fakefollowclock_test.go` as `follow-clock`, and `fakechords_test.go` as the chord finder.
- `testdata/evenings/` has what `control` wrote on five evenings, and `evenings_test.go`
  sends it to the operator again. It checks that the screen's pod has the access to each
  write, and that the CRDs keep every field. After a change of what a key writes, change
  the file too.
