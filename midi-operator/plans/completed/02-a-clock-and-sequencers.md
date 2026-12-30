# 02, A clock and sequencers

Proposed and built on 2026-12-29. "What ran on a synthesizer" at the end has the drills of
2026-12-29 and 2026-12-30. These haven't run: a held chord for ten minutes while a session
records, a restart of the matcher, the timing while a song is split, the first kick after a mute
at 200, a sender that is killed, cables that are all in use, and a rollback of the node pod.

[Root plan 109](../../../plans/109-many-pods-play-one-session.md) has the whole idea.

A program in a pod can play a synthesizer today, but two programs can't play
together. Nothing gives them a common beat, and one pod can't send MIDI to
another. We'll add the beat as `MidiClock`, and a small object that runs a program
on it, `Sequencer`.

## `MidiClock`

```yaml
apiVersion: midi.liken.sh/v1alpha1
kind: MidiClock
metadata:
  name: desk
spec: {}
status:
  node: machine-1
  running: true
  quarterNotesPerMinute: 96
  followers: 2
```

It's cluster-scoped, like the ports, and it's on one machine. `spec.nodeName` chooses
the machine when more than one has the router. `Ready` is `False` with a reason when
there's no such machine, or several and no `nodeName`.

- **A pod claims it like a port.** The machine publishes two devices. The `Source`
  can be in any number of claims, and a pod that has it follows the clock. The
  `Destination` can be in one claim, and that pod sends it. So the scheduler makes
  sure that a clock has one sender. The `Destination` is only a device and no `MidiPort`,
  because a `MidiConnection` to it would let a keyboard send notes to every follower.
  After a forced delete, the kubelet can still have the claim of the last sender when the next
  one starts. The newest one has the clock then.
- **The `Source` is a `MidiPort` too.** A `MidiConnection` from it to a drum machine makes
  the drum machine follow.
- **Without a recorder,** `spec.internal: { quarterNotesPerMinute: 96, beats: 4, unit: 4,
  running: false }` makes the operator run a pod that sends. It's a program of its own,
  which claims the `Destination` as any sender does.
  The pod exists only while `running` is `true`. A change of the tempo or the meter
  replaces it, so the clock begins again at bar 1.

The status has the tempo in steps of 0.5, and it changes only when the measured tempo is
at least 0.4 away from it. Otherwise the small errors of a sender would be API writes.

The kernel carries the ticks. The operator connects the sender's cable to each
follower's cable directly, and not through a port of its own. Such a port would go
when the operator restarts, and the music would stop.

### What is on the clock

All of it is standard MIDI:

| Message | Meaning |
|---|---|
| Timing Clock | 24 in each quarter note |
| Time Signature (Universal Real Time SysEx) | The meter |
| Bar Marker (Universal Real Time SysEx) | The number of the bar that begins at the next tick. MIDI has numbers for the bars of a count-in |
| Start | The next tick is beat 1 of bar 1. It comes after the count-in |
| Stop | End every note |

**The sender repeats the meter and the Bar Marker in each bar,** right after the last tick
of the bar before. So a program that comes late, or that restarted, joins at the next bar
and knows which one it is. A fill in every fourth bar then lands in the same place for
everybody. The operator sends nothing in time with the music, and it has nothing to
remember.

The ticks and the Bar Markers go out in the count-in too. MIDI allows ticks before a
Start. A click plays from the first Bar Marker on, so it's heard in the count-in, and
drums come in on bar 1.

A program that knows only Start, such as midish, waits for the next one when it comes
late. When the ticks stop without a Stop, the sender is gone. The node pod sends Stop to
every follower when the next tick is half a second late.

## `Sequencer`

```yaml
apiVersion: midi.liken.sh/v1alpha1
kind: Sequencer
metadata:
  name: drums
  namespace: music
spec:
  image: ghcr.io/liken-sh/midi-operator-drums:2027.1.5-001
  clock: desk
  plays: { synthesizer: jv-2080, channel: 10 }
  pattern: straight-eighths
  muted: false
status:
  node: machine-1
  port: machine-1-sequencer-music-drums-5f3a91c2-source
  restarts: 0
  patterns:
    - { name: straight-eighths, style: rock, program: 1, beats: 4, unit: 4, quarterNotesPerMinute: 104 }
```

It's namespaced, because its pod runs in the namespace of whoever declares it.
`plays` names a `Synthesizer`, or has a `selector` for a `Destination` without one.

- **One claim and one pod,** both with a fixed name. The pod is plain, with
  `restartPolicy: Always`, as `media-operator` and `observatory-operator` do for a pod
  that a device ties to a machine. When the kubelet ends it, the operator creates the
  next one by the rule in `kubernetes/endedpods`. A `Deployment` would replace a pod
  that the machine rejects without that wait.
- **The operator touches only a pod or a claim whose controller is this `Sequencer`,** by
  its UID. Anything else with that name stays, and the reason is `NameTaken`. A person
  chooses the name, and it could be the one of somebody's database. The matcher watches
  only its own pods, by a label, so it tries again after half a minute.
- **The pod has no privileges and no token,** and runs as the user of its image. The
  runtime gives a claim's node to root, or to a user that the pod names, and never to the
  image's. So the claim of a `Sequencer` gives its nodes a mode that every user of the
  container can open. Its priority is below 0, in the `PriorityClass` `midi-program`, so
  a recording takes its place on a full machine. It tolerates
  what the other pods of a `liken` machine tolerate.
- **Two variables name its cables,** `MIDI_DEVICE_CLOCK` and `MIDI_DEVICE_OUT`, and
  `MIDI_CHANNEL_OUT` has the channel. Both can name the same node, because one cable
  carries both directions. A program opens the clock before it does anything else, and
  ends its notes on Stop.

A change of `image`, `clock`, or `plays` replaces the pod. The other two fields don't, and
neither does an upgrade of the operator.

Whoever may create a `Sequencer` may run any image in that namespace and play any
synthesizer. The matcher gets the right to create and delete pods and claims in every
namespace, as `media-operator` has. The manual will say both.

### Its output

The output is a `MidiPort` and a device, a `Source`. So a recorder can claim it, and a
`MidiConnection` can send it to another synthesizer.

- **It exists from the moment the `Sequencer` has a machine until somebody deletes it,** also
  while the pod restarts. So nothing that listens to it has to wait or start again.
- **Every port gets the attributes `clock`, `sequencer`, and `sequencerNamespace`,** empty
  where they don't apply, because a selector fails on a port that lacks one.
- **Its name always ends with a hash of the namespace and the name,** and a long one is cut before
  it. `music/drums-a` and `music-drums/a` would otherwise get one name, and one would get the
  other's cable. One name that is too long would make the API server refuse all ports of the
  machine.

When a claim ends, all connections of its cable end. A `MidiConnection` from a clock that no
program sends has the reason `ClockNotSent`, until one does.

The router's code has one name for each address today. A sequencer's cable will have two,
and a clock has a name and no address. So the operator will keep the connections that
people asked for, which are between names, apart from the ones in the kernel, which are
between cables and jacks. The record of a claim gets the claim's name and the channel, so
that a restart of the operator changes no connection and silences nobody.

### Patterns

The image can have a file `/sequencer.yaml` with the list that `status.patterns` shows.
The operator reads it with an init container of its own, which mounts the image as a
volume and writes the list, compressed, as its termination message. The pod's status
brings it to the operator, so nothing has to be served. An image without the file plays
what it plays, and has no list. A file over 64 KiB, or one that isn't YAML, is refused with the
reason `PatternsRefused`, and the image plays its default. This needs Kubernetes 1.36.

A pattern has a number from 1 to 128, and MIDI's Program Change selects it. The node pod
sends it to that sequencer's clock cable alone, when it changes and once in each bar, for
a program that restarted. It counts from the next bar, so it needs no exact time.

A pattern in another meter than the clock's isn't played. The condition says so, and
names the ones that fit.

### Mute and silence

`muted` disconnects the output from every synthesizer, at the next bar, after 4 seconds without one, or at once while
the clock stands. The program plays on, so it comes back in time, whatever it does. A pod
that claimed the port still gets the notes, because a mute changes what people hear and
never what is saved.

Today, when a source goes away, the operator ends the notes on all 16 channels of the
synthesizer. A restart of the drums would cut a chord that somebody holds. For a
`Sequencer` it will end only the notes of its channel.

A container that ends in a pod that stays leaves a note sounding today
([the design](../00-design.md#silencing-whats-left-behind)). The matcher will watch the pod
and write the container's restarts into `status.restarts`. The node pod follows that and
silences the channel.

### Conditions

`Ready` is `True` when the pod runs and its cables are connected. The clock can be
stopped. Otherwise the reason is one of these:

| Reason | What is wrong |
|---|---|
| `ClockNotFound`, `SynthesizerNotFound` | Nothing has that name |
| `DifferentMachines` | The clock and the synthesizer aren't on one machine |
| `ChannelNotReceived` | The synthesizer's status says that nothing receives the channel, as in Patch mode. The message says to select a Performance with a part on it |
| `PatternsRefused` | The image's list can't be read |
| `PatternNotFound`, `MeterNotPlayed` | The image has no such pattern, or not in this meter |
| `NoFreeCable`, `Starting`, `ImagePullFailed`, `ContainerRestarting`, `PodRefused`, `NameTaken` | Why the pod doesn't run |
| `ClockNotReady` | The clock has no machine |
| `ConnectFailed` | The kernel refused the connection |

A `selector` or a `Synthesizer` that finds no port brings its own reason, such as `NoMatch`.
A `MidiConnection` from a `Sequencer` can wait with `SequencerNotRunning` or `Muted`.

## Cables

`snd_virmidi` gives a card 4 cables. A claim with one `Source` and one `Destination` will get
one cable for both. A conductor, a click, drums, and a recorder of both then take 5, and
the keyboard's listener and a session take their own.

**The first card belongs to recordings.** A claim for a `MidiClock` or for the port of a
`Sequencer`, or one that has either beside another port, gets a cable only from the second card on. The first card's stay for sessions,
the listener, and people's own claims. Otherwise a few programs could cost a session the
notes of the keyboard. Without a second card, the reason is `NoFreeCable`. The guide will ask
for three cards from the start, because adding one later takes a restart of the machine.

The operator will publish how many cables are free, for each of the two uses. This comes before the first
`Sequencer`, because a recorder must know it before it asks for a port
([`recording-operator` plan 12](../../../recording-operator/plans/completed/12-play-with-sequencers.md)).

## Two sequencers

**A click** is the example that the manual builds step by step, in as few lines as
we can: a program that follows the Bar Markers and plays one drum on each beat, with a
higher note on beat 1. Its patterns are `count-in` and `every-beat`. `count-in` is the
default, because a click on a synthesizer is in the recorded sound of that synthesizer.

**Drums.** `midi-operator/drums/` will be a small program that plays the MIDI files of its
image on the clock, and the image `midi-operator-drums` will have the drum patterns. The
notes follow the General MIDI drum map. There will be about 8 patterns for each style, and
some in 3/4 and 6/8, all written for this image. Somebody can start `FROM` it and put their
own MIDI files in.

## What we know about the timing

On 2026-12-29 a pod with ordinary priority played a JV-2080 on the MIDI port of an XR18,
and we compared the recorded sound with the time at which each note was planned. The
machine wasn't busy. The constant delay of the whole way is left out, because we couldn't
measure it.

- **Single notes are steady.** Of 720 notes in three runs, 719 were within 0.42 ms of their
  time, and one was 5.3 ms late.
- **Notes on one beat are spread.** Four notes in one write sounded about 0, 5, 9, and 14 ms
  after their time, in the order in which they were written. The cable needs only 1 ms for
  a note, so the rest is the synthesizer or the mixer's port. We measured one piano patch
  and no drum kit.
- **Our own check of the synthesizer probably made the late note.** The operator sends a
  request of 15 bytes after each quiet minute, and that takes 4.8 ms on the cable. One late
  note and one late chord were 60.04 seconds apart. We didn't see the request itself.

So the plan has two rules:

- A program writes the notes of a beat in the order in which they matter: the kick and the
  snare first, and the cymbals last. The manual will say so, and our drums do it.
- The operator doesn't send its check to a synthesizer while a clock runs that a `Sequencer`
  plays it on.

On 2026-12-29 we also sent these messages through the cables of Linux 7.3.6 in a virtual
machine. Time Signature, Bar Marker, Start, ticks, Program Change, notes, and Stop arrived
whole and in order, also with a second program that wrote to the same cable. Two things
belong in the contract. The kernel leaves out a repeated status byte. And it keeps 4,096 bytes
for a program that doesn't read its cable, and drops the rest. A client of the router itself is
different: once its queue of 200 events is full, it holds up the sender. The node pod is such a
client, so it asks for the longest queue, 2,000.

Not yet measured: the ticks from one pod to another.

## What we set aside

- **A Start from the operator for a late program.** It would have to land between two ticks,
  and a pattern that begins with a silent bar would begin again and again.
- **Hardware as the sender of a clock.** A drum machine sends no Bar Markers, its notes would
  reach every follower, and two of them would double the tempo. It can come later.
- **A `Deployment`,** as above.
- **The ALSA sequencer in the pod.** Most Linux programs that follow a clock need
  `/dev/snd/seq`. Whoever opens it reaches every port of the machine. Such a program
  needs an adapter in its image until we have a safe way.
- **The tempo in the `MidiClock`'s spec for every sender.** The sender decides the
  tempo, and the status reports it.
- **A pod template in the `Sequencer`.** Somebody who needs more can claim the clock
  and a port in a workload of their own.

## How we'll prove it

Tests cover the router's connections, a late follower, a restart of the operator, the
silence of one channel, two `Sequencer`s with names that look alike, and a pod that
belongs to somebody else. The click and the drums run in a test on a clock from a pipe, and
their notes are compared with what they should play.

### The drills

These need a machine with cables and a synthesizer, in the order of what they'd tell us:

1. **The drums on a cable.** Can the image's own user open it with the mode that the claim
   gives it?
2. **A held chord.** Two sequencers play for ten minutes while somebody holds a chord on a
   keyboard and a session records. Kill each container, delete each pod, change the channel,
   mute, and delete a muted `Sequencer`. Listen for a chord that breaks, a note that stays, and
   drums after the delete.
3. **Restarts.** Restart the node pod and then the matcher, in the middle of a bar and during a
   mute that waits.
4. **Timing.** Record the drums and the click on an idle machine and while a song is split.
   Compare how late the ticks and the notes are. Measure the spread of a drum kit on part 10,
   and whether the check of the synthesizer was the cause of the late notes.
5. **The first kick after a mute.** Mute and unmute at 120 and at 200. The operator reads the
   whole router between the Bar Marker and the next tick, which is 21 ms at 120.
6. **The end of a clock.** Stop it, change its tempo, and kill its sender. Every follower has to
   go quiet.
7. **No free cable.** Fill the cables of the programs, and then start a session and the listener.
8. **A rollback.** Roll the node pod back one release while the drums play. An older one doesn't
   know the connections of a clock, so the drums will stop, and it would connect a muted
   `Sequencer`. The keyboards and their recordings have to stay as they are.

### What ran on a synthesizer

On 2026-12-29 and 2026-12-30 the click, the drums, and the bass of
[plan 03](03-a-bass-that-follows-chords.md) played a hardware synthesizer on a cluster, and we
recorded its sound through a mixer.

- **The pods start and play.** The mount of the image, the init container, the admission of the
  pod, and the mode of the cable work.
- **A held chord sounds on.** An organ sound held a chord for 14 seconds on its own part. We
  killed the drums' container, muted the drums, and deleted the click's pod, each in a run of its
  own. The chord stayed within 3 dB of its median and ended when its keys were let go.
- **A killed container** was silent in about 0.3 s, and the new one came in on the beat 3.4 s
  after the kill.
- **A new node pod** in the middle of a bar cost no beat.
- **Two sessions of a jam** have the notes of the drums and the bass. In the second one, all 191
  notes were at most 0.5 ms from their tick.
- **A client that didn't read its queue held up the clock.** In the first session, a test
  program had subscribed to every cable and stopped reading. The drums fell behind after 6
  seconds, and played the notes they owed when that program ended. That is the queue of 200
  events above. A pod can't open `/dev/snd/seq`, so a `Sequencer` can't do it.
