# The studio-operator design

Proposed on 2026-12-21. Nothing is built.

## The problem

An 18-channel audio interface appears in a cluster as one `Source`
from [`audio-operator`](../../audio-operator/README.md). Nothing in
the cluster says that the kick drum is on channel 1. Every program
that uses the interface needs that fact, and a person who moves a
cable shouldn't have to correct it in several places.

`studio-operator` will publish the wiring of a studio in one object.
It won't record anything. Someone who uses a DAW, or a recorder of
their own, will be able to install it alone.

## The `Studio`

`Studio` will be a namespaced kind in `studio.liken.sh/v1alpha1`.
Workloads that use a studio need volume claims in their own
namespace, so the wiring belongs beside them.

```yaml
apiVersion: studio.liken.sh/v1alpha1
kind: Studio
metadata:
  name: practice-room
spec:
  sources:
    - mixer: rack
      channels:
        - { number: 1, name: kick }
        - { number: 2, name: snare }
        - { number: 3, name: overhead-left }
        - { number: 4, name: overhead-right }
        - { number: 11, name: vocal }
  groups:
    - { name: overheads, members: [overhead-left, overhead-right] }
    - { name: drums, members: [kick, snare, overheads] }
```

- **Sources.** Each entry will name either a [`Mixer`](#the-mixer) or,
  for an interface that isn't a mixer, a `DeviceClass` and a CEL
  selector in `source`. A `Mixer` has the same `source` field, so a
  studio with a mixer states how to find the audio in one place.
- **Channels.** A number counts from 1 in the order of the
  interface's capture stream. We won't use PipeWire's position names,
  because a multichannel interface doesn't assign speaker positions.
  You name only the channels that have something plugged in.
- **Groups.** A group contains channels and other groups. Channels
  and groups share one set of names, so `drums` always means one
  thing.

We considered modeling instruments and musicians. A name on a channel
already says what is plugged in, and nothing in the design needs more.

## What the status reports

`status.groups` will list the channels of each group after expansion,
in the order of the wiring and without duplicates. The Go package
`studio-operator/studio` will export the types and the function that
expands names, so `recording-operator` resolves a name the same way.
`status.sources` will give the `Source` and the node behind each
entry, and the class and selector that found it.

- **`WiringValid`** will be false when a name repeats, a group names
  an unknown member, or groups contain each other in a cycle. The
  message will name the entry.
- **`Ready`** will be true when the wiring is valid and every
  `Source` exists, is ready, and is on the same node. One pod must
  reach every `Source`, and two interfaces on one node still have
  separate clocks, which the manual will explain.

The operator can't check that an interface has a channel 19.
`Source.status.format` is absent while nothing captures from the
interface. Whatever opens the `Source` must check the numbers.

## The `Mixer`

A mixer is a piece of equipment with its own network connection, so it
will be a kind of its own, cluster-scoped like a `Receiver` in
[`equipment-operator`](../../equipment-operator/README.md).

```yaml
apiVersion: studio.liken.sh/v1alpha1
kind: Mixer
metadata:
  name: rack
spec:
  source:
    class: audio-source
    selector: |
      device.attributes["audio.liken.sh"].?source.hasValue() &&
      device.attributes["audio.liken.sh"].?vendor.orValue("") == "1397" &&
      device.attributes["audio.liken.sh"].?product.orValue("") == "00d4"
  behringer:
    address: mixer.example.com
```

The network connection and the USB connection don't identify each
other, so a person has to state that they belong to one mixer.
`spec.source` will do that with a class and a selector, as a `Player`
of [`media-operator`](../../media-operator/README.md) selects its
speakers. A selector can describe the hardware, so it still matches
after you move the mixer to another machine. We considered the name of
the `Source`, which starts with the name of the machine.

`audio-operator` doesn't publish a USB card's vendor, product, or
serial as attributes today. [Its plan 18](../../audio-operator/plans/completed/18-a-usb-card-publishes-its-identity.md)
will add them.

A selector must match exactly one device. The scheduler picks any
match, and recording the wrong interface loses the session. The
operator will evaluate each selector against the `ResourceSlice`s with
the library that the scheduler uses, and report the `Source` it
matched. No match and several matches will each have a reason on the
`Ready` condition, and the message will list the matches.

The evaluation has to agree with the scheduler's. It will apply the
`DeviceClass`'s own selectors first, and report an expression that
fails on any device as an error, because the scheduler fails the whole
allocation on one. A tainted device counts as a match, so an ambiguity
shows up before both interfaces are healthy. While a driver's pool of
slices is incomplete, the result is unknown.

A `Mixer` will have exactly one driver block, which a CEL rule will
enforce, and each block will have a driver package that implements one
Go interface. Facts that every mixer has will go in the common status,
and facts that only one brand has will go in `status.<driver>`. We considered an address
inside the `Studio`. Two studios can share a mixer, and a `Mixer` is
useful to someone who declares no `Studio`.

The first driver will be `behringer`, for the X Air series. It will
talk to the mixer over
[OSC](https://opensoundcontrol.stanford.edu/spec-1_0.html) on UDP port
10024. Behringer's X32 and WING mixers speak other dialects. The
driver will report a model it doesn't know as unsupported, and support
for one can join the same block.

No driver will change a setting. The interface will have no method
that writes, and the `behringer` driver will send only queries and the
`/xremote` subscription. A test will fail if it sends anything else.

The mixer sends changes for 10 seconds after each `/xremote`, so the
driver will renew it on a timer. UDP gives no sign that the mixer
is gone, and an unanswered `/xinfo` query is how the operator will
find out. The subscription will precede the first full read.

The common status will report the model, the firmware, and the mixer's
own name for each input. The condition `Reachable` will say whether
the mixer answers, as it does on a `Receiver`. It won't affect the `Ready` condition of a
`Studio`, because audio arrives over USB whether or not the network can
reach the mixer.

The USB channel numbers follow the mixer's USB routing, which a person
can change. The X Air series reports it: `/routing/usb/NN/src` gives
the signal that feeds a USB channel, and `/routing/usb/NN/pos` gives
the point in the signal path where the mixer takes it. The paths come
from a [community wiki](https://web.archive.org/web/2024/https://behringer.world/wiki/doku.php?id=x-air_osc),
so we'll check them against a mixer. The `Studio` will show the mixer's
name for each channel beside yours. A signal can be a bus or an effect
as well as an input.

The status will report the tap point because it changes what you
record. If the mixer takes the signal after the fader, moving a fader
during practice changes the level of the recording.

## How it will run

One `Deployment` with leader election, no device claim, and no privileged
access. It will watch `Studio`, `Mixer`, `Source`, `DeviceClass`, and `ResourceSlice` through
client-go's reflector. A cluster without the `Source` kind will get `Ready=False`
and a message that says what to install.

`people-operator` is the sibling to copy for the operator, and
`equipment-operator` for a driver that keeps a connection open.

## The manual

- **Install**: install the operator and check that it runs.
- **Describe the wiring**: select the interface, find which channel each
  cable uses, and write the `Studio`.
- **Connect a mixer**: declare a `Mixer` and read its input names.

## How we'll prove it

Tests will cover nested groups, cycles, repeated names, a `Source`
that leaves and returns, and `Source`s on two nodes. A fake X Air
server on an in-memory connection will drop replies, restart, and
change a name between the subscription and the first read.

On a cluster with an XR18, we'll declare the wiring, unplug the
mixer's network cable and check that `Ready` stays true, then change a
channel name on the mixer and see it in the status.
