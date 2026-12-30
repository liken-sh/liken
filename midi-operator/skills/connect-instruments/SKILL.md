---
name: connect-instruments
description: "Plug in a MIDI keyboard, synthesizer, or interface, find its ports with kubectl get midiports, and declare a MidiConnection that feeds one port to another. Use when a keyboard should play a synthesizer, when a MidiConnection is not Connected, or when a note keeps sounding after a cable comes out."
---

This skill is the guide at https://liken.sh/midi/docs/guides/connect-instruments/, emitted for agents. Before the first command that reaches a cluster, run `kubectl config current-context` and confirm that it names the cluster the person means. A `liken` command that takes a deployment directory reaches that directory's cluster, whatever the context is.

# Connect instruments

A `MidiConnection` says that one port feeds another: the notes that
come out of `from` go into `to`. Both ports must be on one machine.

For a Roland JV-2080, you can also
[read and select sounds](https://liken.sh/midi/docs/guides/connect-a-synthesizer/).

## Plug in and find the ports

Plug each instrument into the machine over USB, or plug a MIDI
interface in and run MIDI cables from it. Then list the ports:

```sh
kubectl get midiports
kubectl get midiports -o wide
```

The list shows the machine, device, port number, and direction of each
port. `-o wide` adds the vendor, product, serial, location, and port
name.

Each port has one direction. A `Source` sends notes to the machine, as
a keyboard does. A `Destination` receives them, as a synthesizer does.
The labels IN and OUT on a device depend on which end of the cable you
stand at, so the operator doesn't use them.

The `status` of a `MidiPort` has the values that a selector can test:
`vendor`, `product`, `serial`, `location` (the USB port or PCI address
that the device is in), `port`, `portName`, `deviceName`, `direction`,
and `node`. A selector can also test `device`, which is the same for
every port of one instrument. A value that the device doesn't report is
empty.

An instrument on a 5-pin DIN jack isn't visible as itself. The machine
sees only the interface that the cable goes into, so you select the
interface's port. Many audio interfaces and mixers pass MIDI to their
DIN jacks only after you turn on a setting, often called MIDI
pass-through or USB-DIN. If the connection is `Connected` and nothing
sounds, check that setting, and the channel that the synthesizer
listens on.

## Declare a connection

```yaml
apiVersion: midi.liken.sh/v1alpha1
kind: MidiConnection
metadata:
  name: keys-to-synth
spec:
  from:
    selector: >-
      device.attributes["midi.liken.sh"].vendor == "09e8" &&
      device.attributes["midi.liken.sh"].product == "0049"
  to:
    selector: >-
      device.attributes["midi.liken.sh"].vendor == "1397" &&
      device.attributes["midi.liken.sh"].product == "00d4"
```

Each selector is a CEL expression, written as in a `ResourceClaim`.
`from` considers only sources and `to` only destinations. Each must
match exactly one port that is plugged in. Replace the IDs with your
own.

### On an interface with several jacks

Every jack of an interface has the same vendor and product, so add the
port number. It counts from 1, like the labels on the interface:

```yaml
  to:
    selector: >-
      device.attributes["midi.liken.sh"].vendor == "1397" &&
      device.attributes["midi.liken.sh"].port == 3
```

Some keyboards have more than one port too. If the reason is
`SeveralMatches`, add the port number.

### Two identical keyboards

Two keyboards of one model with no serial number differ only in where
they are plugged in, so select by `location`:

```yaml
  from:
    selector: >-
      device.attributes["midi.liken.sh"].vendor == "09e8" &&
      device.attributes["midi.liken.sh"].location == "3-9"
```

A selector with a `location` stops matching when you move the keyboard
to another USB port. Without one, a device follows to any port.

## One to two, and two to one

One object joins one pair. For one keyboard that plays two
synthesizers, declare two objects with the same `from`. For two
keyboards that play one synthesizer, declare two objects with the same
`to`.

## Check the connection

```sh
kubectl get midiconnections
kubectl describe midiconnection keys-to-synth
```

The `status` has the matched ports, the machine, and the condition
`Connected`. When it is `True`, its reason is `PortsConnected`.
Otherwise the reason says why:

| Reason | What it means | What to do |
|---|---|---|
| `NoMatch` | A selector matches no port that is plugged in. | Check that the instrument is on and plugged in, and compare the selector with `kubectl get midiport <name> -o yaml`. |
| `SeveralMatches` | A selector matches more than one port. The message lists them. | Make the selector narrower, with `port` or `location`. |
| `DifferentMachines` | The two ports are on different machines. | Plug both instruments into one machine. |
| `InvalidSelector` | A selector isn't a valid CEL expression. | Correct the expression that the message names. |
| `NodeNotReady` | The machine that has the ports isn't `Ready`. | Check that machine with `kubectl get nodes`. |
| `Connecting` | The ports are found, and the pod on their machine hasn't reported the connection yet. | Wait a few seconds. If it stays, check that the operator's pod on that machine is `Running`. |
| `ClockNotSent` | The source is a [`MidiClock`](https://liken.sh/midi/docs/guides/share-a-beat/), and no program sends it. | Start the clock. The operator then makes the connection. |
| `SequencerNotRunning` | The source is a [`Sequencer`](https://liken.sh/midi/docs/guides/run-a-sequencer/), and its program has no cable yet. | Look at its condition `Ready`. |
| `Muted` | The source is a `Sequencer` that is muted. | Set its `spec.muted` to `false`. |
| `ConnectFailed` | The kernel refused the connection. The message has its error. | A busy port usually means that a pod holds the raw MIDI node of that card. Remove that pod. |

A working connection stays when a second device starts to match, so
plugging in a spare keyboard doesn't stop the music. The condition's
message names the other matches.

## When you unplug an instrument

The operator deletes the `MidiPort` of each port of the device, and
each `MidiConnection` that needs one says that it's missing. Plug the
instrument back in, and the operator connects it again.

A keyboard that comes unplugged while you hold a key never sends the
note off, and the synthesizer would keep sounding. So when a source is
unplugged, or you delete a `MidiConnection`, the operator sends
"sustain off" and "all notes off" on all 16 channels to each
destination that the source fed. This also ends the notes that another
keyboard holds on that synthesizer. For a `Sequencer`, it does this on
the program's channel only.

## Connections that you make by hand

The operator owns every connection in the machine's MIDI router. It
adds the ones that your objects need and removes any other, so a
connection that a program such as `aconnect` makes on its own doesn't
last. Declare a `MidiConnection` instead.

Restarting the operator doesn't interrupt a connection, because the
kernel keeps it.
