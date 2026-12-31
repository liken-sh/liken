---
name: run-a-sequencer
description: "Declare a Sequencer, a container that plays a synthesizer on a MidiClock, such as a click, drums, or a bass that follows your chords or a chord loop: run the ones of midi-operator, choose a pattern, mute it, record it, let it hear a keyboard, send it to a second instrument, and decide who may run them. Use when a pod should play drums, a click, or a bass in time, when a Sequencer isn't Ready or can't be heard, or when a pattern isn't found."
---

This skill is the guide at https://liken.sh/midi/docs/guides/run-a-sequencer/, emitted for agents. Before the first command that reaches a cluster, run `kubectl config current-context` and confirm that it names the cluster the person means. A `liken` command that takes a deployment directory reaches that directory's cluster, whatever the context is.

# Run a sequencer

A *sequencer* is a program that plays notes by itself, in time with a
beat. A `Sequencer` runs one in a container, connects it to a
[`MidiClock`](https://liken.sh/midi/docs/guides/share-a-beat/), and lets it play an
instrument on one MIDI channel. The channel says which sound plays: a
synthesizer can have a piano on channel 1 and a drum kit on channel 10.

You need a `MidiClock`, a synthesizer on the same machine, and a free
virtual cable
[after the first card](https://liken.sh/midi/docs/guides/claim-a-port/#the-number-of-cables).
The cluster needs Kubernetes 1.36 or newer, because the operator mounts
the image to read its list of patterns.

## Four that we publish

| Image | What it plays |
|---|---|
| `ghcr.io/liken-sh/midi-operator-drums` | drum patterns in eight styles, such as rock, blues, and jazz. The notes follow the General MIDI drum map, which most drum kits use |
| `ghcr.io/liken-sh/midi-operator-bass` | a bass line under the chords that you [play on a keyboard](#a-bass-that-follows-your-chords), or under a [chord loop](#a-bass-on-a-chord-loop) of the clock |
| `ghcr.io/liken-sh/midi-operator-file-player` | [any MIDI file](https://liken.sh/midi/docs/guides/play-a-midi-file/) that you give it, or two old tunes |
| `ghcr.io/liken-sh/midi-operator-click` | a wood block on each beat, with a higher one on beat 1 |

The click's pattern `count-in` is its default, and plays only in a
count-in. A clock with `spec.internal` has none, so choose `every-beat`
there.

You can also [write your own](https://liken.sh/midi/docs/guides/write-a-sequencer/).

## Declare one

A `Sequencer` is in a namespace, and its pod runs there. Create one for
your music, or use one that you have:

```sh
kubectl create namespace music
```

```yaml
apiVersion: midi.liken.sh/v1alpha1
kind: Sequencer
metadata:
  name: drums
  namespace: music
spec:
  image: ghcr.io/liken-sh/midi-operator-drums:<version>
  clock: band
  plays:
    synthesizer: rack
    channel: 10
  pattern: texas-shuffle
```

Replace `<version>` with the release of the operator that you installed.
`rack` is a
[`Synthesizer`](https://liken.sh/midi/docs/guides/connect-a-synthesizer/). For an instrument
that isn't one, select its port in place of the name, as in a
`MidiConnection`:

```yaml
  plays:
    selector: device.attributes["midi.liken.sh"].vendor == "1397"
    channel: 10
```

Give each sequencer a channel of its own. When its program ends, the
operator ends the notes on that channel, and leaves the others alone.
So a chord that you hold on a keyboard, on another channel, sounds on.

```
$ kubectl -n music get sequencers
NAME    CLOCK   CHANNEL   PATTERN         MUTED   READY   REASON            AGE
drums   band    10        texas-shuffle   false   True    CablesConnected   1m
```

The program plays when the clock runs. If the clock runs already, it
comes in at the next bar.

## Choose a pattern

An image can have a list of what it plays. The operator reads it before
the program starts:

```sh
kubectl -n music get sequencer drums -o jsonpath='{range .status.patterns[*]}{.name}{"\t"}{.beats}/{.unit}{"\n"}{end}'
kubectl -n music patch sequencer drums --type merge -p '{"spec":{"pattern":"straight-eighths"}}'
```

The new pattern begins with the next bar. A pattern that is written in
3/4 doesn't play on a clock in 4/4, and `Ready` then lists the ones that
fit.

## Let it hear a keyboard

Some programs also listen, such as one that follows the chords that you
play. `hears` names what they get:

```yaml
spec:
  hears:
    - name: chords
      selector: device.attributes["midi.liken.sh"].vendor == "09e8"
      channel: 1
```

- `name` says what the notes are for. The program decides which names it
  knows, so look in its own documentation. Our bass knows `chords`, and the
  click and the drums know none.
- `selector` picks one `Source`, as in a `MidiConnection`. It has to be on
  the clock's machine. To hear another `Sequencer`, use its
  [attributes](#record-it-or-play-a-second-instrument). A muted one is
  still heard.
- `channel` is optional. Set it when the keyboard sends its pads or a
  second sound on another channel.

The keyboard still plays the synthesizer as its
[`MidiConnection`](https://liken.sh/midi/docs/guides/connect-instruments/) says, with no delay
and no doubled note. The program only listens. Give the program a channel
of its own in `plays`, because the operator ends the notes on it.

When you unplug the keyboard, `Ready` becomes `False` with the reason
`NoMatch`, and the program plays on. It hears the keyboard again when you
plug it in. A keyboard with no serial number has to go back into the same
USB port. In another one, the operator replaces the pod, so the program
stops and comes back at a later bar. A program that starts without its
keyboard waits for it.

Each entry takes one more
[virtual cable](https://liken.sh/midi/docs/guides/claim-a-port/#the-number-of-cables).

## A bass that follows your chords

```yaml
apiVersion: midi.liken.sh/v1alpha1
kind: Sequencer
metadata:
  name: bass
  namespace: music
spec:
  image: ghcr.io/liken-sh/midi-operator-bass:<version>
  clock: band
  plays:
    synthesizer: rack
    channel: 2
  hears:
    - name: chords
      selector: device.attributes["midi.liken.sh"].vendor == "09e8"
      channel: 1
  pattern: texas-shuffle
```

[Select a patch](https://liken.sh/midi/docs/guides/connect-a-synthesizer/#select-a-patch) with a
bass sound for channel 2 of the synthesizer. In a Performance, `part` in that
command is the part that receives channel 2. Then start the clock, and play a
chord on the keyboard. The bass is silent in the count-in, and until the
first chord.

| What you play | What the bass follows |
|---|---|
| three or more notes of a chord | that chord, also with a sixth, a seventh, or a ninth. You can turn it around to keep your hand in place, and the bass still plays the root |
| two notes, with the lower one below middle C | a power chord, or a major or minor one |
| one note below middle C | that note as the root |
| one or two notes from middle C up | nothing, because that's a melody |
| notes that are no chord it knows, such as a cluster | nothing new. It stays on the last chord |

- **To play a melody, hold the chord and play above it.** The bass keeps its
  root while the keys of the chord are down. Three keys of a chord below middle
  C always leave the right hand free. Nearer to middle C, a melody note that you
  play together with the chord, and at most a fourth above it, can turn it into
  another one: E, G, and B with a C on top are C major 7. The bass goes back to
  your chord with the next melody note.
  One key below middle C with no chord held is a new root, also when the
  sustain pedal is down.
- **The last chord stays when you let go,** until the clock stops. So you can
  play a chord on the keys and then a guitar with both hands.
- **An augmented chord has its lowest key as the root,** because each of its three
  notes could be it. E, G#, and C are E augmented, also with a melody above them.
  With the C at the bottom, they are C augmented, and the bass plays C.
- **To choose the bass note yourself,** play it an octave or more below the
  chord, or play one that isn't in the chord, such as D under C, E, and G.
- **A chord counts from the next eighth note on.** One that's up to 60 ms late
  still counts from the eighth before it, and the bass corrects its note.
- **You can roll a chord up,** one key after the other from the lowest one, with
  up to 150 ms between them, and hold them all. Keep an even pace: once three
  keys are down, one that takes more than twice as long as the others is a
  melody. The first key says from which eighth the chord counts. The bass finds
  the chord while you play it, so begin a little before the beat.
- **Without a `channel` in the entry, the bass listens to all of them but 10,**
  where pads usually send. If your pads send on another one, set `channel` to
  the one of the keys. A pad below middle C would otherwise be a root.

The bass has a pattern for each one of the drums, with the same name. With
`texas-shuffle` on both, they play together.

### A bass on a chord loop

A clock can say the chords of a song that goes around, such as `Am F C G`. The
one of [`recording-operator`](https://liken.sh/recording/docs/guides/play-with-a-midi-clock/#give-the-clock-a-chord-loop)
does. The bass then plays those chords, and ignores the keyboard:

- **You need no keyboard for it.** Leave out `hears`, and the `Sequencer` needs
  one cable fewer. In a bar without a loop, a bass with a keyboard follows your
  hand, and one without a keyboard rests.
- **Many of its lines walk to the next chord.** Before a new chord, their last
  note is a half step away from it. Most of the lines for jazz, blues, country,
  soul, and ballads do this, and few of the others.
- **The pattern ends where the loop ends,** as it does for the drums, whichever
  bar the loop began at.
- **You can change a chord while it plays.** The bass goes to the new one with
  the next tick of the clock.
- **It rests in the bars before the first chord,** when the loop begins with
  empty ones.

## Mute it

```sh
kubectl -n music patch sequencer drums --type merge -p '{"spec":{"muted":true}}'
```

The instruments stop getting its notes at the next bar, or after 4
seconds if no bar begins before that. While the clock stands, that's at
once. `Ready` says in its message when it has happened. If you delete a
muted `Sequencer`, it stays silent until its program has ended. The program plays on unheard, so it's in the
right place when you set `muted` back to `false`. A recorder that
[claimed its port](#record-it-or-play-a-second-instrument) gets all the
notes, muted or not.

## Record it, or play a second instrument

What the program plays is a `MidiPort`, whose name is in `status.port`.
It exists while the `Sequencer` has a machine, also while the program
restarts. Its attributes are `sequencer` and `sequencerNamespace`:

```yaml
apiVersion: midi.liken.sh/v1alpha1
kind: MidiConnection
metadata:
  name: drums-to-second-synth
spec:
  from:
    selector: >-
      device.attributes["midi.liken.sh"].sequencer == "drums" &&
      device.attributes["midi.liken.sh"].sequencerNamespace == "music"
  to:
    selector: device.attributes["midi.liken.sh"].vendor == "0582"
```

A pod can [claim the port](https://liken.sh/midi/docs/guides/claim-a-port/) with the same
expression, and record the notes.

## What a change does

| Change | What happens |
|---|---|
| `pattern` or `muted` | The program runs on, and the change comes with the next bar. |
| `image` or `files` | A new pod replaces the old one, and joins at the next bar. |
| `clock`, `plays`, or `hears` | A new pod and a new claim replace the old ones. |
| An upgrade or a restart of the operator | Nothing. The program plays on. After an upgrade, a pod that hasn't started its program yet is replaced once. |

The program's pod has the priority class `midi-program`, which is below
every pod that has none. On a full machine, a recording takes its place.

## When it doesn't play

`kubectl -n music describe sequencer drums` shows the condition `Ready`:

| Reason | What it means | What to do |
|---|---|---|
| `ClockNotFound`, `SynthesizerNotFound` | Nothing has the name in the spec. | Correct the name, or declare the object. |
| `ClockNotReady` | The clock has no machine. | See [the clock's reasons](https://liken.sh/midi/docs/guides/share-a-beat/#when-it-isnt-ready). |
| `DifferentMachines` | The clock, the instrument, and what the program hears aren't on one machine. | Plug the instruments into the clock's machine, or use another clock. |
| `NoMatch`, `SeveralMatches`, `InvalidSelector`, `NodeNotReady` | A port isn't found. The message says whether it's the instrument's or one in `hears`. A program never hears itself. | See [Check the connection](https://liken.sh/midi/docs/guides/connect-instruments/#check-the-connection). |
| `NoFreeCable` | Fewer cables are free for programs than this one needs: one, and one more for each entry of `hears`. | Delete a program, or [add a card](https://liken.sh/midi/docs/guides/claim-a-port/#the-number-of-cables). |
| `Starting` | The pod is starting, or the one before it is ending. | Wait. If it stays, look at the pod, which has the name of the `Sequencer`. |
| `ImagePullFailed` | The kubelet can't pull the image. | Check the image's name and the registry. |
| `ContainerRestarting` | The program ended, and the kubelet starts it again. The message says when it's the operator's own container `patterns` or `list`, which reads the list. | Read `kubectl logs --previous`. |
| `PodRefused` | The API server, the scheduler, or the kubelet refused the pod. | The message has their answer. |
| `NameTaken` | Somebody else's `Pod` or `ResourceClaim` has this name. The operator never touches it. | Give the `Sequencer` another name. |
| `ConnectFailed` | The kernel refused the connection to the instrument, or from a port in `hears`. | The message has its error. |
| `ChannelNotReceived` | Nothing in the synthesizer receives the channel. | Select a Performance with a part on it, as [Connect a synthesizer](https://liken.sh/midi/docs/guides/connect-a-synthesizer/) shows. |
| `PatternsRefused` | The operator can't read the image's `/sequencer.yaml`, which can have at most 64 KiB. The program plays its default. | The message has the reason. [Correct the file](https://liken.sh/midi/docs/guides/write-a-sequencer/#list-its-patterns). |
| `PatternNotFound` | The image has no pattern with this name. | Choose one from the message. |
| `MeterNotPlayed` | The pattern is in another meter than the clock. | Choose one that fits, or change the clock. |
| `NothingToPlay` | The program found no file in `files` that it can play. | [Play a MIDI file](https://liken.sh/midi/docs/guides/play-a-midi-file/#when-a-file-doesnt-play) says what to check. |

If `Ready` is `True` and you hear nothing, check that the clock runs
(`kubectl get midiclocks`), that `muted` isn't set, and that the
instrument plays a note on this channel from a keyboard.

The `Event` `ForeignReader` names a program that reads the notes from
the machine's MIDI router. [Share a
beat](https://liken.sh/midi/docs/guides/share-a-beat/#when-another-program-reads-the-clock)
says what it can do and how to find it.

A bass is also silent until it has a chord. Its log says what it waits for:

| Line in the log | What to do |
|---|---|
| `Silent until somebody plays a chord` | Play one. After each Stop of the clock, the bass needs a new one, unless the keys are still down. If the line comes while you play, compare the `channel` of the entry in `hears` with the one that the keyboard sends on. |
| `Silent until the clock has a chord loop, because no keyboard is in spec.hears` | Give the clock [a chord loop](#a-bass-on-a-chord-loop), or [let the bass hear a keyboard](#a-bass-that-follows-your-chords). |
| `Silent while somebody teaches the chord loop` | The clock says that nobody knows its loop yet. Take `learn` out of `spec.clock.loop` of the [`Recorder`](https://liken.sh/recording/docs/reference/recorders/#specclocklooplearn). |

## Who may run one

**Whoever may create a `Sequencer` in a namespace may run any image
there, play any synthesizer of the cluster, and read each `ConfigMap` and
volume claim of the namespace through `files`.** Give that right as you
would give the right to create pods. A `Sequencer` doesn't need the
right to create pods itself, because the operator creates its pod. The
rules of the namespace still count, such as a quota.

A namespace that enforces the
[Pod Security](https://kubernetes.io/docs/concepts/security/pod-security-admission/)
level `restricted` refuses the pod, and the reason is `PodRefused`. The
pod runs as the user of the image and doesn't say `runAsNonRoot`, which
that level demands. The level `baseline` accepts it.

This `Role` lets a person change sequencers in one namespace and
nothing else:

```yaml
apiVersion: rbac.authorization.k8s.io/v1
kind: Role
metadata:
  name: play
  namespace: music
rules:
  - apiGroups: [midi.liken.sh]
    resources: [sequencers]
    verbs: [get, list, watch, create, update, patch, delete]
```

For this, the operator's `Deployment` may create and delete pods and
`ResourceClaim`s in every namespace. It deletes only the ones that it
created for a `Sequencer` or a `MidiClock`.
