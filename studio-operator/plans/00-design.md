# The studio-operator design

## The problem

An 18-channel audio interface appears in a cluster as one `Source`
from [`audio-operator`](../../audio-operator/README.md). Nothing in
the cluster says that the kick drum is on channel 1. Every program
that uses the interface needs that fact, and a person who moves a
cable shouldn't have to correct it in several places.

`studio-operator` publishes the wiring of a studio in one object. It
doesn't record anything. Someone who uses a DAW, or a recorder of
their own, can install it alone.

## The `Studio`

`Studio` is a namespaced kind in `studio.liken.sh/v1alpha1`.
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

- **Sources.** Each entry names either a [`Mixer`](#the-mixer) or,
  for an interface that isn't a mixer, a `DeviceClass` and a CEL
  selector in `source`. A `Mixer` has the same `source` field, so a
  studio with a mixer states how to find the audio in one place. An
  entry with a mixer takes the name of the `Mixer`, and any other entry
  has a `name` of its own, so the status can refer to each one.
- **Channels.** A number counts from 1 in the order of the
  interface's capture stream. We don't use PipeWire's position names,
  because a multichannel interface doesn't assign speaker positions.
  You name only the channels that have something plugged in. A name
  is unique across the whole `Studio`, not only within its interface.
- **Groups.** A group contains channels and other groups. Channels
  and groups share one set of names, so `drums` always means one
  thing.

We considered modeling instruments and musicians. A name on a channel
already says what is plugged in, and nothing in the design needs more.

## What the status reports

`status.groups` lists the channels of each group after expansion,
in the order of the wiring and without duplicates. The Go package
`studio-operator/studio` exports the types and the function that
expands names, so `recording-operator` resolves a name the same way.
`status.sources` gives the `Source` and the node behind each entry,
and the class and selector that found it. A `ResourceClaim` with that
class and selector requests the same device.

- **`WiringValid`** is false when a name repeats, one interface has
  two names for a channel, a group names an unknown member, or groups
  contain each other in a cycle. The message names the entry.
- **`Ready`** is true when the wiring is valid and every
  `Source` exists, is ready, and is on the same node. One pod must
  reach every `Source`, and two interfaces on one node still have
  separate clocks, which the manual explains. Two entries can't have the
  same `Source`, because a device has one claim.

The operator can't check that an interface has a channel 19.
`Source.status.format` is absent while nothing captures from the
interface. Whatever opens the `Source` must check the numbers.

## The `Mixer`

A mixer is a piece of equipment with its own network connection, so it
is a kind of its own, cluster-scoped like a `Receiver` in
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
`spec.source` does that with a class and a selector, as a `Player`
of [`media-operator`](../../media-operator/README.md) selects its
speakers. A selector can describe the hardware, so it still matches
after you move the mixer to another machine. We considered the name of
the `Source`, which starts with the name of the machine.

`audio-operator` publishes a USB card's vendor, product, and serial as
attributes for this purpose. [Its plan 18](../../audio-operator/plans/completed/18-a-usb-card-publishes-its-identity.md)
added them.

A selector must match exactly one device. The scheduler picks any
match, and recording the wrong interface loses the session. The
operator evaluates each selector against the `ResourceSlice`s with
the library that the scheduler uses, and reports the `Source` it
matched. No match and several matches each have a reason on the
`Ready` condition, and the message lists the matches.

The evaluation has to agree with the scheduler's. It applies the
`DeviceClass`'s own selectors first, and reports an expression that
fails on any device as an error, because the scheduler fails the whole
allocation on one. A tainted device counts as a match, so an ambiguity
shows up before both interfaces are healthy. While a pool of slices is
incomplete, one match or none is unknown, because the missing slice
can have another match. This applies to the pools of `audio.liken.sh`,
and to those of the matched device's own driver. A pool of any other
driver is ignored, so a GPU driver that never completes its pool
doesn't keep a studio from being ready. Two matches are already
ambiguous, so the operator reports them at once.

A `Mixer` has exactly one driver block, which a CEL rule enforces, and
each block has a driver package that implements one Go interface.
Facts that every mixer has go in the common status, and facts that
only one brand has go in `status.<driver>`. We considered an address
inside the `Studio`. Two studios can share a mixer, and a `Mixer` is
useful to someone who declares no `Studio`.

The first driver is `behringer`, for the X Air series. It talks to the
mixer over [OSC](https://opensoundcontrol.stanford.edu/spec-1_0.html)
on UDP port 10024. It reads the X18 and the XR18. Behringer's X32 and
WING mixers speak other dialects. The driver reports a model it
doesn't know as unsupported, and support for one can join the same
block.

No driver changes a setting. The interface has no method that writes,
and the `behringer` driver sends only queries and the `/xremote`
subscription. A message with an argument is what changes a setting, so
the driver's encoder can't write an argument. The tests' fake mixer
fails a test that sends it anything else.

The mixer sends changes for 10 seconds after each `/xremote`, so the
driver renews it on a timer. UDP gives no sign that the mixer is gone,
and an unanswered `/xinfo` query is how the operator finds out. The
subscription precedes the first full read. When the mixer misses a
query and then answers again, the driver reads everything again,
because the mixer may have restarted. It also reads everything again
every 10 minutes, because the network can lose a change or the
renewals, and the mixer reports no gap. A mixer is usually off, and no
event says that it came back, so the driver tries again on a timer
whose interval doubles up to a minute.

The common status reports the model, the firmware, and the mixer's own
name for each input. It keeps them while the mixer is off. The
condition `Reachable` says whether the mixer answers, as it does on a
`Receiver`. It doesn't affect the `Ready` condition of a `Studio`,
because audio arrives over USB whether or not the network can reach
the mixer. The `Ready` condition of a `Mixer` says whether its
`Source` was found and its settings could be read. A value that the
mixer doesn't answer, or that the driver can't parse, is left out of
the status and named in the message.

The USB channel numbers follow the mixer's USB routing, which a person
can change. The X Air series reports it: `/routing/usb/NN/src` gives
the signal that feeds a USB channel, and `/routing/usb/NN/pos` gives
the point in the signal path where the mixer takes it. The paths come
from a [community wiki](https://web.archive.org/web/2024/https://behringer.world/wiki/doku.php?id=x-air_osc),
and we checked them against an XR18 with firmware 1.19, which reports
the model `XR18V2`. It answered every query. USB channels 1 to 16 had
the labels `Ch01` to `Ch16`, 17 and 18 had `AuxL` and `AuxR`, and every
tap was `AIN`. We haven't checked the other labels, a change of the
routing, or a new input name. The `Studio` shows the
mixer's name for each channel beside yours. A signal can be a bus or an
effect as well as an input, and then the `Studio` shows the signal
without a name.

The status reports the tap point because it changes what you
record. If the mixer takes the signal after the fader, moving a fader
during practice changes the level of the recording.

## How it runs

One `Deployment` with leader election, no device claim, and no privileged
access. It watches `Studio`, `Mixer`, `Source`, `DeviceClass`, and
`ResourceSlice` through client-go's reflector. A cluster without the
`Source` kind gets `Ready=False` and a message that says what to
install. A mixer serves few clients, so only the elected leader opens a
connection. When two `Mixer`s have one address, the older one gets the
connection, and the other reports `AddressInUse`.

## The manual

- **Install**: install the operator and check that it runs.
- **Describe the wiring**: select the interface, find which channel each
  cable uses, and write the `Studio`.
- **Connect a mixer**: declare a `Mixer` and read its input names.

## How we prove it

Tests cover nested groups, cycles, repeated names, a `Source`
that leaves and returns, and `Source`s on two nodes. A fake X Air
server on an in-memory connection drops replies, restarts, and
changes a name between the subscription and the first read.

One drill needs a cluster with an XR18, and nobody has run it yet:
declare the wiring, unplug the mixer's network cable and check that
`Ready` stays true, then change a channel name on the mixer and see it
in the status.
