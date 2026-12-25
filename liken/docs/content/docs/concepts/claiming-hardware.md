---
title: Claiming hardware
weight: 30
---

# Claiming hardware

`display-operator`, `audio-operator`, and `bluetooth-operator` let a
pod claim one monitor output, one speaker, or one game controller,
without a privileged container. The operating system publishes
[devices](/docs/reference/devices/) such as a sound card, a GPU's
render node or a Bluetooth radio. Each operator claims the devices
its own pod needs, then publishes individual outputs or controllers
that your pod can claim.

For example, a pod that plays a film can claim one monitor output at
`1280x720` and one Bluetooth speaker with the `aptx` codec. The pod
isn't privileged. Its container gets `WAYLAND_DISPLAY` for the monitor
and `PIPEWIRE_REMOTE` for the speaker, and draws and plays through
those sockets.

Each operator is a DRA driver with its own `ResourceSlice` on each
node, separate from the operating system's driver, `liken.sh`. A claim
can set up the device in an opaque config block, for example with a
monitor's `mode` or a speaker's `codec`. The operator reads the block
when it prepares the claim, and sets up the device before the pod
starts. A `DeviceClass` can have the same block as a default for the
cluster, and the claim's own block overrides it.

## The operators

[`display-operator`](https://liken.sh/display/) runs the Weston
compositor on each machine and publishes each monitor output as a
device of the driver `display.liken.sh`. A claim can set the output's
`mode`, `brightness`, and `power`. A `Layout` puts programs from
several namespaces on one monitor, each in its own rectangle, and a
`Display` reports the state of each monitor.

[`audio-operator`](https://liken.sh/audio/) runs PipeWire on each
machine and publishes each physical audio output as a device of the
driver `audio.liken.sh`: the speakers of a monitor, the analog jack, a
USB sound card, and each paired Bluetooth speaker. A claim on a
Bluetooth speaker can set its `codec`. A `Sink` shows and sets the
volume and mute state of each output, and a `Source` does the same
for each input. You can change them without a claim, and the change
does not interrupt a pod that is playing.

[`bluetooth-operator`](https://liken.sh/bluetooth/) runs BlueZ on each
machine that has a Bluetooth radio, pairs controllers through a
`PairingRequest`, and publishes each paired controller as a device of
the driver `bluetooth.liken.sh`. A claim's `inputs` choose which
kinds of input from the controller reach the container, and its `axes`
tune the sticks.

## What they depend on

Each device operator claims devices that the operating system
publishes, through a `DeviceClass` that it ships for its own pod:

* `display-operator` claims the display node and the render node of
  each GPU, and the I2C buses that reach each monitor's controls.
* `audio-operator` claims every device whose attribute
  `sound.liken.sh/supportsSound` is true. The operating system sets
  that attribute on each sound card that can play or record. A MIDI
  keyboard is a sound card to the kernel, and it has no such attribute.
* `bluetooth-operator` claims each USB Bluetooth radio that the kernel
  driver `btusb` serves.

Each of them runs only on machines that have its hardware. The operating
system [labels each `Node`](/docs/reference/devices/#hardware-labels)
with the hardware it finds, and the operator's `DaemonSet` skips a node
labeled `absent`.

Some machines need a kernel module before the operating system
publishes the hardware. [Load the drivers a machine
needs](/docs/guides/hardware-modules/) gives the steps.

`display-operator` builds on the project's `weston` image, and its
capture image builds on the `ffmpeg` image.

## Extension points

* Device classes for your workloads. Each operator publishes devices,
  and you write the `DeviceClass` that selects them. Each manual gives
  the attributes that a CEL selector can match.
* The attribute `sound.liken.sh/supportsSound`. The operating system
  sets it on a sound card, and `bluetooth-operator` sets it on the
  media bus of each Bluetooth radio, so `audio-operator` claims both.
  Another DRA driver can set the same attribute on a device it
  publishes, and `audio-operator` claims that device too.
* One monitor with its own speakers. A claim can request a monitor
  output and the audio output of the same monitor together, with a
  constraint that both have the same `monitor.liken.sh/id`.
* Volume control from another program. A client can
  [set a speaker's level and mute state](https://liken.sh/audio/docs/guides/rest/)
  by writing `status.commands.volume` on a `Sink`. `audio-operator`
  applies the latest command once and limits the level it writes to
  `spec.volume.max`. The client chooses how far each press moves the
  level.
* Capture. `kubectl liken display capture` and
  `kubectl liken audio capture` record what a monitor shows and what a
  speaker plays, and each operator serves the same capture over HTTP.
* Raw panel control. A claim on the I2C bus of a monitor gives the
  pod access to the bus, for a program that sends DDC/CI commands to
  the panel.
