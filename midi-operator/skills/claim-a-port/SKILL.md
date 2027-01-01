---
name: claim-a-port
description: "Give a pod a MIDI port with a ResourceClaim, to record what a keyboard plays or to play a synthesizer: the DeviceClass, claim templates for a Source, a Destination, and both directions of one instrument, amidi examples, and the number of virtual cables. Use when a pod needs to read or send MIDI, when a pod is stuck preparing a MIDI claim, when a recording is empty or misses its first note, or when a machine runs out of virtual cables."
---

This skill is the guide at https://liken.sh/midi/docs/guides/claim-a-port/, emitted for agents. Before the first command that reaches a cluster, run `kubectl config current-context` and confirm that it names the cluster the person means. A `liken` command that takes a deployment directory reaches that directory's cluster, whatever the context is.

# Claim a port from a pod

A pod that records what a keyboard plays, or that plays a
synthesizer, claims the port with
[Dynamic Resource Allocation](https://kubernetes.io/docs/concepts/scheduling-eviction/dynamic-resource-allocation/),
through the driver `midi.liken.sh`. You need the operator
[installed](https://liken.sh/midi/docs/guides/install/), and the instrument plugged in.

## What the pod gets

Each port that a pod claims gives it a private *virtual cable*: a raw
MIDI device such as `/dev/snd/midiC1D0`, which the operator connects to
the port in the machine's MIDI router. A cable carries both directions,
so a claim for exactly one `Source` and one `Destination` gets one cable
for the two. The pod also gets the control
node of the cables' card, `/dev/snd/controlC1`, which ALSA programs
open first. It never gets the router, so it can't reach any other
port.

The environment variable `MIDI_DEVICE_<REQUEST>` names the raw MIDI
node. `<REQUEST>` is the name of the request in the claim, in capitals,
with `_` for each other character: a request `keys` gives
`MIDI_DEVICE_KEYS`.

Several pods can claim one port, so one can record a keyboard while a
`MidiConnection` plays it through a synthesizer. Each gets its own
cable. The port is on one machine, so the scheduler puts the pod on that
machine.

**Claim through `midi.liken.sh`, not through `liken`'s own devices.**
`liken` also publishes each card's MIDI as a device with
`supportsMidi`. A pod that claims that one gets the card's raw MIDI
ports, and they have one reader and one writer at a time, so the
operator can no longer use them.

## Plain bytes and timestamps

Before handing a cable to a new claim, the operator resets its inputs
to plain MIDI bytes. A program such as `amidi -T monotonic` can switch
an input to timestamped frames. Closing it can leave that setting in
place. When you reopen a cable within the same claim, set the mode you
want. A container restart or a retry of the same claim keeps the cable.

If preparation fails while resetting a cable, check the pod's Events.
Close any other reader holding the cable. If you added a virtual card
after the node pod started, replace the `midi-operator-node` pod on that
machine so it claims the new card too.

A recording of a [synthesizer's MIDI OUT](https://liken.sh/midi/docs/guides/connect-a-synthesizer/)
can include SysEx replies to the operator.

## Create the device class

The operator's base doesn't ship a class for your workloads. Create
one, once for the cluster:

```yaml
apiVersion: resource.k8s.io/v1
kind: DeviceClass
metadata:
  name: midi-port
spec:
  selectors:
    - cel:
        expression: device.driver == "midi.liken.sh"
```

## Record what a keyboard plays

This claim takes the keyboard's `Source`. Replace the IDs with the
`vendor` and `product` from `kubectl get midiports -o wide`. For an
instrument with several ports, add
`device.attributes["midi.liken.sh"].port == 1`.

```yaml
apiVersion: resource.k8s.io/v1
kind: ResourceClaimTemplate
metadata:
  name: keys
spec:
  spec:
    devices:
      requests:
        - name: keys
          exactly:
            deviceClassName: midi-port
            selectors:
              - cel:
                  expression: >-
                    device.attributes["midi.liken.sh"].direction == "Source" &&
                    device.attributes["midi.liken.sh"].vendor == "09e8" &&
                    device.attributes["midi.liken.sh"].product == "0049"
---
apiVersion: v1
kind: Pod
metadata:
  name: record-keys
spec:
  restartPolicy: Never
  containers:
    - name: record
      image: docker.io/library/alpine
      command:
        - sh
        - -c
        - |
          apk add --no-cache alsa-utils
          # amidi names a port hw:<card>,<device>.
          node=${MIDI_DEVICE_KEYS#/dev/snd/midiC}
          echo "Play now"
          amidi -p "hw:${node%D*},${node#*D}" -d -T monotonic
      resources:
        claims:
          - name: keys
  resourceClaims:
    - name: keys
      resourceClaimTemplateName: keys
```

Run `kubectl logs -f record-keys`, wait for `Play now`, and play. Each
line is a message in hexadecimal. `90 3C 64` is a key going down: note
60, at velocity 100, on channel 1. To write the raw bytes to a file,
use `-r <file>` in place of `-d`.

**Start reading before the first note.** A virtual cable delivers
nothing until its reader reads for the first time, so a note that is
played before that is lost. A recorder has to open the node and read
from it before it says that it's ready.

**To line the notes up with audio, use the kernel's timestamps.** A
program can ask the raw MIDI node for frames that have the time of each
message, with the mode `SNDRV_RAWMIDI_MODE_FRAMING_TSTAMP` and the clock
`SNDRV_RAWMIDI_MODE_CLOCK_MONOTONIC` of `SNDRV_RAWMIDI_IOCTL_PARAMS`.
[PipeWire](https://pipewire.org/) gives the time of each audio cycle on
the same clock.

## Play a synthesizer

This claim takes a synthesizer's `Destination`, and the pod plays one
note on channel 1:

```yaml
apiVersion: resource.k8s.io/v1
kind: ResourceClaimTemplate
metadata:
  name: synth
spec:
  spec:
    devices:
      requests:
        - name: synth
          exactly:
            deviceClassName: midi-port
            selectors:
              - cel:
                  expression: >-
                    device.attributes["midi.liken.sh"].direction == "Destination" &&
                    device.attributes["midi.liken.sh"].vendor == "1397"
---
apiVersion: v1
kind: Pod
metadata:
  name: play-note
spec:
  restartPolicy: Never
  containers:
    - name: play
      image: docker.io/library/alpine
      command:
        - sh
        - -c
        - |
          apk add --no-cache alsa-utils
          node=${MIDI_DEVICE_SYNTH#/dev/snd/midiC}
          port="hw:${node%D*},${node#*D}"
          amidi -p "$port" -S '90 3C 64'
          sleep 1
          amidi -p "$port" -S '80 3C 00'
      resources:
        claims:
          - name: synth
  resourceClaims:
    - name: synth
      resourceClaimTemplateName: synth
```

For a synthesizer on a 5-pin DIN jack, claim the interface's port, as
[Connect instruments](https://liken.sh/midi/docs/guides/connect-instruments/#plug-in-and-find-the-ports)
explains.

## Both directions of one instrument

To record an instrument and send to it from one pod, make two requests
and require the same `device` attribute, which every port of one
instrument has:

```yaml
apiVersion: resource.k8s.io/v1
kind: ResourceClaimTemplate
metadata:
  name: instrument
spec:
  spec:
    devices:
      requests:
        - name: from
          exactly:
            deviceClassName: midi-port
            selectors:
              - cel:
                  expression: >-
                    device.attributes["midi.liken.sh"].direction == "Source" &&
                    device.attributes["midi.liken.sh"].vendor == "09e8"
        - name: to
          exactly:
            deviceClassName: midi-port
            selectors:
              - cel:
                  expression: >-
                    device.attributes["midi.liken.sh"].direction == "Destination" &&
                    device.attributes["midi.liken.sh"].vendor == "09e8"
      constraints:
        - matchAttribute: midi.liken.sh/device
```

The pod gets one cable, and `MIDI_DEVICE_FROM` and `MIDI_DEVICE_TO` both
name it. Reading it gives what the instrument sends, and what the pod
writes goes to the instrument. The pod doesn't read back what it wrote.
A program can open the node twice, once to read and once to write.

This is the same when the two ports belong to different instruments, such
as a keyboard and a synthesizer. A claim with more ports, or with two in
one direction, has a cable for each port. A pod that got two cables from
an earlier version of the operator keeps them until it ends.

## When notes are left on

When a pod that claimed a `Destination` ends, the operator disconnects
its cable and sends "sustain off" and "all notes off" on all 16
channels to the instrument. So a note that the pod held stops. This
also ends the notes that others hold on that instrument. The same
happens when the container ends and the kubelet starts it again in the
same pod, but the cable stays connected. When several containers name
the claim, or several pods share it, the operator can't tell which one
played, so their notes sound until the program sends a note off or the
last pod ends. Name the claim only in the container that plays. A pod
that crashes again and again ends the notes of everybody on that
instrument each time.

A [`Sequencer`](https://liken.sh/midi/docs/guides/run-a-sequencer/) is gentler. When its
program or its container ends, the operator ends the notes on the
program's channel only.

When the keyboard that a pod records is unplugged, the pod's cable
receives the same "sustain off" and "all notes off" messages, so they
appear in the recording.

## When the instrument is unplugged

The pod keeps running and keeps its cable. The port stays in the
[`ResourceSlice`](https://liken.sh/midi/docs/reference/devices/) with the taint
`midi.liken.sh/disconnected`, which keeps new pods off it and evicts
none. Plug the instrument in again, and the operator connects the cable
again. An instrument with no serial number has to go back into the same
USB port.

## The number of cables

`snd_virmidi` adds one card with 4 cables to a machine. Every claim on
that machine takes one for each port, or one for both when it has
exactly one `Source` and one `Destination`. A
[`Sequencer`](https://liken.sh/midi/docs/guides/run-a-sequencer/) takes one, and one more for
each entry of its `hears`, also while the entry has no port. So two that
[hear each other](https://liken.sh/midi/docs/guides/run-a-sequencer/#let-two-sequencers-hear-each-other)
take four.

**The first card is for instruments only.** A claim for a
[`MidiClock`](https://liken.sh/midi/docs/guides/share-a-beat/) or for the port of a
[`Sequencer`](https://liken.sh/midi/docs/guides/run-a-sequencer/) gets a cable from the second
card on. So a few programs can't take the cable that a recording of your
keyboard needs. With one card, there's no cable for a clock.

To see how many are free, read
[`freeCables`](https://liken.sh/midi/docs/reference/devices/#free-cables) of the port that you
want:

    kubectl get resourceslice <node>-midi.liken.sh -o jsonpath='{range .spec.devices[*]}{.name}{"\t"}{.attributes.freeCables.int}{"\n"}{end}'

When none is free, the pod waits, and `kubectl describe pod` shows the
reason in an `Event`. Delete a pod that claims a port, or add cards. For
three cards, which is 12 cables, set this parameter in the `Machine`, and
restart the machine:

```yaml
spec:
  moduleParameters:
    snd_virmidi.enable: "1,1,1"
```

Add one `1` for each further card. The same message says so, with the
value to set. When the machine has no cables at all, the message asks
for `snd_virmidi` in `spec.modules`, as
[Install](https://liken.sh/midi/docs/guides/install/#load-the-midi-modules) describes.
