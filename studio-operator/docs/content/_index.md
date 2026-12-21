---
title: studio-operator
---

# `studio-operator`

`studio-operator` keeps the names of what is plugged into each channel
of your audio interfaces, in one object of your cluster. An interface with 18
channels is one [`Source`](https://liken.sh/audio/docs/reference/sources/)
to Kubernetes, and nothing about it says that the kick drum is on
channel 1. You write that down once in a `Studio`, and every program
that uses the interface can ask for `kick`, or for `drums`.

If your interface is a mixer, you can also declare it as a `Mixer`.
The operator then reads the names of its inputs and its USB routing
over your network, and shows them beside your own names. It never
changes a setting of the mixer.

The operator doesn't record anything, so you can use it with a
recorder of your own.

Start here:

* [Install](/docs/guides/install/) the operator.
* [Connect a mixer](/docs/guides/connect-a-mixer/), if your interface
  is one.
* [Describe the wiring](/docs/guides/describe-the-wiring/) of your
  studio, and find out why it isn't ready.
* Reference: every field of a [`Studio`](/docs/reference/studios/) and
  of a [`Mixer`](/docs/reference/mixers/).

The audio itself comes from
[`audio-operator`](https://liken.sh/audio/), which you install first.

* [The source](https://github.com/liken-sh/liken/tree/main/studio-operator)
* [The `liken` manual](https://liken.sh/docs/)
