# The midi-operator design

Proposed and built on 2026-12-25. Two reviews before the build changed the
matching, the attributes, and the order of the silence. [What the build
did](#what-the-build-did) has the results on real instruments. Nobody has
unplugged a keyboard in a held chord yet.

Plug a USB keyboard and a synthesizer into a `liken` machine, declare one
object, and the keyboard plays the synthesizer. A pod can also claim a
port, to record what the keyboard plays or to play the synthesizer
itself. [Root plan 105](../../plans/105-midi-instruments.md) gives the
whole idea. This document designs the first build: ports, connections,
and claims.

The notes travel in the ALSA sequencer, the kernel's MIDI router. The
operator makes and removes connections, and no note passes through it.

## How it runs

A `DaemonSet` runs one pod on each machine that has the router
(`liken.sh/midi: present`). The pod claims one device, the router that
`liken` publishes as `sound-seq`. Only one claim can hold the router, so
nothing else can connect ports behind the operator's back.

The pod doesn't claim the keyboards and the MIDI jacks. The router
reaches them in the kernel, so the operator needs no device node of
theirs, and a keyboard that you plug in later works with no new pod. A
claim on all of them would also leave the pod `Pending` whenever another
pod held one. If a pod claims a card's raw MIDI from `liken`, the kernel
gives the output to one opener, and a `MidiConnection` to that port
reports that it's busy.

A `Deployment` of one replica matches each `MidiConnection` to its ports.
It writes the ports and the machine to the connection's `status`, and the
pod on that machine makes the connection. That pod writes only the
`MidiPort`s of its machine, with what the kernel did. So each object has
one writer. The matcher runs without MIDI hardware, so a
`MidiConnection` gets an answer even when no machine has loaded the
router, or when the machine with the instruments is off.

## `MidiPort`

`MidiPort` is cluster-scoped and observed only. The operator creates one
for each direction of each port of a real device:

```yaml
apiVersion: midi.liken.sh/v1alpha1
kind: MidiPort
metadata:
  name: stage-usb-09e8-0049-3-9-port-1-source
status:
  node: stage
  direction: Source
  port: 1
  portName: MPK mini 3 MIDI 1
  deviceName: MPK mini 3
  vendor: "09e8"
  product: "0049"
  serial: ""
  location: 3-9
  connections:
    - port: stage-usb-1397-00d4-0123-port-1-destination
      connected: true
```

`port` counts from 1, like the labels on an interface with eight jacks.
The name of a device with no serial has its USB location, because two
identical keyboards differ in nothing else.

A `Source` sends notes to the machine, as a keyboard does. A
`Destination` receives them, as a synthesizer does. MIDI's own words,
IN and OUT, change meaning with the end of the cable you stand at.

The router announces each port that comes or goes, so nothing polls. The
operator subscribes to the announcements before it lists the ports. It
deletes a `MidiPort` when its device goes. The object has no `spec`, so
nothing is lost, and the `MidiConnection` that needs the port says that
it's missing.

The virtual cables aren't `MidiPort`s. They belong to claims.

## `MidiConnection`

```yaml
apiVersion: midi.liken.sh/v1alpha1
kind: MidiConnection
metadata:
  name: keys-to-synth
spec:
  from:
    selector: device.attributes["midi.liken.sh"].vendor == "09e8"
  to:
    selector: device.attributes["midi.liken.sh"].vendor == "1397"
```

It's cluster-scoped, like the hardware it joins. Each selector is a CEL
expression in the language of a `ResourceClaim`, over the same attributes
that a claim sees. Every port has every attribute, with an empty value
for one that the device doesn't report, so an expression never fails on a
missing one. `from` considers only sources and `to` only destinations.

One object joins one pair. Two keyboards that play one synthesizer are
two objects, and so is one keyboard that plays two.

A selector must match exactly one port that is plugged in, on a machine
that is `Ready`, and both ends must be on one machine. `status` has the
matched ports and the machine, and one condition, `Connected`. Its
reason says what's wrong: `NoMatch`, `SeveralMatches` with the list,
`DifferentMachines`, `InvalidSelector`, `NodeNotReady`, or
`ConnectFailed` with the kernel's error.

A working connection stays when a second device starts to match, because
plugging in a spare keyboard must not stop the music. The connection
keeps the ports in its `status` while they're plugged in and still match,
and the condition's message names the others.

The operator owns every connection in the router. It adds each one that
a `MidiConnection` or a claim needs, and removes any other. So it keeps
no record of its own, and it changes nothing until it has read every
`MidiConnection` and every prepared claim. A connection outlives the
program that made it, so a restart of the operator interrupts nothing.

## Claiming a port

The operator is a DRA driver, `midi.liken.sh`. It publishes one device
for each `MidiPort`, with the port's fields as attributes. The attribute
`device` is the same for every port of one instrument, so a pod that
claims both directions can use `matchAttribute` to get them from one.

A pod that claims a port gets a private virtual cable: a raw MIDI node of
`snd-virmidi`, connected to that port in the router. It also gets the
control node of the cables' card, because alsa-lib opens that first. A
pod that wants both directions claims two devices and gets two cables.
The environment variable `MIDI_DEVICE_<REQUEST>` names each node. A pod
never gets the router, because the router shows every port to whoever
opens it.

Several claims can hold one port, through `allowMultipleAllocations`, as
[the shared endpoints of `audio-operator`](../../audio-operator/plans/completed/13-shared-endpoints.md)
do. It has no capacity, because a claim that names no amount would take
all of it.

A machine has a fixed number of cables, 4 for each `snd_virmidi` card,
and all its ports share them. When none is free, preparing the claim
fails with an `Event` that says so and names the module parameter that
adds more. The kubelet tries again until a cable is free. We considered
counting the cables with shared counters, so that the scheduler would
keep the pod `Pending`. The port already decides the machine, so the
scheduler has no better choice to make, and it would need a device for
every pair of a port and a cable.

A claim keeps its cable while its device is unplugged. The device stays
in the `ResourceSlice` with a `NoSchedule` taint until the claim ends,
because the kubelet retries a claim on a missing device without limit.
The taint doesn't evict the pod, so a recorder survives a loose cable.
When the device returns, the operator connects the cable again. A device
with no serial has to return to the same USB port, because in another
one it's a different `MidiPort`. A `MidiConnection` follows it to any
port, if its selector doesn't name the location.

The operator writes each claim's cable into its CDI file, and reads the
files at start, as `bluetooth-operator` does.

## Silencing what's left behind

When a source goes away while a note is held, nobody sends the note off,
and the synthesizer keeps sounding. So when a claim ends, a
`MidiConnection` goes, or a source is unplugged, the operator sends
"sustain off" and "all notes off" on all 16 channels to each destination
that the source fed. The kernel opens a synthesizer's output only while
something is connected to it, and it has already removed the connection
of an unplugged keyboard. So the operator connects its own port first,
and it disconnects last. This also ends the notes that another source holds
on that destination. We accept that: a note cut short is better than one
that never stops.

A container that crashes and restarts in a pod that stays doesn't end
its claim, so a note that it held keeps sounding until it sends a note
off or the pod goes.

## What comes later

Each has its own plan after this build runs on real instruments: a MIDI
file beside a recording, the `Synthesizer` with its backup and restore,
the exclusive hold for a SysEx transfer, and the instrument's place in a
`Studio`.

## What we measured

On 2026-12-25, on a machine with an MPK mini 3 and an XR18 whose MIDI
jacks lead to a JV-2080:

- The router listed both devices with the number of their sound card,
  which leads to the vendor, product, and serial in sysfs.
- A pod with only a virtual cable played the JV-2080. The connection was
  made by a program that had exited. The chord came back on two of the
  mixer's channels.
- The pod ended with a note held, and it sounded until we sent "all
  notes off".

## What we set aside

- **One leader among the pods of the `DaemonSet`.** With no machine that
  has MIDI, there would be no pod to say so.
- **Naming a `MidiPort` in a connection.** The name has the machine in
  it, so moving the keyboard would break the connection. `from` and `to`
  are objects, so a name can join the selector later.
- **Learning connections that a person makes by hand**, as `amidiminder`
  does. Here the declared objects decide.
- **Following every note to know which are held.** "All notes off" could
  then spare the other players, but the operator would wake for each
  note, and a restart would forget them.
- **Claiming the virtual cables too.** A claim on all of them can't be
  met on a machine that loads the router without them, so the pod would
  stay `Pending`. As it is, a pod can claim the cables' card from `liken`
  and read what other pods' cables carry. `liken` could publish the
  cables and the router as one device, which would close that.
- **Filters by channel.** The router can't filter, so the notes would
  have to pass through a program.

## What the build did

On 2026-12-25 we ran it on the machine with the MPK mini 3 and the
JV-2080, and measured the mixer's channels:

- A `MidiConnection` connected about a second after we declared it. The
  operator removed a connection that we had made by hand.
- We stopped and started both programs, and replaced their pods, and the
  kernel's connection stayed.
- A pod played four notes through a claim. We deleted it while it held a
  fifth, and the note ended with the claim.
- With 4 cables, two pods of two ports each ran, and a third waited. Its
  `Event` gave the reason and the parameter to set.

Three things differ from the design, or add to it:

- **The matcher waits half a second** for the ports of a new device to
  finish arriving. Otherwise a selector that matches eight jacks would
  take the first one.
- **A refused connection is tried again every 10 seconds.** The router
  announces nothing when another program closes the port.
- **A pod that records gets the silence too.** When its keyboard is
  unplugged, "all notes off" arrives on the pod's cable, so its recording
  has no note without an end.

## How we'll prove it

Connections come first, on their own, because they need no claim. Claims
follow once a keyboard plays a synthesizer.

Unit tests run against a fake router. Then, on that machine:

1. Declare the connection and play. Restart the operator during a held
   chord, and hear no change.
2. Unplug the keyboard with a chord held, and hear it stop. Plug it into
   another USB port, and play again.
3. Run a pod that plays a phrase through a claim while the mixer records
   it. Delete the pod during a held note, and measure the silence.
