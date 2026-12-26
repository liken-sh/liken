# Working on midi-operator

`midi-operator` is a Go Kubernetes operator. `README.md` says what it
is for and describes its kinds.

## How it runs

One binary runs two parts in `liken-system`, and each has its own
`ServiceAccount`. With no argument it is
the matcher, a `Deployment` with leader election. It watches every
`MidiPort`, `MidiConnection`, and `Node`, finds the two ports that
each connection selects, and writes them and their machine to the
connection's status.

With the argument `node` it is a `DaemonSet` on each machine that has
the router. It reads the router and sysfs, publishes the machine's
`MidiPort`s, and makes the router's connections match the
`MidiConnection`s. It reports each connection on the source
`MidiPort`, and the matcher turns that report into the condition
`Connected`.

The same `DaemonSet` pod is the DRA driver `midi.liken.sh`. It
publishes the machine's ports in a `ResourceSlice`. When the kubelet
prepares a claim, it gives each port a virtual cable of `snd_virmidi`,
connects the two, and writes a CDI file in `/var/run/cdi`. The kubelet
reaches it through sockets in `/var/lib/kubelet/plugins/midi.liken.sh`
and `/var/lib/kubelet/plugins_registry`. Its account can write
`ResourceSlice`s and read `ResourceClaim`s.

## Design

Each object has one writer: the matcher writes `MidiConnection`
status, and the pod on a machine writes the `MidiPort`s of that
machine. The matcher needs no MIDI hardware, so a connection gets an
answer even when its machine is off.

The kernel keeps a connection after the program that made it ends, so
a restart interrupts no music and the operator keeps no record of its
own. It owns every connection in the router, so it removes any that no
object asks for, and it changes nothing until it has read every
`MidiConnection`. The pod claims only the router, because the router
reaches every port in the kernel. The full reasons are in
[`plans/00-design.md`](plans/00-design.md).

A claim gets a cable and never the router, because the router shows
every port to whoever opens it. The CDI files are the only record of
which claim has which cable, so the node part reads them before it
changes the router. A claimed port stays in the slice with a
`NoSchedule` taint while it's unplugged, because the kubelet retries a
claim on a missing device without limit.

## Finding things

- `sequencer/` speaks to the kernel's ALSA sequencer and has no
  Kubernetes code. `silence.go` sends the note-off messages.
- `matcher.go` and `selection.go` choose the ports. `node.go` and
  `inventory.go` are the part that runs on a machine.
- `identity.go` reads a card's vendor, product, serial, and USB port
  from sysfs, and `names.go` builds a `MidiPort`'s name from them.
- `slice.go`, `driver.go`, `claims.go`, and `cdi.go` are the DRA
  driver: the published devices, the kubelet's calls, the cables, and
  the CDI files that record each claim.
- `reasons.go` has the reasons of the condition. The guide
  `connect-instruments.md` explains each one, so a new reason needs an
  entry there.
