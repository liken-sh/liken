---
name: share-a-beat
description: "Declare a MidiClock, a beat that several programs and instruments on one liken machine play to: start and stop a steady clock, read its tempo and meter, make a drum machine follow it, and claim it from a pod of your own to send or follow it. Use when pods must play in time with each other, when a drum machine or an arpeggiator must follow a tempo, or when a MidiClock isn't Ready or doesn't run."
---

This skill is the guide at https://liken.sh/midi/docs/guides/share-a-beat/, emitted for agents. Before the first command that reaches a cluster, run `kubectl config current-context` and confirm that it names the cluster the person means. A `liken` command that takes a deployment directory reaches that directory's cluster, whatever the context is.

# Share a beat

Two programs that play together need one beat. A `MidiClock` is that
beat. One program sends it, and any number of programs and instruments
follow it. You need the operator [installed](https://liken.sh/midi/docs/guides/install/),
with at least two cards of virtual cables on the machine.

If you don't know MIDI: a MIDI clock is a stream of very short messages,
called ticks, 24 for each quarter note. It carries no notes and no
sound. Whoever counts the ticks knows the tempo and knows when each beat
comes.

If you don't know Kubernetes: a *pod* is a program that the cluster runs
for you, and a *namespace* is a group of objects with its own rules
about who may change them. A `MidiClock` belongs to the whole cluster,
and to no namespace.

## Declare a clock

```yaml
apiVersion: midi.liken.sh/v1alpha1
kind: MidiClock
metadata:
  name: band
spec:
  internal:
    quarterNotesPerMinute: 96
    beats: 4
    unit: 4
    running: false
```

With `spec.internal`, the operator sends the clock. It's a steady beat
in 4/4, which is the default. In 6/8, `beats` is 6 and `unit` is 8, and
the tempo still counts quarter notes.

The clock is on one machine, and everything that follows it has to be on
that one. If several machines have MIDI, choose one with
`spec.nodeName`.

## Start and stop it

```sh
kubectl patch midiclock band --type merge \
  -p '{"spec":{"internal":{"running":true}}}'
```

The operator starts a pod that sends the clock, so the first bar comes a
few seconds later. With `running: false` the clock stops, and the
programs that follow it end their notes. A new tempo or meter stops the
clock and starts it again at bar 1.

```
$ kubectl get midiclocks
NAME   READY   RUNNING   TEMPO   BEATS   UNIT   FOLLOWERS   AGE
band   True    true      96      4       4      2           3m
```

`TEMPO` is what the operator hears, in steps of half a quarter note a
minute. `FOLLOWERS` counts the cables and the ports that the clock goes
to. The status changes when the clock starts, stops, or changes, and not
with each beat.

## Play on it

- [Run a sequencer](https://liken.sh/midi/docs/guides/run-a-sequencer/), a program that
  plays a synthesizer on the clock, such as the drums.
- Make an instrument follow, as the next section shows.
- [Claim the clock](#send-or-follow-it-from-your-own-pod) from a pod of
  your own.

## Make a drum machine follow

The clock is a `MidiPort`, a `Source`, so a `MidiConnection` can send it
to an instrument:

```yaml
apiVersion: midi.liken.sh/v1alpha1
kind: MidiConnection
metadata:
  name: band-to-drum-machine
spec:
  from:
    selector: device.attributes["midi.liken.sh"].clock == "band"
  to:
    selector: device.attributes["midi.liken.sh"].vendor == "0582"
```

Replace the vendor with your own. Set the drum machine to follow an
external clock, which many call "MIDI sync". While no program sends the
clock, `Connected` is `False` with the reason `ClockNotSent`.

A drum machine begins on Start and doesn't know the number of a bar. One
that you connect while the clock runs waits for the next Start.

## Send or follow it from your own pod

A clock has two devices. A pod [claims one](https://liken.sh/midi/docs/guides/claim-a-port/)
as it claims the port of an instrument. This request follows the clock,
with the device class of that guide:

```yaml
requests:
  - name: clock
    exactly:
      deviceClassName: midi-port
      selectors:
        - cel:
            expression: >-
              device.attributes["midi.liken.sh"].clock == "band" &&
              device.attributes["midi.liken.sh"].direction == "Source"
```

To send the clock, declare the `MidiClock` with `spec: {}` and request
the direction `Destination`. Only one claim can have it, so a second
sender stays `Pending` until the first one goes. The operator's own pod
is such a sender too.

[Clock messages](https://liken.sh/midi/docs/reference/clock-messages/) lists what to send,
and what a follower reads.

## When it isn't ready

`Ready` says whether programs can claim the clock. `kubectl describe
midiclock band` shows the reason and a message:

| Reason | What it means | What to do |
|---|---|---|
| `SeveralMachines` | Several machines have MIDI. | Set `spec.nodeName`. |
| `NoRouter` | The machine has no MIDI router, or no machine has. | [Load the modules](https://liken.sh/midi/docs/guides/install/#load-the-midi-modules). |
| `NodeNotFound` | No `Node` has the name in `spec.nodeName`. | Correct the name. |
| `NodeNotReady` | The machine isn't `Ready`. | Check it with `kubectl get nodes`. |
| `Starting` | The operator's pod on the machine hasn't published the clock, or the pod that sends it is starting. | Wait a few seconds. If it stays, check the `midi-operator-node` pod on that machine. |

With `spec.internal.running`, the reasons of
[a sequencer's pod](https://liken.sh/midi/docs/guides/run-a-sequencer/#when-it-doesnt-play)
can also appear. The pod is `midi-clock-<name>` in the operator's
namespace.

If the clock is `Ready` and `RUNNING` is `false`, no program sends
ticks.

When a sender ends without a Stop, the operator notices after about half
a second and sends Stop to every follower. So no program plays on alone.

## When another program reads the clock

A privileged program on the machine, such as `aseqdump`, can open the
MIDI router and read a clock or the notes of a `Sequencer` without a
claim. The operator leaves it connected, and posts a `Warning` `Event`
with the reason `ForeignReader` on that `MidiClock` or `Sequencer`. The
message names the program.

Such a program does no harm while it reads. If it stops reading and
stays connected, the kernel holds up whoever sends to it. Then the clock
and the notes stop for everybody. End the program, and the music goes
on. On the machine, `/proc/asound/seq/clients` lists each client of the
router with its number.

Programs that claim a port never cause this. When one of them doesn't
read, the kernel drops its messages and holds up nobody.

## Who may change a clock

A `MidiClock` is cluster-scoped. Whoever may change one can stop the
music of every namespace that follows it. A person who only runs
sequencers needs no right to change clocks.
