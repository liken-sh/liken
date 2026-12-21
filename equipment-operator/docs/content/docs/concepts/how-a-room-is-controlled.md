---
title: How a room is controlled
weight: 10
---

# How a room is controlled

A client sends a command to the receiver or TV by writing to
`status.commands` on a `Receiver` or `Television`. You can do this
yourself with `kubectl`. For a room that wakes with playback,
[`theater-operator`](https://liken.sh/theater/) sends the commands
on your behalf.

Each command has an ID and a time. The operator records the outcome
under the same ID in `status.results`. A newer command can replace
an older one, and the operator skips commands it finds on startup.
This lets you select a different input or turn off the TV with its
remote. An operator restart leaves that choice alone.

Check `ControlReady` on each device. When its status is `True`, its
reason is `DirectControl` and its `observedGeneration` matches
`metadata.generation`, the operator has processed the current spec.
For a `Television` it also means that a current adapter can send
commands for each configured display. Check `Reachable` separately
to see whether the device answers.

## Receivers

A `Receiver` is an A/V receiver on your network. Its spec says how to
reach it, which input each `liken` machine is connected to, and the
volume ceiling for commands. The operator controls the receiver
over its own network protocol: the Denon and Marantz control protocol,
or WiiM's HTTPS API. The operator finds WiiM devices on the network and
creates a `Receiver` for each one. You declare a Denon or Marantz
receiver yourself.

A client can [choose the power, input and sound
mode](/docs/guides/choose-a-receiver-input/) in a single route.
[Volume and mute commands](/docs/guides/set-the-receiver-volume/)
travel separately so a key press cannot replace a pending input
change.

A WiiM amp sends its volume, mute, and play state to the operator as
UPnP events, so a change made at the amp shows in the `Receiver` as
soon as the event arrives. The amp sends no events for its identity and
its input, so the operator reads them every 10 seconds. That read also
tells the operator when the amp is gone.

The amp's settings, such as the equalizer, the balance, and the timers,
change only when a person changes them. The operator reads them when it
starts, after it sends a setting, after the amp comes back, and every
30 minutes. So a setting changed in the WiiM Home app can take up to 30
minutes to show in `status.wiim`. The amp's temperatures and Wi-Fi
readings change on their own, so the operator reports them as
[metrics](/docs/reference/metrics/) and not in status.

## Televisions and the CEC bus

HDMI-CEC is a control wire that every HDMI device in the room shares. A
USB CEC adapter, plugged into a `liken` machine and into a spare input
of the receiver, connects that machine to the wire. A `CECBus` is that
wire and the adapters on it. Each adapter is run by a node workload,
the pod of the `equipment-operator-cec` `DaemonSet` on the adapter's
machine. The node workload creates a `CECBus` for each adapter that no
`CECBus` names.

A `CECBus` starts in `Listen`, where the adapter hears the bus and
sends nothing. When you set a `CECBus` to `Control`, the adapter joins
the bus as a playback device, announces the machine's physical address,
and finds the devices on the bus. The operator creates a `Television`
for each TV it finds. You can [read and change TV power](/docs/guides/control-tv-power/).
To wake the TV and [select a display](/docs/guides/select-a-display/),
include the display in the wake command. The adapter waits until a
registered application has a picture on that display before it
announces Active Source.

When the machine's picture passes through a receiver on the bus, a
successful wake for that display also asks the receiver to turn on
System Audio Mode. The TV then mutes its own speakers and sends the
volume keys of its remote to the receiver.

When you select a sleeping source in the TV menu, the adapter writes
a wake request to `status.requests` for that display. A Standby
message can ask a source with a picture to sleep. The application
decides how to respond.

The adapter scans the bus once when it joins. It follows messages
on the bus and queries devices as they announce themselves. It also
asks the TV for its power state on request and to check a power
change. Repeating a scan on a timer can make a TV switch inputs.
