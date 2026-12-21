# The equipment-operator design

## The problem

A machine can send sound and a picture through HDMI, but the
receiver's power, input and volume each need a command of their own.
When the receiver starts playing sound, the TV may still be in
standby. When another source wakes with it, the TV may even show
the wrong picture.

## The boundary

`equipment-operator` owns the connections to the hardware. It
speaks to a receiver over the network and to a TV through an
HDMI-CEC adapter. The receiver, bus and TV have cluster-scoped
kinds under `equipment.liken.sh`.

A client sends a command in the device's `status.commands` and
checks `status.results` for the matching ID. That client can be a
person using `kubectl`, an application or `theater-operator`.
[Root plan 99](../../plans/completed/99-theater-operator.md)
explains how the theater operator coordinates a room.

Each client checks `ControlReady=True` with reason `DirectControl`
for the generation it read. A connection can still fail after the
operator accepts a command. An automatic retry could undo someone's
choice at the device, so the operator skips commands it finds when
it starts or recovers a watch.

## The `Receiver`

The `Receiver` spec records how to reach the equipment and which
inputs the machines use.

```yaml
apiVersion: equipment.liken.sh/v1alpha1
kind: Receiver
metadata:
  name: den
spec:
  denon:
    address: den-avr.home.example
  volume:
    max: 72
  inputs:
    - name: GAME
      machine: node-3
      monitor: don-0070-denon-avr
status:
  driver: denon
  zones:
    main:
      power: "On"
      input: GAME
      volume: "55.5"
      soundMode: MULTI CH IN
  conditions:
    - type: Reachable
      status: "True"
      reason: Connected
```

### The wiring

`spec.inputs` is the fact nothing can discover: which machine's HDMI
lands on which input. The receiver knows its input names but not who
is plugged into them. The monitor id alone cannot name an input,
because a receiver forwards one EDID on every input, so two machines
into one receiver both see `don-0070-denon-avr`. Every entry names the
machine.

The monitor ID is the check that the wire is really there.
`display-operator` publishes the `Display`, and the machine and
monitor ID together identify the input. A route command names the
input directly. It can also turn on the receiver and choose a sound
mode, so one command can make all three changes in order.

### The status

The status is what the receiver last said, in the receiver's own
units, under `status.zones`. A Denon reports its volume as a number
from 0 to 98 in half steps. `volumeMax` is the last `MVMAX` line it
sent. The value changes with the volume, so it cannot serve as a
limit. `Reachable` requires a recent round trip. A router reboot can
leave a socket half open, accepting writes but delivering nothing.

## The level

`status.capabilities.volume` reports the range and smallest step in
the receiver's units. `spec.volume.max` sets the ceiling on commanded
levels. A client decides how far a key press moves the volume and
sends an absolute level or a mute setting through
`status.commands.volume`. A new command can replace a pending
volume change without losing an input change. When a command asks
for both a level and unmute, the operator checks the level before
it sends unmute, so the receiver cannot play at the old level.

## The TV and the CEC bus

Each adapter on a `CECBus` in `Control` mode announces the physical
address of a `Display`. The adapter scans once when it joins.
Repeated scans can make a TV switch inputs, so after that it follows
messages on the wire. A `Television` reports `ControlReady=True`
when it is in charge of its bus and each configured display has a
live sender. A silent TV can still have a working sender.

A client registers its source under `status.sources`. The adapter
checks for a surface of that claim before announcing Active Source.
A wake can wait for the picture. Once the adapter claims the input,
it guards against other devices that start up with the TV, yields to
a person's choice and requests System Audio Mode if the picture
passes through a receiver. When someone selects a sleeping source in
the TV's menu, the adapter writes a wake request in `status.requests`
for that display.

## The Service front

Older Denon receivers accept one control connection on port 23, and
Home Assistant holds that connection in a house that runs it. An
AVR-X1700H measured on 2026-09-07 answered a second client in full
while Home Assistant held the first, so the first plan connects
directly and leaves Home Assistant alone. The front below is the
second plan, for receivers that enforce the one-client rule, and for
a house that wants one name for the receiver.

In this proposal, the operator owns the socket and makes a Service named for the
`Receiver`. The Service represents the receiver on the network.

Ports 8080, 60006, and 1255 pass straight through to the receiver's
own address: the Service has no selector, and an EndpointSlice the
operator writes points those ports at the receiver's IP. Port 23
points at the operator pod, which multiplexes. Every line a client
sends goes to the receiver. Every line the receiver sends goes to
every client and to the operator's own parser. Home Assistant points
at the Service and keeps its push updates, and the operator sees what
every client asks for, so the status reflects the whole house.

Only the Denon protocol needs the front. A protocol with no
one-client rule, such as a WiiM's HTTP API, makes no Service.

## The plans

Plans 02 and 04 reserve number 03 for the Service front. It has no
document yet.

- [01](completed/01-prometheus-metrics.md), the Prometheus metrics.
- [02](completed/02-denon-driver.md), the Denon driver and the full
  receiver mirror.
- [04](completed/04-declarative-settings-and-bus.md), the declarative
  settings. Plan 77 removed its bus controller.
- [05](completed/05-the-operator-on-the-host-network.md), the operator
  on the host network.
- [06](completed/06-wiim-driver.md), the WiiM driver.
- [07](completed/07-receiver-http-and-tv-wake.md), the receiver's HTTP
  interface and the TV wake.
- [08](completed/08-the-wiim-event-path.md), the WiiM's event path.
- [09](completed/09-cec.md), the `CECBus` and the `Television` over
  HDMI-CEC.
- [10](completed/10-the-watches-use-client-go.md), the watches on
  client-go.
- [11](completed/11-one-operator-holds-the-lease.md), leader election.
- [12](completed/12-network-discovery-can-be-turned-off.md), network
  discovery that can be turned off.
- [13](rejected/13-every-setting-a-receiver-exposes.md), every setting
  a receiver exposes. Replaced by plans 14 to 18.
- [14](14-one-settings-model-for-every-receiver.md), one settings model
  for every receiver. Not built.
- [15](15-the-speaker-layout.md), the speaker layout. Not built.
- [16](completed/16-the-wiims-settings.md), the WiiM's settings. Built: the
  settings reads on a trigger and a backstop. The rest is plans 20
  and 21.
- [17](17-the-denons-inputs-zones-and-web-setup.md), the Denon's
  inputs, zones, and web setup. Not built.
- [18](completed/18-system-audio-mode-on-the-wake.md), System Audio
  Mode on the wake.
- [19](completed/19-an-entry-is-current-while-its-pod-is-ready.md), an
  adapter's entry is current while its pod is `Ready`.
- [20](completed/20-the-wiims-zero-value-fix-and-its-field-table.md),
  the WiiM's zero-value fix and its field table. Built: the zero-value
  fix. The rest is plan 21.
- [21](21-the-wiims-field-table.md), the WiiM's field table. Not
  built.
- [22](completed/22-independent-equipment-controls.md), commands and
  results for individual devices.
- [23](completed/23-main-zone-volume.md), main zone volume and mute.
- [24](completed/24-main-zone-route.md), main zone routing.
- [25](completed/25-television-power.md), TV power.

## What this design leaves for later

- HEOS as a second protocol block on a Denon, on port 1255, for music.
- A `Projector` kind. PJLink would be the first protocol that is a
  standard and not a brand.
- Equipment reached over a serial port or an IR blaster, which needs
  a pod on a node and not only a Deployment.
