---
title: equipment-operator
---

# `equipment-operator`

`equipment-operator` controls a TV and an A/V receiver through the
Kubernetes API. You can wake the TV, choose a receiver input and set
the volume.

* A `Receiver` is an A/V receiver on your network. The operator
  reports its power, input, volume and settings. It supports receivers
  that speak the Denon and Marantz control protocol, and WiiM devices.
* A `Television` is a TV on the HDMI-CEC bus. Connect the bus to a
  [`liken`](https://liken.sh/docs/) machine with a USB-CEC adapter.
  The operator creates a `CECBus` for the adapter. When you set the
  bus to `Control`, the operator creates a `Television` for the TV.

## Guides

* [Install the operator](/docs/guides/install/), and declare a `Receiver`.
* [Choose a receiver input](/docs/guides/choose-a-receiver-input/)
  and choose a sound mode.
* [Set the receiver volume](/docs/guides/set-the-receiver-volume/)
  or mute the main zone.
* [Connect a USB-CEC adapter](/docs/guides/connect-a-cec-adapter/) so
  the machine can control the TV.
* [Control TV power](/docs/guides/control-tv-power/) or
  [select a display](/docs/guides/select-a-display/).

The reference covers [`Receiver`](/docs/reference/receivers/),
[`CECBus`](/docs/reference/cecbuses/) and
[`Television`](/docs/reference/televisions/).

`equipment-operator` is one of the extension operators for
[running a home theater](https://liken.sh/docs/concepts/running-a-home-theater/).
To wake the room when playback starts, use
[`theater-operator`](https://liken.sh/theater/).

* [The source](https://github.com/liken-sh/liken/tree/main/equipment-operator)
* [The `liken` manual](https://liken.sh/docs/)
