---
name: connect-a-cec-adapter
description: "Connect a USB-CEC adapter to a liken machine and an HDMI bus, switch from Listen to Control and adopt the Television. Use when you want to wake a TV, use its remote to set the receiver volume or diagnose a CECBus or Television fault."
---

This skill is the guide at https://liken.sh/equipment/docs/guides/connect-a-cec-adapter/, emitted for agents. Before the first command that reaches a cluster, run `kubectl config current-context` and confirm that it names the cluster the person means. A `liken` command that takes a deployment directory reaches that directory's cluster, whatever the context is.

# Connect a USB-CEC adapter

At the end of this guide, a USB-CEC adapter sends and receives
HDMI-CEC messages for a `liken` machine. You can then
[control TV power](https://liken.sh/equipment/docs/guides/control-tv-power/) or
[select the machine's display](https://liken.sh/equipment/docs/guides/select-a-display/).
A receiver is optional.

The room in this guide has a TV, an AV receiver on one of the TV's
inputs, and the machine `node-1` on one of the receiver's inputs.
`equipment-operator` supports the Pulse-Eight
[USB-CEC adapter](https://www.pulse-eight.com/p/104/usb-hdmi-cec-adapter),
which the Linux kernel drives with its `pulse8-cec` driver. The
kernel's
[CEC admin guide](https://docs.kernel.org/admin-guide/media/cec.html)
describes that driver and the serial-line attachment it needs.

You need:

* `equipment-operator`, from the [install](https://liken.sh/equipment/docs/guides/install/)
  guide, with `cec.yaml` applied.
* The [`display-operator`](https://liken.sh/display/), which
  publishes the machine's HDMI output as a `Display` with its CEC
  physical address.
* To use the TV remote for receiver volume, a `Receiver` with an
  input for the machine and its `Display`. The install guide shows
  how to declare one.
* A spare HDMI input on the receiver, and an HDMI cable that has the
  CEC wire connected.
* `kubectl` with cluster-admin access, because the guide edits a
  `Machine` and creates a `DeviceClass`.

## Connect the adapter

Connect the adapter's HDMI output to a spare input of the receiver.
Leave the adapter's own HDMI input empty. Connect the adapter's USB
plug to the machine. The machine's video stays on its own cable to its
own receiver input.

The adapter needs no video. It announces the physical address of the
machine's video input, not the address of the port it is connected
to. All the HDMI ports in the tree share one CEC wire, so the other
devices receive the adapter's messages from any port. Pulse-Eight
documents this
[two-cable setup](https://support.pulse-eight.com/support/solutions/articles/30000022906-usb-cec-adapter-4k-resolution)
for 4K, because the adapter passes 4K at 60 Hz only in 4:2:0 color.

Many HDMI cables do not connect the CEC wire, and nothing reports the
fault. With such a cable, the receiver acknowledges no message from
the adapter, and the adapter receives no traffic. When the `CECBus`
later reports that no device answers, try another cable first.

## Attach the adapter to the machine

A `liken` machine loads only the kernel modules that its `Machine`
lists in `spec.modules`, and the adapter's driver binds to the adapter
only after the machine attaches the adapter's serial line, which a
`spec.serio` entry declares. Add these modules to `spec.modules` in
this order, and add a `spec.serio` entry:

    spec:
      modules:
        - cdc_acm
        - serport
        - pulse8_cec
      serio:
        - protocol: pulse8-cec
          usb:
            vendor: "2548"
            product: "1002"

Keep the modules that the machine already lists, because a merge
patch of `spec.modules` replaces the whole list. The machine loads an
added module and attaches an added entry without a reboot. The `liken`
guide
[Load the drivers for a machine's hardware](https://liken.sh/docs/guides/hardware-modules/#attach-a-usb-cec-adapter)
explains each field, and the
[`Machine`](https://liken.sh/docs/reference/machine/#spec--serio)
reference lists them.

Check the attachment:

    kubectl get machine node-1 -o jsonpath='{.status.serio}' | jq

When the attachment works, the state is `Attached`, and `nodes` lists
`/dev/cec0` and the event node of the TV remote's input device. The
machine then publishes both in its `ResourceSlice`. The device whose
name ends in `-cec` is the CEC bus, which the operator's `cec-adapter`
`DeviceClass` selects. The device whose name ends in `-input` reports
the TV remote's keys, and a media `Remote` claims it at the end of
this guide.

If the machine also offers a GPU's `-cec` device, the same class can
select it. [Select only USB adapters](https://liken.sh/equipment/docs/guides/install/#select-only-usb-adapters)
to keep the operator on the serial adapter. The GPU's CEC device
includes its remote input, so there is no separate `-input` device
for a media `Remote` to claim.

## Read the Display's physical address

Each device on a CEC bus has a physical address, which is its path
from the TV. The TV is `0.0.0.0`. A receiver on the TV's input 1 is
`1.0.0.0`, and a machine on that receiver's input 3 is `1.3.0.0`. The
adapter has no EDID to read an address from, so it announces the
address of the machine's `Display`. The `display-operator` reads that
address from the EDID that the receiver serves:

    kubectl get display don-0070-denon-avr -o jsonpath='{.status.physicalAddress}'

The output is the dotted address, such as `1.3.0.0`. The field is
absent on a DisplayPort output, and when the monitor has never sent a
valid address. The
[`Display`](https://liken.sh/display/docs/reference/displays/#status--physicaladdress)
reference describes the `PhysicalAddressCurrent` condition, which says
whether the address is current or is the last valid one that the
monitor sent.

## Listen to the bus

`cec.yaml` runs the `equipment-operator-cec` `DaemonSet`. Its pod on
a machine, which this guide calls the node workload, runs that
machine's adapter. The pod on `node-1` starts when the machine
publishes the `-cec` device. No `CECBus` lists the machine yet, so the
pod creates one in `Listen` mode, named after the machine, with the
`equipment.liken.sh/discovered` label, and logs this line:

    no CECBus names machine node-1, so the adapter created CECBus node-1 in Listen, which sends nothing on the wire

In `Listen` the adapter claims no logical address and sends nothing.
It opens the bus as a monitor and reports each device that sends a
message. A new adapter starts in this mode because a device that joins
a CEC bus can wake the TV and switch its input, and the operator does
not do that until you allow it.

Read what the adapter heard:

    kubectl get cecbus node-1 -o jsonpath='{.status.adapters}' | jq

Each entry under `devices` is a device that the adapter heard. The
list can be incomplete, because only a poll finds a device that sends
nothing, and an adapter in `Listen` sends no polls. Some devices poll
the bus themselves often enough that the list fills quickly. The
`Scanned` condition is `False` with the reason
`Listening` while the adapter hears devices. It is `False` with the
reason `Silent` while the adapter has heard no device, and the message
then says that the cable may not have the CEC wire connected.

Opening the bus as a monitor needs the `CAP_NET_ADMIN` capability, and
`cec.yaml` grants it to the pod. `Control` mode needs no capability.

## Give the adapter control

To let the adapter send, create a `CECBus` of your own in `Control`,
under a new name, that lists the machine and the `Display`:

```yaml
apiVersion: equipment.liken.sh/v1alpha1
kind: CECBus
metadata:
  name: living-room
spec:
  mode: Control
  adapters:
    - machine: node-1
      display: don-0070-denon-avr
```

A `CECBus` in `Control` must set `display` for every adapter, and the
API server refuses one that does not. Do not apply your `CECBus` under
the discovered name, `node-1`, because the node workload owns the spec
of that object. When your `CECBus` lists the same machine, the node
workload moves the adapter to it and deletes the one it created:

    deleted the discovered CECBus node-1: CECBus living-room names machine node-1
    the adapter on node-1 moves from CECBus node-1 to CECBus living-room

In `Control` the adapter claims a logical address as a playback
device. It announces the `Display`'s physical address and the OSD
name `liken`, which the TV shows in its list of sources. To show
another name, set `spec.osdName` to 1 to 14 printable ASCII
characters. When the name changes, the adapter releases its logical
address and claims it again, so the TV sees the source leave and come
back.

The adapter scans the bus once when it joins. The scan polls every
logical address and asks each device that answers for its name,
vendor, CEC version, and power. A TV can react to a repeated scan by
switching its own input. After the scan, the adapter keeps its device
list current from the messages it receives and queries devices as
they announce themselves. It also reads the TV's power on request
and to check a power change.

`kubectl get cecbuses -o wide` shows the result:

    NAME          MODE      NAME    MACHINES   JOINED   COHERENT   AGE   SCANNED   STATE     DEVICES
    living-room   Control   liken   node-1     True     True       2m    True      Scanned   TV,AVR-X1700H

When the bus does not reach that state, the conditions say what is
wrong:

| Condition | `False` means | Correction |
| --- | --- | --- |
| `AddressKnown` | The reason `NoAddress`: the adapter has no physical address from its `Display`. | Read the `Display`'s `status.physicalAddress`, and check the name in `spec.adapters[].display`. |
| `Joined` | The reason `NoLogicalAddress`: the adapter has no logical address yet. | Read `status.adapters[].state` and `message`. When the kernel refused a call, the message has the kernel's error text. |
| `Coherent` | The reason `Apart`: two adapters of the bus do not see each other. | The adapters are on different CEC wires. Check each adapter's cable. |
| `Scanned` | The reason `NoAnswer`: no device answered the adapter's polls. | Connect another HDMI cable between the adapter and the receiver. |

The node workload writes its entry under `status.adapters` only when
the entry changes, so `reportedAt` is the time of the last change, and
an old time is normal on a quiet bus. To decide whether an entry is
current, the operator checks the node workload's pod. Each condition
is `Unknown` with the reason `Stale` when no `equipment-operator-cec`
pod runs on the entry's machine, or when that pod stopped being
`Ready` after it wrote the entry. A new pod writes its first entry before it is `Ready`, so the operator
counts that entry as current for 60 seconds, and as `Stale` after that
if the pod is still not `Ready`. The message says which case applies.
When a node workload stops and writes a last entry, each condition is
`False` with the reason `Stopped`, whatever its pod shows.

Each node workload also reads these pods to decide which adapter sends
the bus's commands. When a node workload cannot read the pods, it logs
the failure and treats every other adapter's entry as current until a
read works. While the read fails, an adapter can leave the commands to
an adapter that comes before it in `spec.adapters`, even when that
adapter's pod is gone. The
`Deployment` writes no status while it cannot read the pods. The error
in either log says that the `Role` `equipment-operator-cec-pods` must
grant the read. To list the pods:

    kubectl get pods -n liken-system -l app=equipment-operator-cec -o wide

The [`CECBus`](https://liken.sh/equipment/docs/reference/cecbuses/) reference describes every
field.

## Adopt the Television

When a `CECBus` in `Control` finds a TV, the operator creates a
`Television` with the bus's name and the
`equipment.liken.sh/discovered` label:

    kubectl get televisions

    NAME          BUS           POWER     DISPLAY   REACHABLE   AGE
    living-room   living-room   Standby             True        1m

`status.displays` lists the `Display` of each adapter of the bus, and
its `via` field is the `Receiver` that the picture passes through. The
operator sets `via` when an input of a `Receiver` lists the
`Display`'s machine and the `Display` as its monitor, and that
receiver is between the TV and the `Display` in the HDMI tree:

    kubectl get television living-room -o jsonpath='{.status.displays}' | jq

To keep the `Television` in your configuration, apply your own under
the bus's name:

```yaml
apiVersion: equipment.liken.sh/v1alpha1
kind: Television
metadata:
  name: living-room
spec:
  cec:
    bus: living-room
```

Your object keeps the `equipment.liken.sh/discovered` label, and the
operator does not delete it while it is the only `Television` for the
bus. You can also apply a `Television` for the same bus under another
name, and the operator then deletes the discovered one.

Leave `spec.power` out unless you want to turn the TV on or off by
editing the object. The node workload applies each generation of the
spec once, so an object that you create with `spec.power`, or an edit
that adds it, turns the TV on or off once. Quote the value, as
`power: "On"`, because YAML reads an unquoted `On` as the boolean
`true`. The
[`Television`](https://liken.sh/equipment/docs/reference/televisions/) reference describes the
rules.

`Reachable` is `True` while the TV answers requests for its power
status. A TV in deep standby or an eco mode can stop answering. Then
`Reachable` is `False` with the reason `NoPowerStatus`, `status.power`
is empty, and a wake may fail.

Wait for `ControlReady=True` with reason `DirectControl` for this
generation. If the reason is `NoSender`, check the adapter for the
display named in the message. Its pod must have a logical address
and a current entry in `status.adapters` on the bus.

## Wake the TV with the room

[Select a display](https://liken.sh/equipment/docs/guides/select-a-display/) to wake the TV
and switch to the machine. To do this automatically when playback
starts, use [`theater-operator`](https://liken.sh/theater/).

A wake that names a `Display` goes through the adapter that
announces the address of that display.

1. It reads the TV's power and sends Image View On until the TV
   reports On. One wake sends at most three of these commands.
2. Once the TV reports On and the source has a picture, the adapter
   sends Image View On and Active Source. When the TV just selected
   the display in its own menu, Active Source alone suffices.
3. For 30 seconds, it guards the input. When another source claims the
   input with Active Source, the adapter waits 2 seconds and claims it
   again, at most twice for one wake.
4. If the adapter still holds the input, it reads the TV's power
   again.
5. If the TV reports On and the `Display` has a `via`, the adapter
   asks that receiver for System Audio Mode.

The guard is there because a streaming player on another receiver
input can claim Active Source while the room wakes, and the receiver
then switches to the player. The guard's Active Source switches the
receiver back to the machine.

A TV can send Set Stream Path on its own during startup. Its input
menu sends the same message. The adapter treats a request it hears
in the first 10 seconds after its first claim as part of startup.
If the TV asks for a streamer at 8 seconds and the streamer answers
at 11 seconds, the adapter still takes the input back after the
2-second wait. A new request for another input at 10 seconds or
later ends the guard, even during that wait. A routing change from
the receiver or a switch to the TV's own apps can end it sooner.

Check the power command and its result together.

    kubectl get television living-room -o json |
      jq '{command: .status.commands.power, result: .status.results.power}'

Match the IDs. For a wake that names a display, `Sent` with reason
`Confirmed` means the TV reported On and the last Active Source on
the bus matched the display at the end of the guard. Check the
picture too. The TV can still show its own apps even when the
addresses match. If another source held the input (`SourceTaken`),
check that device's CEC settings. `Chosen` means the TV or a switch
selected another input. `Superseded` can mean a later wake on
another adapter. For `TooLate`, check the
[screen's readiness](https://liken.sh/equipment/docs/guides/select-a-display/#register-the-source).
For other failures, [check the TV's power](https://liken.sh/equipment/docs/guides/control-tv-power/#check-the-result).

An adapter answers Request Active Source only for a ready picture,
and yields when someone chooses another input. If the TV selects a
sleeping source, the adapter records a request in `status.requests`.
A Standby can ask the source to sleep. The application that registered
the source decides how to respond.

## Let the TV remote set the receiver's volume

While a receiver's System Audio Mode is on, the TV mutes its own
speakers and sends the volume keys of its remote to the receiver
(HDMI-CEC 1.3a, CEC 13.15.2). While it is off, the TV remote changes
the TV's own volume, which you do not hear when the sound plays on the
receiver. A receiver that `equipment-operator` turns on over the network comes up
with the mode off, so a wake through a receiver ends with a request
for the mode.

The adapter sends System Audio Mode Request only when the requested
`Display` has a `via` in the `Television`'s `status.displays`. You
configure nothing for it. The request goes out once for each wake,
after the guard, and only when the last Active Source on the bus is
the `Display`'s. It carries the `Display`'s physical address, so the
receiver also switches to the input for that address, and it can wake
the receiver. The adapter skips the request for a `show` command
or after someone picks another input, and it never
requests the TV's own sound. When you pick the TV's speakers in its
menu after the wake, the TV ends the mode, and the operator does not
turn it on again.

Before you rely on the request, check two settings on the receiver:

* HDMI control (CEC) is on. A receiver with HDMI control off does not
  answer, and `liken` never turns the setting on.
* The receiver's own CEC input for the `Display`'s physical address
  is the input that the `Receiver`'s `spec.inputs` selects. The
  receiver maps the address through its own table, and a receiver
  whose table names another input switches the room away from the
  `Display`.

A receiver that is connected to the TV only by an optical cable is not
on the CEC bus, because an optical cable carries no CEC. The `Display`
then has no `via`, and the wake sends no request. The TV's own
sound-output setting sends its sound to the receiver.

After the request, the adapter waits 5 seconds for the receiver to
broadcast Set System Audio Mode On. The receiver sends its first On
to the TV only, so the adapter can miss it. When no broadcast arrives,
the adapter asks the receiver once with Give System Audio Mode Status.
The adapter logs the reply. A TV that refuses System Audio Mode can
leave the receiver reporting Off. If the receiver answers with a
Feature Abort or stays silent, check its HDMI control setting.

The `Receiver` that is the `via` reports the receiver as the bus
shows it, in `status.cec`:

    kubectl get receiver living-room -o jsonpath='{.status.cec}' | jq

```json
{
  "bus": "living-room",
  "logicalAddress": 5,
  "physicalAddress": "1.0.0.0",
  "osdName": "AVR",
  "vendor": "0005cd",
  "cecVersion": "1.4",
  "systemAudioMode": "On",
  "systemAudioModeAt": "2026-10-06T18:04:07Z"
}
```

The adapter reads the mode once when it joins the bus. After that, each
broadcast of the mode updates it, such as the Off that a receiver
broadcasts before it goes to standby. `systemAudioModeAt` is when an
adapter last read or received the mode. Each change of the mode posts
an `Event` on the `Receiver`, `SystemAudioModeOn` or
`SystemAudioModeOff`. Both are Normal, because the mode turns off in
ordinary use: the receiver turns it off before standby, and a person
turns it off by picking the TV's speakers.

The receiver has one volume, whether you use the TV remote over CEC
or a command over the network. `status.zones` on the `Receiver`
reports both kinds of change.

## Turn the TV off

[Send Standby](https://liken.sh/equipment/docs/guides/control-tv-power/#wake-the-tv-or-put-it-in-standby)
to turn off the TV. The adapter addresses the TV alone. To put the
receiver in standby too, [send it a route](https://liken.sh/equipment/docs/guides/choose-a-receiver-input/#change-power-or-sound-mode)
if it supports standby.

## Read the TV remote's keys

The kernel turns the TV remote's buttons into key events on the
adapter's input device, but only while the adapter has a logical
address, so the bus must be in `Control`. The arrow keys, OK,
and back arrive as `KEY_UP`, `KEY_DOWN`, `KEY_LEFT`, `KEY_RIGHT`,
`KEY_OK` and `KEY_EXIT`.

The adapter's `-input` device supplies these keys to applications.
For media controls, follow
[Map a controller](https://liken.sh/media/docs/guides/mapping-a-controller/).

## When the TV does not wake

Check these objects in order, and stop at the first one that is
wrong:

1. The `Machine`'s `status.serio`: the adapter is `Attached`, and its
   nodes exist.
2. The `Display`'s `status.physicalAddress`: the machine's position in
   the tree.
3. The `CECBus`'s conditions and `status.adapters`: the adapter has a
   logical address and announces the physical address.
4. The `Television`'s `Reachable` condition and `status.power`: whether
   the TV answers, and the power state it reports.
5. Check `status.commands.power` and `status.results.power` on the
   `Television`. For a wake that names a display, check that a claim
   in `status.sources` has a surface with a nonempty `region` on that
   `Display`.

If the TV woke and its remote's volume keys still change the TV's
own volume, check the `via` in `status.displays`, the `Receiver`'s
`status.cec` and the adapter's log.

Each change of a condition of a `CECBus` or a `Television` posts one
Kubernetes `Event` with the condition's reason and message, so
`kubectl describe` shows what changed in the last hour. The `Event` is
a Warning when a person may need to act on the reason: `NotReported`,
`Refused`, `NoAddress`, `NoLogicalAddress`, `Apart`, `NoAnswer`,
`Stale`, `NoBus`, `NotFound`, `NoPowerStatus`, `Unconfirmed` and
`NoSender`. Every other reason is Normal. When
discovery creates or deletes a `Television`, the operator posts
`TelevisionCreated` or `TelevisionDeleted` on its `CECBus`. A change of
the System Audio Mode posts `SystemAudioModeOn` or
`SystemAudioModeOff` on the `Receiver`. A `CECBus` and a `Television`
are cluster-scoped, so their `Event`s are in the `default` namespace,
and `kubectl events` finds them only with `-n default` or `-A`:

    kubectl describe television living-room
    kubectl events -n default --for television/living-room

The API server deletes an `Event` one hour after its last change.
After that, read the conditions and the logs.

The node workload logs power commands, the input the adapter claimed
and the reply to System Audio Mode Request. It also logs messages
that affect the room, such as Active Source and Routing Change.

    kubectl get pods -n liken-system -l app=equipment-operator-cec -o wide
    kubectl logs -n liken-system <pod on node-1>

## Check the wire by hand

[`cec-ctl`](https://www.mankier.com/1/cec-ctl), from
[v4l-utils](https://git.linuxtv.org/v4l-utils.git), checks the cable
and the tree without the operator. The adapter can be allocated to only
one claim at a time, so first stop the node workload on the machine:

    kubectl label node node-1 equipment.liken.sh/cec=none

Run a pod on the same machine that claims the adapter through the same
`ResourceClaimTemplate`:

```yaml
apiVersion: v1
kind: Pod
metadata:
  name: cec-check
  namespace: liken-system
spec:
  nodeSelector:
    kubernetes.io/hostname: node-1
  tolerations:
    - operator: Exists
  containers:
    - name: cec
      image: debian:sid-slim
      command: ["sh", "-c", "apt-get update -qq && apt-get install -qq -y v4l-utils && exec sleep infinity"]
      securityContext:
        capabilities:
          add: ["NET_ADMIN"]
      resources:
        claims:
          - name: adapter
  resourceClaims:
    - name: adapter
      resourceClaimTemplateName: cec-adapter
```

Claim a playback address with the `Display`'s physical address, list
the tree, and ask the TV for its power:

    kubectl exec -n liken-system cec-check -- cec-ctl --playback --osd-name liken --phys-addr 1.3.0.0
    kubectl exec -n liken-system cec-check -- cec-ctl --show-topology
    kubectl exec -n liken-system cec-check -- cec-ctl --to 0 --give-device-power-status

A topology that lists only the adapter, and a power request that the
TV does not acknowledge, mean that the cable has no CEC wire. To watch
all traffic on the wire, run `cec-ctl --monitor-all`, which needs the
`NET_ADMIN` capability that the pod above adds. To wake the TV by hand,
send `cec-ctl --to 0 --image-view-on`.

When you are done, release the adapter, delete the pod, and remove the
label, so that the node workload starts again:

    kubectl exec -n liken-system cec-check -- cec-ctl --clear
    kubectl delete pod -n liken-system cec-check
    kubectl label node node-1 equipment.liken.sh/cec-
